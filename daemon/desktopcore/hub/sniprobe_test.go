package hub

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sniProbe.ts has no test of its own.

// The self-signed fixture from hubTransport.test.ts; Node's
// X509Certificate(...).publicKey.export({type:"spki"}) hashes to the pin below.
const fixtureCert = `-----BEGIN CERTIFICATE-----
MIIDJTCCAg2gAwIBAgIUAQ53rDPhTKZ1zz28ttwM2ShAHWgwDQYJKoZIhvcNAQEL
BQAwFDESMBAGA1UEAwwJbG9jYWxob3N0MB4XDTI2MDgwNzIyNDMyNFoXDTM2MDgw
NDIyNDMyNFowFDESMBAGA1UEAwwJbG9jYWxob3N0MIIBIjANBgkqhkiG9w0BAQEF
AAOCAQ8AMIIBCgKCAQEAxvAF2IzBsvBgPYNXpreO5c6fXBi75iDOfSZfU0dah/T9
xstmRYGLyRrrPqomoGrFlspK07dC1scxWivBAI/ISWwQ4l0/OIHF/aZyD+ptdhNA
KYQ/ucopQCp4chILQOP1fDdCHwnEPwMN/BA+45BO3kQVeJrvxkVy+5UC7PJAcaj6
A9siovdbXZsVYFlSq2C2tM1xo5rfnOUQi06sz1CO1tiMLNtp/4DwdKWz6d6deaPg
2N1VTIf0EGkgdsDaarCEPPNB9RkhaSDgjcbfjkPIIP6EKpjb7fg484zdusDvUGGl
RltbSIT/7Cey/zmQiggvOP9UL5AFr18sTUrSYdfoJwIDAQABo28wbTAdBgNVHQ4E
FgQUocNV+84VXN7+fZ2rCRHYr92YbAAwHwYDVR0jBBgwFoAUocNV+84VXN7+fZ2r
CRHYr92YbAAwDwYDVR0TAQH/BAUwAwEB/zAaBgNVHREEEzARgglsb2NhbGhvc3SH
BH8AAAEwDQYJKoZIhvcNAQELBQADggEBAJvS9JINlKWeKiNuPoFEMLUCmS6473Ih
EuWr4aqXaGVozjU2CDad1rflQeHk7fl1/NRY2HUoMVECggWXCydwedDSO7udAgP8
Lj/zn3ZznLCYIJFkztEBWIL6L61TFpYQOkWNkuiUwAK5wvsY/RKvEM7cNDhB/gyc
Q17Nq4mWgmdbwwSEM9WY3m07XudVYYAIGPRo30i40vwO0dU4IWTDadIABLh3MGNS
nq1MtOyZNq1fMxlwRQPskSqfjYfRPZHEKlmKjQvh57hlr+wkoVs9l1Q4hSJ6BCXp
jbbgQJa6+yDGJ92Np9kIIK0p6MdG0xtcLlmqmnFvyVxLVvRyhMAK24k=
-----END CERTIFICATE-----`

func TestSpkiPinMatchesNode(t *testing.T) {
	block, _ := pem.Decode([]byte(fixtureCert))
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if got := spkiPin(cert); got != "+ZCPOtbyOMtoikNtOvbXZvy+MOwzfh1VKeZASQmWdkU=" {
		t.Fatalf("pin %s", got)
	}
	if spkiPin(nil) != "" {
		t.Fatal("no certificate, no pin")
	}
	if got := probeName(cert.Issuer); got != "localhost" {
		t.Fatalf("issuer %q", got)
	}
}

// startTLSNode serves c and records the SNI each client named.
func startTLSNode(t *testing.T, c testCert, snis chan<- string) SniProbeTarget {
	t.Helper()
	cfg := newTLSConfig(c)
	cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		snis <- hello.ServerName
		return nil, nil
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.(*tls.Conn).Handshake()
				buf := make([]byte, 1)
				_, _ = conn.Read(buf)
			}()
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return SniProbeTarget{Host: "127.0.0.1", Port: addr.Port}
}

