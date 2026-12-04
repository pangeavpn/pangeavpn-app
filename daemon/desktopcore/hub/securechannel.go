package hub

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/securechannel"
)

// Port of apps/desktop/src/main/secureChannel.ts. The wire format (X25519 +
// ML-KEM-768, HKDF-SHA256, AES-256-GCM with a random 12-byte IV, the reply
// bound to its request through the associated data, standard padded base64)
// is byte for byte the TS one; the key schedule itself is the one
// daemon/internal/securechannel and the hub already share.

// Server X25519 public key (raw 32 bytes, base64)
const serverPublicKeyB64 = "dCdC/tJM0oSQPUDROrrZeGR8VUgww2YPUPHlaDhqWFM="

// ServerKEMPublicKeyB64 is the server ML-KEM-768 public key (raw 1184 bytes,
// base64). Every hub request is sealed on /v2/secure against it; there is no
// v1 fallback.
const ServerKEMPublicKeyB64 = "+VGdrHyFbqe1VCAIXhqVUKClytKNWNWF/ewL9SBBcNieILpWldUaXKyLxMxEZROHnFiDgRAfJ0cKfUh6a1Y6bIhDIZddpMc0kWHPbIUmHahUspeVHEbOICq7WZd7JIHIFCmY7gTMinDLcLLJXtJyOpk6XUAT4IQd3fNPVcuqeziGeZfPZeG1aeVYaXUR18Kv2VbHDGUp/fslJKMrv7jKYGR0CGHHNfucsrMF4GlVRYcSkXJHwao78pydQZEP+xYqDZkXEopAk0k94ORoJ1MmeUUZXFk47Lur58QxSXSeuzNrTcsdkNiomJK9m+mATsu1DluGOfyhuexzRrp8zWIPmzqpkLeG/PQOksVrOPKwd9OAEkavX9s6GVdBpad3bPsFdcxBNxt9GddxX9nAH4ybwqdoZtBcjksILlOMkMJb/MjL2ZkdjlIV+ZDNj/EJeIxl3tlqlMC2cewlZ9QBhHeOSsy47Fp50ChcifxcH/Z847grJCEeWeJ4RlTNqXMq3MY+v/bOldMWdfyacRG5+GdahZQM+fVQI8JmLiZd3kuKhPk15RGbMQADgCk9MJpUWkhxoewyBTbI3Oy659gXzxRq8IC0o1AvQroYBFI0+0pLWugF/sc7Yfl+6FOZo3TGqwm6PZbHtsEHKYdVV0OUiahC06K2lEPHGKBEQay6pIwVE5M4Twp+igzNrNjD17F9u9k2rmRvBhldPqq2Z0cnmrIsvqRhM2x+0bmH5ltXDBh3OEtOfmkNRiIHTfiqZnMS23hVArABO2MZoCMb4ppzzdR32vsOdfsBdNW9b4cmtNWtfcpf+LCKnpQJlmwe2SiVizMqUci/YtubJAtWpVA5A/isgdWbdRwWstwrLzt7+DTAkrQ7AgEbbCiwcyZL9eUjKAUfKBE5/ugD3UKx/lqDLZcP/vpLpFN+7llq/ARbFEmO9jQqUOhlB/uN5Ll7s+hb1PZCiUQXbWqpQ3UkVjWH57Ib21dkuiKbXqFefGJLU4Nbt7VQVMSsdWK5cnlY5PtYRqsO+DaTPXyf8YKAq5h3MYZ+TKl6E6AbIVkyHSh48QvP+EJ1WkGvihWRieG5EfG1qlRAsOkvScMxuXF66mt2ZiBZAO3Ax5YxvYIgjsibDSQ+v8pf9CZ4guwnBek3u8UXFGNR4mcuktkndvJzmwxatDAsTZkP1CR6MJFtSSMUaWxd0wureDy1TIU2ZGUSOhqje6KuyAJlysu959IxnqnEIURQBoFhL9yIVXcKKrmLctEhGSItPkUnRnI1AnLFEwTL/vGH82pdntfKBqRLRXdvYTWcIbUi1peaRQifvIdTJuK/u5hGxBBIVvaZ7uLCRSx34uUoMtKmfOhb7vJvcLvG96LGuLs+ICxMPhoRDBZtsORR+HgEhNItoWKm7aZBAXSM6AOujLy18EwSZVZdWuYfm+UQ7jkxv5eLeOg0ueAG6QReySF9BDErtYW3iIs/GYpExfKdMiTK2beC1RhbaLFRb6EkiiIUuQoEkDd/8sdUEelAVpZWvCwNngudPMgPzOx7G+FUUyXRUq8XMc/PUOlMmE3Y8Vp4XWxR9BF6mtpYbalmXlY="

// SecureRoute is the only hub route a sealed request is posted to.
const SecureRoute = "/v2/secure"

const (
	kemCiphertextSize   = 1088
	kemSharedSecretSize = 32
	gcmIVSize           = 12
	gcmTagSize          = 16
)

