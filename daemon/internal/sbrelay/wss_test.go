package sbrelay

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	boxservice "github.com/sagernet/sing-box/adapter/service"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/dns"
	dnslocal "github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/vmess"
	"github.com/sagernet/sing/common/json/badoption"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

const (
	testWSSHost = "node.pangea.test"
	testWSSPath = "/socket"
)

func testWSSProfile(port int, extraRoots string) state.WSSProfile {
	return state.WSSProfile{
		RemoteHost:    "127.0.0.1",
		RemotePort:    port,
		UUID:          testCDNUUID,
		ServerName:    testWSSHost,
		Path:          testWSSPath,
		TargetPort:    51820,
		ExtraRootsPEM: extraRoots,
	}
}

func wssOptions(t *testing.T, sp spec) *option.VMessOutboundOptions {
	t.Helper()
	opts, ok := sp.outbound.Options.(*option.VMessOutboundOptions)
	if sp.outbound.Type != C.TypeVMess || !ok {
		t.Fatalf("outbound = %s %T, want VMess", sp.outbound.Type, sp.outbound.Options)
	}
	return opts
}

// wss dials the node's own address with its hostname for SNI and Host, offering only
// HTTP/1.1 so a web server that speaks h2 can't take the upgrade off WebSocket.
func TestWSSDialsTheNodeByAddressUnderItsHostname(t *testing.T) {
	sp, err := buildWSS(testWSSProfile(8443, ""))
	if err != nil {
		t.Fatal(err)
	}
	opts := wssOptions(t, sp)
	if opts.Server != "127.0.0.1" || opts.ServerPort != 8443 {
		t.Fatalf("server = %s:%d, want the node address 127.0.0.1:8443", opts.Server, opts.ServerPort)
	}
	if opts.Transport == nil || opts.Transport.Type != C.V2RayTransportTypeWebsocket || opts.Transport.WebsocketOptions.Path != testWSSPath {
		t.Fatalf("transport = %+v, want a WebSocket on %s", opts.Transport, testWSSPath)
	}
	tls := opts.TLS
	if tls == nil || !tls.Enabled || tls.ServerName != testWSSHost {
		t.Fatalf("tls = %+v, want SNI %s", tls, testWSSHost)
	}
	if len(tls.ALPN) != 1 || tls.ALPN[0] != "http/1.1" {
		t.Fatalf("alpn = %v, want only http/1.1", tls.ALPN)
	}
	if !opts.GlobalPadding || !opts.AuthenticatedLength {
		t.Fatal("VMess padding and authenticated length are off")
	}
	if host := opts.Transport.WebsocketOptions.Headers["Host"]; len(host) != 1 || host[0] != testWSSHost {
		t.Fatalf("Host header = %v, want %s", host, testWSSHost)
	}
	if !strings.Contains(sp.remote, "(node.pangea.test), VMess over WebSocket") {
		t.Fatalf("remote = %q, want the hostname and protocol named", sp.remote)
	}
}

// The default sends no browser User-Agent: a filter that signs browsers in by cookie
// redirects one it sees, and a tunnel can't follow the redirect.
func TestWSSUserAgentPolicy(t *testing.T) {
	for _, tc := range []struct {
		policy     string
		wantUA     string
		wantOrigin bool
	}{
		{policy: "", wantUA: "", wantOrigin: false},
		{policy: "chrome", wantUA: browserUserAgent, wantOrigin: true},
		{policy: "okhttp/4.12.0", wantUA: "okhttp/4.12.0", wantOrigin: false},
	} {
		profile := testWSSProfile(443, "")
		profile.UserAgent = tc.policy
		sp, err := buildWSS(profile)
		if err != nil {
			t.Fatal(err)
		}
		headers := wssOptions(t, sp).Transport.WebsocketOptions.Headers
		ua := ""
		if got := headers["User-Agent"]; len(got) > 0 {
			ua = got[0]
		}
		if ua != tc.wantUA {
			t.Errorf("policy %q: User-Agent = %q, want %q", tc.policy, ua, tc.wantUA)
		}
		if _, origin := headers["Origin"]; origin != tc.wantOrigin {
			t.Errorf("policy %q: Origin present = %v, want %v", tc.policy, origin, tc.wantOrigin)
		}
		if nonBrowser := strings.Contains(sp.remote, "non-browser User-Agent"); nonBrowser != (tc.policy == "") {
			t.Errorf("policy %q: remote = %q", tc.policy, sp.remote)
		}
	}
}

