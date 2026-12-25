package sbrelay

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

func validHysteria2Profile() state.Hysteria2Profile {
	return state.Hysteria2Profile{
		RemoteHost:   "hy2.example.com",
		RemotePort:   443,
		ServerName:   "hy2.example.com",
		Password:     "auth-pw",
		ObfsPassword: "obfs-pw",
		UpMbps:       100,
		DownMbps:     200,
	}
}

func hysteria2Options(t *testing.T, profile state.Hysteria2Profile) (spec, *option.Hysteria2OutboundOptions) {
	t.Helper()
	sp, err := buildHysteria2(profile)
	if err != nil {
		t.Fatalf("buildHysteria2: %v", err)
	}
	opts, ok := sp.outbound.Options.(*option.Hysteria2OutboundOptions)
	if sp.outbound.Type != C.TypeHysteria2 || !ok {
		t.Fatalf("outbound = %s %T, want Hysteria2", sp.outbound.Type, sp.outbound.Options)
	}
	return sp, opts
}

func TestHysteria2ValidatesTheProfile(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(p *state.Hysteria2Profile)
		wantErr bool
	}{
		{"valid", func(p *state.Hysteria2Profile) {}, false},
		{"missing remoteHost", func(p *state.Hysteria2Profile) { p.RemoteHost = "" }, true},
		{"zero remotePort", func(p *state.Hysteria2Profile) { p.RemotePort = 0 }, true},
		{"missing password", func(p *state.Hysteria2Profile) { p.Password = "" }, true},
		{"missing obfsPassword", func(p *state.Hysteria2Profile) { p.ObfsPassword = "" }, true},
		{"negative localPort", func(p *state.Hysteria2Profile) { p.LocalPort = -1 }, true},
		{"negative upMbps", func(p *state.Hysteria2Profile) { p.UpMbps = -1 }, true},
		{"negative downMbps", func(p *state.Hysteria2Profile) { p.DownMbps = -1 }, true},
		{"insecure without a pin", func(p *state.Hysteria2Profile) { p.Insecure = true }, true},
		{"pin that is not base64", func(p *state.Hysteria2Profile) { p.PinSHA256 = "not-valid-base64!!" }, true},
		{"pin that is no SHA-256", func(p *state.Hysteria2Profile) { p.PinSHA256 = "AQIDBA==" }, true},
		{"valid remotePorts", func(p *state.Hysteria2Profile) { p.RemotePorts = []string{"20000:29999", "40000:40000"} }, false},
		{"remotePorts no colon", func(p *state.Hysteria2Profile) { p.RemotePorts = []string{"20000-29999"} }, true},
		{"remotePorts reversed", func(p *state.Hysteria2Profile) { p.RemotePorts = []string{"29999:20000"} }, true},
		{"remotePorts out of range", func(p *state.Hysteria2Profile) { p.RemotePorts = []string{"20000:70000"} }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := validHysteria2Profile()
			tc.mutate(&profile)
			_, err := buildHysteria2(profile)
			if tc.wantErr != (err != nil) {
				t.Fatalf("err = %v, want an error: %t", err, tc.wantErr)
			}
			if err != nil && !strings.HasPrefix(err.Error(), "hysteria2 ") {
				t.Fatalf("err = %v, want one naming hysteria2", err)
			}
		})
	}
}