// EncryptedEnvelopeV2 is the body posted to /v2/secure. The v2 envelope adds
// the ML-KEM ciphertext next to the ephemeral key. Field order is the TS
// object's, so the marshalled JSON is the bytes the Electron app sent.
type EncryptedEnvelopeV2 struct {
	Eph string `json:"eph"`
	KEM string `json:"kem"`
	IV  string `json:"iv"`
	CT  string `json:"ct"`
	Tag string `json:"tag"`
}

// SecureChannelUnavailableError means the request could not be sealed on
// /v2/secure, so it was never sent.
type SecureChannelUnavailableError struct {
	Detail string
}

func (e *SecureChannelUnavailableError) Error() string {
	return "Secure channel unavailable: " + e.Detail
}

// EncryptedResponse is the hub's sealed reply.
type EncryptedResponse struct {
	IV  string `json:"iv"`
	CT  string `json:"ct"`
	Tag string `json:"tag"`
}

// InnerResponse is a reply once opened.
type InnerResponse struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

// Header is one inner request header. A slice rather than a map, so the
// sealed JSON keeps the caller's order as the TS object did.
type Header struct {
	Name  string
	Value string
}

// SealedRequest is a request sealed for /v2/secure, and the way to read its reply.
type SealedRequest struct {
	Route    string
	Envelope EncryptedEnvelopeV2
	s2c      []byte
	aad      []byte
}

// Open reads the hub's reply to this request, as JSON.parse would: the
// plaintext is decoded as UTF-8 the way Buffer#toString does, then checked
// to be one JSON value. It fails for anything not sealed for this request.
func (s *SealedRequest) Open(encrypted EncryptedResponse) (json.RawMessage, error) {
	return OpenReply(s.s2c, s.aad, encrypted)
}

// OpenInner is Open decoded into the InnerResponse shape.
func (s *SealedRequest) OpenInner(encrypted EncryptedResponse) (InnerResponse, error) {
	raw, err := s.Open(encrypted)
	if err != nil {
		return InnerResponse{}, err
	}
	var inner InnerResponse
	err = json.Unmarshal(raw, &inner)
	return inner, err
}

// ReplyKey is what Open needs: the s2c key and the associated data. Only for
// carrying a sealed request across a process boundary (the conformance
// bridge, whose synchronous calls each run in a fresh process); see OpenReply.
func (s *SealedRequest) ReplyKey() (s2c, aad []byte) {
	return s.s2c, s.aad
}

// Encapsulator asks the daemon to encapsulate against a KEM public key. A nil
// result means the daemon has no such route.
type Encapsulator func(ctx context.Context, algorithm, kemPublicKey string) (*Encapsulation, error)

func serverPublicKey() []byte {
	raw, err := base64.StdEncoding.DecodeString(serverPublicKeyB64)
	if err != nil {
		panic("hub: invalid pinned server key: " + err.Error())
	}
	return raw
}

func ephemeralAgreement(serverKey []byte) (ephB64 string, sharedSecret []byte, err error) {
	curve := ecdh.X25519()
	server, err := curve.NewPublicKey(serverKey)
	if err != nil {
		return "", nil, err
	}
	ephPriv, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return "", nil, err
	}
	sharedSecret, err = ephPriv.ECDH(server)
	if err != nil {
		return "", nil, err
	}
	return base64.StdEncoding.EncodeToString(ephPriv.PublicKey().Bytes()), sharedSecret, nil
}