func TestWSSRefusesWhatWouldLeakOrMisroute(t *testing.T) {
	for name, mutate := range map[string]func(*state.WSSProfile){
		"hostname to dial":    func(p *state.WSSProfile) { p.RemoteHost = "node.pangea.test" },
		"address as SNI":      func(p *state.WSSProfile) { p.ServerName = "192.0.2.9" },
		"no SNI":              func(p *state.WSSProfile) { p.ServerName = " " },
		"no uuid":             func(p *state.WSSProfile) { p.UUID = "" },
		"no address":          func(p *state.WSSProfile) { p.RemoteHost = "" },
		"port out of range":   func(p *state.WSSProfile) { p.RemotePort = 70000 },
		"local port in range": func(p *state.WSSProfile) { p.LocalPort = -1 },
	} {
		profile := testWSSProfile(443, "")
		mutate(&profile)
		if _, err := NewWSS(nil).build(profile); err == nil || !strings.HasPrefix(err.Error(), "wss ") {
			t.Errorf("%s: err = %v, want one naming wss", name, err)
		}
	}
	profile := testWSSProfile(443, "")
	profile.RemoteHost = "2001:db8::7"
	if _, err := buildWSS(profile); err != nil {
		t.Errorf("an IPv6 node address was refused: %v", err)
	}
}

// startWSSNode runs the node's listener shape behind its web server: VMess over a
// WebSocket behind TLS that, like Caddy, would pick h2 if the client offered it.
func startWSSNode(t *testing.T, certPEM, keyPEM string) int {
	t.Helper()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()

	inbounds := inbound.NewRegistry()
	vmess.RegisterInbound(inbounds)
	outbounds := outbound.NewRegistry()
	direct.RegisterOutbound(outbounds)
	transports := dns.NewTransportRegistry()
	dnslocal.RegisterTransport(transports)
	ctx, cancel := context.WithCancel(context.Background())
	ctx = box.Context(ctx, inbounds, outbounds, endpoint.NewRegistry(), transports, boxservice.NewRegistry(), certificate.NewRegistry())
	listen := badoption.Addr(netip.MustParseAddr("127.0.0.1"))
	server, err := box.New(box.Options{Context: ctx, Options: option.Options{
		Log: &option.LogOptions{Level: "warn"},
		Inbounds: []option.Inbound{{Type: C.TypeVMess, Tag: "wss-vmess-in", Options: &option.VMessInboundOptions{
			ListenOptions: option.ListenOptions{Listen: &listen, ListenPort: uint16(port)},
			Users:         []option.VMessUser{{UUID: testCDNUUID}},
			InboundTLSOptionsContainer: option.InboundTLSOptionsContainer{TLS: &option.InboundTLSOptions{
				Enabled:     true,
				ALPN:        badoption.Listable[string]{"h2", "http/1.1"},
				Certificate: badoption.Listable[string]{certPEM},
				Key:         badoption.Listable[string]{keyPEM},
			}},
			Transport: &option.V2RayTransportOptions{
				Type:             C.V2RayTransportTypeWebsocket,
				WebsocketOptions: option.V2RayWebsocketOptions{Path: testWSSPath},
			},
		}}},
		Outbounds: []option.Outbound{{Type: C.TypeDirect, Tag: "direct"}},
	}})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		server.Close()
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		server.Close()
		cancel()
	})
	return port
}

