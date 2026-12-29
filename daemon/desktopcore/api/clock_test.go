package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net/http"
	"testing"
	"time"

	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
)

// clockHub answers every request on the bare address with a refusal, as the hub does for a clock far off.
type clockHub struct {
	DefaultTransport
	date  time.Time
	cert  *x509.Certificate
	asked int
}

func (h *clockHub) HTTPSRequest(context.Context, string, string, string, []dhub.Header, string) (*dhub.Response, error) {
	h.asked++
	return &dhub.Response{
		Status:  400,
		Headers: [][2]string{{"date", h.date.UTC().Format(http.TimeFormat)}},
		Body:    `{"code":"ENVELOPE_STALE"}`,
		TLS:     &tls.ConnectionState{PeerCertificates: []*x509.Certificate{h.cert}},
	}, nil
}

func clockClient(t *testing.T, now func() time.Time) (*Client, *clockHub) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{"*.pangeavpn.org"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	h := &clockHub{date: time.Now(), cert: cert}
	c := New(Options{
		Transport: h, Now: now, Logf: t.Logf,
		Interfaces: func() []dhub.NamedInterface { return nil },
		Seal: func(context.Context, string, string, []dhub.Header, []byte, dhub.Encapsulator) (*dhub.SealedRequest, error) {
			return &dhub.SealedRequest{Route: "/v2/secure"}, nil
		},
	})
	c.SetLicenseKey("KEY")
	c.hubRoots = x509.NewCertPool()
	c.hubRoots.AddCert(cert)
	c.cachedHubIP, c.dohEnabled, c.deadDropEnabled = "203.0.113.9", false, false
	c.hubMethods.DirectIP, c.hubMethods.Reality, c.hubMethods.Shadowsocks, c.hubMethods.Fronted, c.hubMethods.Normal = true, false, false, false, false
	return c, h
}

func ask(c *Client) { _, _ = c.GetServers(context.Background()) }

// A clock that is days behind is refused, and still learns the time from the refusal.
func TestRefusalTellsTheTime(t *testing.T) {
	behind := 72 * time.Hour
	c, _ := clockClient(t, func() time.Time { return time.Now().Add(-behind) })
	if got := c.HubTime(); !got.IsZero() {
		t.Errorf("%v before the hub was asked", got)
	}
	ask(c)
	if off := time.Until(c.HubTime()).Abs(); off > 2*time.Second {
		t.Errorf("%v off", off)
	}
}

// The direct path checks no certificate: anybody on the way can answer there, but not set the clock.
func TestOnlyTheHubTellsTheTime(t *testing.T) {
	c, h := clockClient(t, time.Now)
	roots := c.hubRoots
	c.hubRoots = x509.NewCertPool()
	h.date = time.Now().Add(30 * time.Minute)
	ask(c)
	if got := c.HubTime(); h.asked == 0 || !got.IsZero() {
		t.Errorf("took %v from a stranger (asked %d times)", got, h.asked)
	}

	// Another server's reply, a relay's say, leaves the hub's in place.
	c.hubRoots = roots
	relay := *h.cert
	relay.DNSNames = []string{"relay.example.com"}
	c.mu.Lock()
	c.noteHubTime(&dhub.Response{
		Headers: [][2]string{{"date", time.Now().Add(5 * time.Hour).UTC().Format(http.TimeFormat)}},
		TLS:     &tls.ConnectionState{PeerCertificates: []*x509.Certificate{&relay}},
	})
	c.mu.Unlock()
	if ahead := time.Until(c.HubTime()).Round(time.Minute); ahead != 30*time.Minute {
		t.Errorf("%v ahead, want the hub's 30 minutes", ahead)
	}
}

// A search that failed holds the next one off for a while, by a clock that may be set back meanwhile.
func TestClockSetBackDoesNotHoldTheHubOff(t *testing.T) {
	ahead := 72 * time.Hour
	c, h := clockClient(t, func() time.Time { return time.Now().Add(ahead) })
	ask(c)
	first := h.asked
	ask(c)
	if h.asked != first {
		t.Fatal("no pause after a failed search")
	}
	ahead = 0
	ask(c)
	if h.asked == first {
		t.Error("the hub is not asked until the old time comes round again")
	}
}
