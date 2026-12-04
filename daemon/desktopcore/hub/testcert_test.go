package hub

import (
	"crypto/tls"
)

func newTLSConfig(c testCert) *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{c.cert.Raw}, PrivateKey: c.key, Leaf: c.cert}}}
}