func gcmSeal(key []byte, plaintext string, aad []byte) (EncryptedResponse, error) {
	iv := make([]byte, gcmIVSize)
	if _, err := rand.Read(iv); err != nil {
		return EncryptedResponse{}, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return EncryptedResponse{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return EncryptedResponse{}, err
	}
	sealed := gcm.Seal(nil, iv, []byte(plaintext), aad)
	split := len(sealed) - gcmTagSize
	enc := base64.StdEncoding.EncodeToString
	return EncryptedResponse{IV: enc(iv), CT: enc(sealed[:split]), Tag: enc(sealed[split:])}, nil
}

// gcmOpen keeps Node's checks and messages. Like createDecipheriv it takes an
// IV of any non-zero length. Unlike setAuthTag it insists on the full 16-byte
// tag: Node still accepts 4 to 15 bytes (deprecated, DEP0182), which would
// let a forged reply pass on far fewer guessed bits. The hub only ever sends 16.
func gcmOpen(key []byte, encrypted EncryptedResponse, aad []byte) (string, error) {
	iv := nodeBase64Decode(encrypted.IV)
	if len(iv) == 0 {
		return "", errors.New("Invalid initialization vector")
	}
	tag := nodeBase64Decode(encrypted.Tag)
	if len(tag) != gcmTagSize {
		return "", fmt.Errorf("Invalid authentication tag length: %d", len(tag))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return "", err
	}
	ct := nodeBase64Decode(encrypted.CT)
	plaintext, err := gcm.Open(nil, iv, append(ct, tag...), aad)
	if err != nil {
		return "", errors.New("Unsupported state or unable to authenticate data")
	}
	return clientkit.JSDecodeUTF8(plaintext), nil
}

// The send time rides inside the ciphertext: the hub refuses envelopes sealed
// outside its window, so a captured request cannot be replayed indefinitely.
//
// innerRequestJSON writes what JSON.stringify({ method, route, headers, body,
// ts }) wrote: keys in that order, strings escaped as JSON.stringify escapes
// them, and no body key when body is nil (undefined). body is already JSON.
func innerRequestJSON(method, route string, headers []Header, body json.RawMessage, now time.Time) string {
	var b strings.Builder
	b.WriteString(`{"method":`)
	b.WriteString(clientkit.JSONQuote(method))
	b.WriteString(`,"route":`)
	b.WriteString(clientkit.JSONQuote(route))
	b.WriteString(`,"headers":{`)
	for i, h := range headers {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(clientkit.JSONQuote(h.Name))
		b.WriteByte(':')
		b.WriteString(clientkit.JSONQuote(h.Value))
	}
	b.WriteByte('}')
	if body != nil {
		b.WriteString(`,"body":`)
		b.Write(body)
	}
	b.WriteString(`,"ts":`)
	b.WriteString(strconv.FormatInt(now.UnixMilli(), 10))
	b.WriteByte('}')
	return b.String()
}

// DeriveV2Keys derives both v2 keys from the hybrid secret; exported so a
// test can play the hub.
func DeriveV2Keys(dhSecret, kemSecret []byte) (c2s, s2c []byte, err error) {
	return securechannel.DeriveKeys(dhSecret, kemSecret)
}

// V2AssociatedData is the bytes both directions authenticate, tying a reply
// to the request it answers.
func V2AssociatedData(ephB64, kemB64 string) []byte {
	return securechannel.AssociatedData(ephB64, kemB64)
}

// EncryptRequestV2 seals one request. body is the request body as JSON, nil
// for none. serverKey is the hub's raw X25519 key; nil uses the pinned one.
func EncryptRequestV2(method, route string, headers []Header, body json.RawMessage, kem Encapsulation, serverKey []byte) (*SealedRequest, error) {
	if serverKey == nil {
		serverKey = serverPublicKey()
	}
	kemSecret := nodeBase64Decode(kem.SharedSecret)
	if len(kemSecret) != kemSharedSecretSize {
		return nil, fmt.Errorf("KEM shared secret is %d bytes, want %d", len(kemSecret), kemSharedSecretSize)
	}
	if len(nodeBase64Decode(kem.KEMCiphertext)) != kemCiphertextSize {
		return nil, errors.New("KEM ciphertext has the wrong length")
	}
	ephB64, sharedSecret, err := ephemeralAgreement(serverKey)
	if err != nil {
		return nil, err
	}
	c2s, s2c, err := DeriveV2Keys(sharedSecret, kemSecret)
	if err != nil {
		return nil, err
	}
	// The ciphertext goes on the wire, and into the associated data, exactly
	// as the daemon spelled it.
	aad := V2AssociatedData(ephB64, kem.KEMCiphertext)
	sealed, err := gcmSeal(c2s, innerRequestJSON(method, route, headers, body, time.Now()), aad)
	if err != nil {
		return nil, err
	}
	return &SealedRequest{
		Route:    SecureRoute,
		Envelope: EncryptedEnvelopeV2{Eph: ephB64, KEM: kem.KEMCiphertext, IV: sealed.IV, CT: sealed.CT, Tag: sealed.Tag},
		s2c:      s2c,
		aad:      aad,
	}, nil
}

// OpenReply opens a reply under a sealed request's ReplyKey.
func OpenReply(s2c, aad []byte, encrypted EncryptedResponse) (json.RawMessage, error) {
	plaintext, err := gcmOpen(s2c, encrypted, aad)
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(plaintext)) {
		return nil, errors.New("Unexpected token in sealed reply: not valid JSON")
	}
	return json.RawMessage(plaintext), nil
}

// SealRequest seals a request with a fresh encapsulation from the daemon.
// The TS defaulted serverKEMPublicKey to the pinned key; Go callers pass
// ServerKEMPublicKeyB64.
//
// Only v2 exists: a request that cannot be sealed for it is refused rather
// than sent on the weaker v1 route, so neither the network nor a daemon that
// is down or restarting can push the client off post-quantum sealing.
func SealRequest(ctx context.Context, method, route string, headers []Header, body json.RawMessage, encapsulate Encapsulator, serverKEMPublicKey string) (*SealedRequest, error) {
	if serverKEMPublicKey == "" {
		return nil, &SecureChannelUnavailableError{Detail: "no hub KEM key pinned"}
	}
	if encapsulate == nil {
		return nil, &SecureChannelUnavailableError{Detail: "no daemon to encapsulate"}
	}
	kem, err := encapsulate(ctx, PQAlgorithm, serverKEMPublicKey)
	if err != nil {
		return nil, &SecureChannelUnavailableError{Detail: err.Error()}
	}
	if kem == nil {
		return nil, &SecureChannelUnavailableError{Detail: "daemon has no encapsulate route"}
	}
	return EncryptRequestV2(method, route, headers, body, *kem, nil)
}