func TestHysteria2MapsTheProfileOntoTheOutbound(t *testing.T) {
	previous := ProtectPath
	t.Cleanup(func() { ProtectPath = previous })
	ProtectPath = "/data/app/protect.sock"

	profile := validHysteria2Profile()
	profile.LocalPort = 51999
	profile.TargetPort = 51823
	profile.Insecure = true
	pin := bytes.Repeat([]byte{7}, 32)
	profile.PinSHA256 = base64.StdEncoding.EncodeToString(pin)
	sp, opts := hysteria2Options(t, profile)

	if sp.targetHost != "127.0.0.1" || sp.targetPort != 51823 || sp.localPort != 51999 {
		t.Fatalf("relay = %s:%d on local port %d, want 127.0.0.1:51823 on 51999", sp.targetHost, sp.targetPort, sp.localPort)
	}
	if opts.Server != profile.RemoteHost || opts.ServerPort != uint16(profile.RemotePort) {
		t.Fatalf("server = %s:%d, want %s:%d", opts.Server, opts.ServerPort, profile.RemoteHost, profile.RemotePort)
	}
	if opts.ProtectPath != ProtectPath {
		t.Fatalf("ProtectPath = %q, want %q", opts.ProtectPath, ProtectPath)
	}
	if opts.Password != profile.Password {
		t.Fatalf("password = %q, want %q", opts.Password, profile.Password)
	}
	if opts.Obfs == nil || opts.Obfs.Type != "salamander" || opts.Obfs.Password != profile.ObfsPassword {
		t.Fatalf("obfs = %+v, want salamander with %q", opts.Obfs, profile.ObfsPassword)
	}
	if opts.UpMbps != profile.UpMbps || opts.DownMbps != profile.DownMbps {
		t.Fatalf("mbps = %d/%d, want %d/%d", opts.UpMbps, opts.DownMbps, profile.UpMbps, profile.DownMbps)
	}
	if opts.TLS == nil || !opts.TLS.Enabled || !opts.TLS.Insecure || opts.TLS.ServerName != profile.ServerName {
		t.Fatalf("tls = %+v, want enabled+insecure+serverName=%q", opts.TLS, profile.ServerName)
	}
	if len(opts.TLS.CertificatePublicKeySHA256) != 1 || !bytes.Equal(opts.TLS.CertificatePublicKeySHA256[0], pin) {
		t.Fatalf("cert pin = %v, want %v", opts.TLS.CertificatePublicKeySHA256, pin)
	}

	profile.TargetPort = 0
	if sp, _ := hysteria2Options(t, profile); sp.targetPort != state.DefaultWireGuardPort {
		t.Fatalf("target port = %d without one in the profile, want WireGuard's %d", sp.targetPort, state.DefaultWireGuardPort)
	}
}

func TestHysteria2HopsPortsOnlyWhenTheProfileNamesThem(t *testing.T) {
	profile := validHysteria2Profile()
	profile.RemotePorts = []string{"20000:29999", "40000:40000"}
	_, opts := hysteria2Options(t, profile)
	if len(opts.ServerPorts) != 2 || opts.ServerPorts[0] != "20000:29999" || opts.ServerPorts[1] != "40000:40000" {
		t.Fatalf("ServerPorts = %v, want the two ranges", opts.ServerPorts)
	}
	if time.Duration(opts.HopInterval) != hysteria2HopInterval {
		t.Fatalf("HopInterval = %s, want %s", time.Duration(opts.HopInterval), hysteria2HopInterval)
	}

	if _, opts := hysteria2Options(t, validHysteria2Profile()); len(opts.ServerPorts) != 0 || opts.HopInterval != 0 {
		t.Fatalf("without RemotePorts: ServerPorts=%v HopInterval=%v, want empty/0", opts.ServerPorts, opts.HopInterval)
	}
}

func TestHysteria2WhenNotRunning(t *testing.T) {
	ctx := context.Background()
	m := NewHysteria2(state.NewLogStore(10))
	if err := m.Start(ctx, state.Hysteria2Profile{}); err == nil {
		t.Fatal("an empty profile started")
	}
	if status := m.Status(); status.Running || m.BoundLocalPort() != 0 {
		t.Fatalf("running=%t on port %d after a refused Start", status.Running, m.BoundLocalPort())
	}
	if err := m.WaitForSession(ctx, 0); err == nil {
		t.Fatal("WaitForSession found a session on a manager that never started")
	}
	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop on a manager that never started: %v", err)
	}
}
