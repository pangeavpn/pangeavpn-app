package hub

import (
	"crypto/x509"
	_ "embed"
	"net/http"
	"sync"
	"time"
)

// The hub's own address answers with a certificate Cloudflare made for pangeavpn.org, under these roots of
// theirs (developers.cloudflare.com/ssl/origin-configuration/origin-ca, valid until August 2029).
//
//go:embed cloudflare_origin_roots.pem
var cloudflareOriginRoots []byte

var hubRoots = sync.OnceValue(func() *x509.CertPool {
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	roots.AppendCertsFromPEM(cloudflareOriginRoots)
	return roots
})

// Date is what the answering server's clock said, zero without a readable Date header.
func (r *Response) Date() time.Time {
	for _, h := range r.Headers {
		if h[0] == "date" {
			t, _ := http.ParseTime(h[1])
			return t
		}
	}
	return time.Time{}
}

// CameFrom says whether the reply's connection proved to be hostname's. The certificate is judged at the
// reply's own date: whoever asks may have a clock that is wrong.
func (r *Response) CameFrom(hostname string, roots *x509.CertPool) bool {
	date := r.Date()
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 || date.IsZero() {
		return false
	}
	if roots == nil {
		roots = hubRoots()
	}
	intermediates := x509.NewCertPool()
	for _, c := range r.TLS.PeerCertificates[1:] {
		intermediates.AddCert(c)
	}
	_, err := r.TLS.PeerCertificates[0].Verify(x509.VerifyOptions{
		DNSName: hostname, Roots: roots, Intermediates: intermediates, CurrentTime: date,
	})
	return err == nil
}
