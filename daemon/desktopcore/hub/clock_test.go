package hub

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"testing"
	"time"
)

func TestReplyProvesItsSender(t *testing.T) {
	soon := time.Now().Add(time.Hour)
	real := makeCert(t, "hub", []string{"api.pangeavpn.org"}, nil, soon)
	wild := makeCert(t, "hub", []string{"*.pangeavpn.org"}, nil, soon)
	other := makeCert(t, "hub", []string{"api.pangeavpn.org"}, nil, soon)
	elsewhere := makeCert(t, "filter", []string{"example.com"}, nil, soon)
	roots := x509.NewCertPool()
	for _, c := range []testCert{real, wild, elsewhere} {
		roots.AddCert(c.cert)
	}
	date := func(t time.Time) [][2]string { return [][2]string{{"date", t.UTC().Format(http.TimeFormat)}} }
	over := func(c testCert) *tls.ConnectionState {
		return &tls.ConnectionState{PeerCertificates: []*x509.Certificate{c.cert}}
	}
	for name, c := range map[string]struct {
		res  Response
		want bool
	}{
		"the hub":                      {Response{TLS: over(real), Headers: date(time.Now())}, true},
		"the hub, refusing":            {Response{Status: 400, TLS: over(real), Headers: date(time.Now())}, true},
		"a certificate for the domain": {Response{TLS: over(wild), Headers: date(time.Now())}, true},
		"signed by nobody known":       {Response{TLS: over(other), Headers: date(time.Now())}, false},
		"for another name":             {Response{TLS: over(elsewhere), Headers: date(time.Now())}, false},
		"dated after the certificate":  {Response{TLS: over(real), Headers: date(soon.Add(time.Hour))}, false},
		"dated before the certificate": {Response{TLS: over(real), Headers: date(time.Now().Add(-48 * time.Hour))}, false},
		"no date":                      {Response{TLS: over(real)}, false},
		"an unreadable date":           {Response{TLS: over(real), Headers: [][2]string{{"date", "yesterday"}}}, false},
		"no certificate":               {Response{TLS: &tls.ConnectionState{}, Headers: date(time.Now())}, false},
		"no TLS":                       {Response{Headers: date(time.Now())}, false},
	} {
		if got := c.res.CameFrom("api.pangeavpn.org", roots); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestHubRootsAreReadable(t *testing.T) {
	bare, _ := x509.SystemCertPool()
	if bare == nil {
		bare = x509.NewCertPool()
	}
	if hubRoots().Equal(bare) {
		t.Error("Cloudflare's roots were not added")
	}
	if !x509.NewCertPool().AppendCertsFromPEM(cloudflareOriginRoots) {
		t.Error("no certificate in the file")
	}
}