// A filter that decrypts TLS with a CA the device trusts is let through: WireGuard inside
// the VMess stream keeps the traffic end to end. One the device doesn't trust is not.
func TestWSSCarriesThroughAnInterceptorTheDeviceTrusts(t *testing.T) {
	ca := newTestCA(t)
	certPEM, keyPEM := ca.leaf(t, testWSSHost)
	port := startWSSNode(t, certPEM, keyPEM)
	ctx := context.Background()

	refused := NewWSS(state.NewLogStore(50))
	err := refused.Start(ctx, testWSSProfile(port, ""))
	if err == nil {
		refused.Stop(ctx)
		t.Fatal("dial with only the system store succeeded against an untrusted CA")
	}
	if !strings.Contains(err.Error(), "inspecting TLS") {
		t.Fatalf("error does not name the untrusted certificate: %v", err)
	}

	trusted := NewWSS(state.NewLogStore(50))
	if err := trusted.Start(ctx, testWSSProfile(port, ca.pem)); err != nil {
		t.Fatalf("dial through a CA the device trusts failed: %v", err)
	}
	if !trusted.Status().Running {
		t.Fatal("wss reports not running after a successful start")
	}
	// The app is owed a notice: the filter sees the route's name and credential.
	deadline := time.Now().Add(5 * time.Second)
	for trusted.Status().Interceptor == "" && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := trusted.Status().Interceptor; got != "Pangea Test Inspection CA" {
		t.Fatalf("Interceptor = %q, want the inspecting CA named", got)
	}
	if err := trusted.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if got := trusted.Status().Interceptor; got != "" {
		t.Fatalf("Interceptor = %q after Stop, want it cleared", got)
	}
}

// Without roots of the user's own, no chain can be a filter's, so nothing is asked.
func TestInterceptedByNeedsTheUsersRoots(t *testing.T) {
	if got := (&refusalProbe{tag: probeTag}).interceptedBy(context.Background(), nil); got != "" {
		t.Fatalf("interceptedBy = %q with no user roots", got)
	}
}

// startCautionFilter answers every upgrade the way a TLS-inspecting filter with a caution
// policy does: a browser is sent to the filter's page to click through, anything else is
// refused outright.
func startCautionFilter(t *testing.T, certPEM, keyPEM string) int {
	t.Helper()
	cert, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"http/1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.UserAgent(), "Mozilla/") {
			http.Redirect(w, r, "https://gateway.filter.test/caution?url=https%3A%2F%2F"+r.Host+"%2F", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "<html><head><title>Website blocked</title></head></html>")
	})}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

// A refused upgrade says who refused it, where a browser would have been sent, and that
// the User-Agent changed the answer: what tells a caution policy from a blocked category.
func TestWSSRefusalSaysWhetherTheUserAgentMattered(t *testing.T) {
	ca := newTestCA(t)
	certPEM, keyPEM := ca.leaf(t, testWSSHost)
	port := startCautionFilter(t, certPEM, keyPEM)
	ctx := context.Background()

	for _, tc := range []struct {
		policy string
		want   []string
	}{
		{policy: "", want: []string{
			"403 Forbidden", `page titled "Website blocked"`,
			"with a browser's User-Agent the answer was 307 Temporary Redirect, redirecting to gateway.filter.test/caution",
			`certificate from "Pangea Test Inspection CA", a root only this user trusts`,
		}},
		{policy: "chrome", want: []string{
			"307 Temporary Redirect, redirecting to gateway.filter.test/caution",
			"without a browser's User-Agent the answer was 403 Forbidden",
		}},
	} {
		profile := testWSSProfile(port, ca.pem)
		profile.UserAgent = tc.policy
		m := NewWSS(state.NewLogStore(50))
		err := m.Start(ctx, profile)
		if err == nil {
			m.Stop(ctx)
			t.Fatalf("policy %q: the filter's refusal was taken for an upgrade", tc.policy)
		}
		t.Logf("policy %q: %v", tc.policy, err)
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("policy %q: error lacks %q:\n%v", tc.policy, want, err)
			}
		}
		if strings.Contains(err.Error(), "url=") || strings.Contains(err.Error(), testWSSHost+"%2F") {
			t.Errorf("policy %q: error carries the redirect's query: %v", tc.policy, err)
		}
	}
}