func TestProbeSniVerdicts(t *testing.T) {
	node := makeCert(t, "node", nil, nil, time.Now().Add(time.Hour))
	snis := make(chan string, 16)
	target := startTLSNode(t, node, snis)
	ctx := context.Background()

	// No pins: a self-signed certificate can only be the node.
	out := ProbeSni(ctx, target, "www.example.com", time.Second)
	if out.Verdict != SniVerdictNode || *out.Issuer != "node" || *out.Subject != "node" || out.Pin != spkiPin(node.cert) || out.Error != "" {
		t.Fatalf("unpinned: %+v", out)
	}
	if got := <-snis; got != "www.example.com" {
		t.Fatalf("SNI sent %q", got)
	}

	pinned := target
	pinned.Pins = []string{spkiPin(node.cert)}
	if out := ProbeSni(ctx, pinned, "a.example", time.Second); out.Verdict != SniVerdictNode {
		t.Fatalf("pinned: %+v", out)
	}
	pinned.Pins = []string{"somethingElse"}
	out = ProbeSni(ctx, pinned, "a.example", time.Second)
	if out.Verdict != SniVerdictIntercepted || !strings.Contains(FormatSniOutcome(out), "| pin-mismatch |") {
		t.Fatalf("mismatch: %+v %s", out, FormatSniOutcome(out))
	}

	reality := target
	reality.IssuerOnly = true
	if out := ProbeSni(ctx, reality, "a.example", time.Second); out.Verdict != SniVerdictTransparent {
		t.Fatalf("issuerOnly, plain issuer: %+v", out)
	}
	zscaler := makeCert(t, "Zscaler Root CA", nil, nil, time.Now().Add(time.Hour))
	ztarget := startTLSNode(t, zscaler, make(chan string, 16))
	ztarget.IssuerOnly = true
	if out := ProbeSni(ctx, ztarget, "a.example", time.Second); out.Verdict != SniVerdictIntercepted {
		t.Fatalf("issuerOnly, interceptor issuer: %+v", out)
	}
}

func TestProbeSniFailures(t *testing.T) {
	ctx := context.Background()
	silent, _ := net.Listen("tcp", "127.0.0.1:0")
	defer silent.Close()
	go func() {
		for {
			conn, err := silent.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
		}
	}()
	port := silent.Addr().(*net.TCPAddr).Port
	out := ProbeSni(ctx, SniProbeTarget{Host: "127.0.0.1", Port: port}, "x", 200*time.Millisecond)
	if out.Verdict != SniVerdictFailed || out.Error != "timeout" || out.Issuer != nil {
		t.Fatalf("silent: %+v", out)
	}

	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadPort := dead.Addr().(*net.TCPAddr).Port
	dead.Close()
	out = ProbeSni(ctx, SniProbeTarget{Host: "127.0.0.1", Port: deadPort}, "x", 2*time.Second)
	if out.Verdict != SniVerdictFailed || out.Error == "" {
		t.Fatalf("refused: %+v", out)
	}
}

func TestCollectSniProbeReport(t *testing.T) {
	node := makeCert(t, "node", nil, nil, time.Now().Add(time.Hour))
	target := startTLSNode(t, node, make(chan string, 16))
	report := CollectSniProbe(context.Background(), target, []string{"a.example", "b.example"})
	lines := strings.Split(report, "\n")
	if len(lines) != 3 || lines[0] != "## tls sni probe (127.0.0.1:"+strconv.Itoa(target.Port)+")" {
		t.Fatalf("report:\n%s", report)
	}
	line := regexp.MustCompile(`^a\.example \| node \| issuer="node" \| subject="node" \| \d+ms$`)
	if !line.MatchString(lines[1]) || !strings.HasPrefix(lines[2], "b.example | node | ") {
		t.Fatalf("report:\n%s", report)
	}
}
