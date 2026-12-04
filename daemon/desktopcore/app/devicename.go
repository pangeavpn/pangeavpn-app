package app

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/deviceName.ts: device names v2. Names are sealed under
// the account's names key, which is itself wrapped by a key derived from
// the account number (or handed over by the browser for an app token), so
// the hub stores names it cannot read.

const (
	namesSalt        = "pangea-names"
	nameKeyPrefix    = "wk1:"
	sealedNamePrefix = "zk2:"
	nameKeyAAD       = "nameKey"
)

// NameMax is the longest device name, in UTF-16 units as the TS counted.
const NameMax = 40

// The user-facing failures of a rename.
const (
	RenameNeedsAccountNumber = "Sign in with your account number to rename devices"
	NameKeyUnreadable        = "This account's device names key does not open with your account number"
	// RenameNeedsNamesKey is distinct from the account-number message: the
	// renderer tells the user to rename on the website or sign in with
	// their number instead.
	RenameNeedsNamesKey = "Signed in with the browser without this account's device names key"
)

var (
	accountNumber    = clientkit.MustCompileJS(`^[0-9A-HJKMNP-TV-Z]{24}$`, "")
	appToken         = clientkit.MustCompileJS(`^pgt1_[A-Za-z0-9_-]{43}$`, "")
	base64Text       = clientkit.MustCompileJS(`^[A-Za-z0-9+/]+={0,2}$`, "")
	numberSeparators = clientkit.MustCompileJS(`[\s-]`, "g")
	// C0/C1 controls and the bidi controls that can disguise a name.
	unsafeNameChars = clientkit.MustCompileJS(fmt.Sprintf(`[\p{Cc}%c%c%c%c-%c%c-%c]`,
		0x061C, 0x200E, 0x200F, 0x202A, 0x202E, 0x2066, 0x2069), "u")
)

// NormalizeAccountNumber uppercases (as JS does), drops whitespace and
// dashes, and maps the O/I/L lookalikes.
func NormalizeAccountNumber(raw string) string {
	s := numberSeparators.Replace(clientkit.JSToUpperCase(raw), "")
	s = strings.ReplaceAll(s, "O", "0")
	s = strings.ReplaceAll(s, "I", "1")
	return strings.ReplaceAll(s, "L", "1")
}

// NumberWrapKey derives the names wrap key from an account number; nil for
// a legacy token (the hub stores those readable). A nil credential is "".
func NumberWrapKey(credential *string) []byte {
	raw := ""
	if credential != nil {
		raw = *credential
	}
	normalized := NormalizeAccountNumber(raw)
	if !accountNumber.Test(normalized) {
		return nil
	}
	key, err := hkdf.Key(sha256.New, []byte(normalized), []byte(namesSalt), "wrap:number:v1", 32)
	if err != nil {
		return nil
	}
	return key
}

// IsAppToken reports a browser sign-in's own credential: `pgt1_` plus 32
// random bytes.
func IsAppToken(credential *string) bool {
	return credential != nil && appToken.Test(*credential)
}

// WrapKeyFor is the key that opens the account's wk1 nameKey. An account
// number derives it; an app token has only what the browser handed over
// (namesWrap), and is never itself turned into a key: that key would open
// nothing.
func WrapKeyFor(credential *string, namesWrap []byte) []byte {
	if IsAppToken(credential) {
		if len(namesWrap) == 32 {
			return namesWrap
		}
		return nil
	}
	return NumberWrapKey(credential)
}

// NewNameKey is a fresh 32-byte names key.
func NewNameKey() []byte {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return k
}

// SealValue is prefix + base64(nonce || AES-256-GCM(plain) || tag); a nil
// nonce is 12 fresh random bytes.
func SealValue(prefix string, key, plain []byte, aad string, nonce []byte) (string, error) {
	if nonce == nil {
		nonce = make([]byte, 12)
		_, _ = rand.Read(nonce)
	}
	gcm, err := gcmFor(key, len(nonce))
	if err != nil {
		return "", err
	}
	out := append(append([]byte{}, nonce...), gcm.Seal(nil, nonce, plain, []byte(aad))...)
	return prefix + base64.StdEncoding.EncodeToString(out), nil
}

func gcmFor(key []byte, nonceSize int) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("Invalid key length")
	}
	if nonceSize == 0 {
		return nil, errors.New("Invalid initialization vector")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithNonceSize(block, nonceSize)
}

// nodeBase64 is Buffer.from(text, "base64") for text that matched
// base64Text: padding ends the data, a lone trailing character is dropped,
// leftover bits are ignored.
func nodeBase64(text string) []byte {
	text = strings.TrimRight(text, "=")
	if len(text)%4 == 1 {
		text = text[:len(text)-1]
	}
	out, err := base64.RawStdEncoding.DecodeString(text)
	if err != nil {
		return nil
	}
	return out
}

// OpenValue undoes SealValue; ok is false for anything it cannot read, an
// empty plaintext included. stored is whatever the hub sent.
func OpenValue(prefix string, key []byte, stored any, aad string) ([]byte, bool) {
	text, isString := stored.(string)
	if len(key) != 32 || !isString || !strings.HasPrefix(text, prefix) {
		return nil, false
	}
	encoded := text[len(prefix):]
	if !base64Text.Test(encoded) {
		return nil, false
	}
	raw := nodeBase64(encoded)
	if len(raw) < 29 {
		return nil, false
	}
	gcm, err := gcmFor(key, 12)
	if err != nil {
		return nil, false
	}
	plain, err := gcm.Open(nil, raw[:12], raw[12:], []byte(aad))
	if err != nil {
		return nil, false
	}
	return plain, true
}

// WrapNameKey seals the names key k under wrapKey.
func WrapNameKey(wrapKey, k, nonce []byte) (string, error) {
	return SealValue(nameKeyPrefix, wrapKey, k, nameKeyAAD, nonce)
}

// UnwrapNameKey opens a wk1 names key; nil unless it is 32 bytes.
func UnwrapNameKey(wrapKey []byte, wrapped any) []byte {
	k, ok := OpenValue(nameKeyPrefix, wrapKey, wrapped, nameKeyAAD)
	if !ok || len(k) != 32 {
		return nil
	}
	return k
}

// SealName seals a device name, bound to the device's id (lowercased as JS does).
func SealName(k []byte, deviceID, name string, nonce []byte) (string, error) {
	return SealValue(sealedNamePrefix, k, []byte(name), clientkit.JSToLowerCase(deviceID), nonce)
}

// OpenName opens a zk2 name sealed for deviceID.
func OpenName(k []byte, deviceID string, sealed any) (string, bool) {
	plain, ok := OpenValue(sealedNamePrefix, k, sealed, clientkit.JSToLowerCase(deviceID))
	if !ok {
		return "", false
	}
	return clientkit.NodeUTF8Decode(plain), true
}

// CheckDeviceName trims a name and checks it like the mobile core does;
// raw is whatever the caller passed, and only a string can be a name.
func CheckDeviceName(raw any) (string, error) {
	trimmed := ""
	if s, ok := raw.(string); ok {
		trimmed = clientkit.JSTrim(s)
	}
	if n := clientkit.JSLength(trimmed); n < 1 || n > NameMax {
		return "", fmt.Errorf("Device name must be 1-%d characters", NameMax)
	}
	if unsafeNameChars.Test(trimmed) {
		return "", errors.New("Device name must not contain control characters")
	}
	return trimmed, nil
}

// The hub's lists are JSON the TS handled as plain objects: rows keep
// their key order and any fields this code does not know, so they are
// JSON.parse values (clientkit.JSONParse) here, with clientkit.Undefined
// for a property explicitly undefined.

func jsGet(v any, key string) any {
	if obj, ok := v.(clientkit.JSObject); ok {
		for _, p := range obj {
			if p.Key == key {
				return p.Value
			}
		}
	}
	return clientkit.Undefined
}

func jsTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t == t && t != 0
	case string:
		return t != ""
	}
	return v != clientkit.Undefined
}

// speaksNamesV2: `nameKey` is present, null at least, only on a hub that
// speaks names v2.
func speaksNamesV2(list any) bool {
	if list == nil || list == clientkit.Undefined {
		return false
	}
	return jsGet(list, "nameKey") != clientkit.Undefined
}

// rowID is row.id where the TS called a string method on it.
func rowID(row any, method string) (string, error) {
	switch id := jsGet(row, "id").(type) {
	case string:
		return id, nil
	case nil:
		return "", fmt.Errorf("Cannot read properties of null (reading '%s')", method)
	default:
		if id == clientkit.Undefined {
			return "", fmt.Errorf("Cannot read properties of undefined (reading '%s')", method)
		}
		return "", fmt.Errorf("deviceId.%s is not a function", method)
	}
}

// DisplayName is open(sealedName) || label || friendlyName || id.slice(0, 8),
// with JS truthiness, so a non-string label passes through as it is.
func DisplayName(row any, k []byte) (any, error) {
	id, err := rowID(row, "toLowerCase")
	if err != nil {
		return nil, err
	}
	if name, ok := OpenName(k, id, jsGet(row, "sealedName")); ok && name != "" {
		return name, nil
	}
	if label := jsGet(row, "label"); jsTruthy(label) {
		return label, nil
	}
	if friendly := jsGet(row, "friendlyName"); jsTruthy(friendly) {
		return friendly, nil
	}
	return clientkit.JSSlice(id, 0, 8), nil
}

// ShownDevices puts each row's display name in friendlyName and drops
// label and sealedName; an old hub's rows pass through otherwise
// untouched. list is the hub's parsed reply.
func ShownDevices(list any, credential *string, namesWrap []byte) ([]any, error) {
	v2 := speaksNamesV2(list)
	var k []byte
	if v2 {
		k = UnwrapNameKey(WrapKeyFor(credential, namesWrap), jsGet(list, "nameKey"))
	}
	if err := readable(list, "devices"); err != nil {
		return nil, err
	}
	rawDevices := jsGet(list, "devices")
	devices, ok := rawDevices.([]any)
	if !ok {
		if err := readable(rawDevices, "map"); err != nil {
			return nil, err
		}
		return nil, errors.New("list.devices.map is not a function")
	}
	out := make([]any, 0, len(devices))
	for _, device := range devices {
		if device == nil || device == clientkit.Undefined {
			return nil, fmt.Errorf("Cannot destructure property 'label' of 'device' as it is %s.", jsNullish(device))
		}
		obj := ownProps(device)
		row := clientkit.JSObject{}
		for _, p := range obj {
			if p.Key != "label" && p.Key != "sealedName" {
				row = append(row, p)
			}
		}
		if v2 {
			name, err := DisplayName(device, k)
			if err != nil {
				return nil, err
			}
			row = setProp(row, "friendlyName", name)
		}
		out = append(out, row)
	}
	return out, nil
}

func jsNullish(v any) string {
	if v == nil {
		return "null"
	}
	return "undefined"
}

// TypeError is a failure the TS hit as a JS TypeError, such as a property
// read on null or undefined.
type TypeError struct{ Message string }

func (e *TypeError) Error() string { return e.Message }

// readable is the TypeError a property read on null or undefined throws.
func readable(v any, property string) error {
	if v == nil || v == clientkit.Undefined {
		return &TypeError{fmt.Sprintf("Cannot read properties of %s (reading '%s')", jsNullish(v), property)}
	}
	return nil
}

// ownProps is what object rest/spread copies from a value: an object's
// properties, a string's indexed units, nothing from other primitives.
func ownProps(v any) clientkit.JSObject {
	switch t := v.(type) {
	case clientkit.JSObject:
		return t
	case string:
		var obj clientkit.JSObject
		for i, u := range clientkit.JSUnits(t) {
			obj = append(obj, clientkit.JSProp{Key: fmt.Sprint(i), Value: clientkit.JSFromUnits([]uint16{u})})
		}
		return obj
	case []any:
		var obj clientkit.JSObject
		for i, e := range t {
			obj = append(obj, clientkit.JSProp{Key: fmt.Sprint(i), Value: e})
		}
		return obj
	}
	return nil
}

// setProp is an assignment: an existing key keeps its place.
func setProp(obj clientkit.JSObject, key string, value any) clientkit.JSObject {
	for i, p := range obj {
		if p.Key == key {
			obj[i].Value = value
			return obj
		}
	}
	return append(obj, clientkit.JSProp{Key: key, Value: value})
}

// SealedRename is the rename body for a names v2 hub.
type SealedRename struct {
	DeviceID   string `json:"deviceId"`
	SealedName string `json:"sealedName"`
	NameKey    string `json:"nameKey,omitempty"`
}

// SealRename seals name under the account's key, creating that key when
// the hub has none. Only an account number may create it: an app token's
// handed-over wrap key can't be checked against anything until a key
// exists, and a wrong one would lock every other device out of the names.
func SealRename(list any, credential *string, deviceID, name string, namesWrap []byte) (SealedRename, error) {
	token := IsAppToken(credential)
	wrapKey := WrapKeyFor(credential, namesWrap)
	if wrapKey == nil {
		if token {
			return SealedRename{}, errors.New(RenameNeedsNamesKey)
		}
		return SealedRename{}, errors.New(RenameNeedsAccountNumber)
	}
	if err := readable(list, "nameKey"); err != nil {
		return SealedRename{}, err
	}
	if nameKey := jsGet(list, "nameKey"); jsTruthy(nameKey) {
		k := UnwrapNameKey(wrapKey, nameKey)
		if k == nil {
			if token {
				return SealedRename{}, errors.New(RenameNeedsNamesKey)
			}
			return SealedRename{}, errors.New(NameKeyUnreadable)
		}
		sealed, err := SealName(k, deviceID, name, nil)
		return SealedRename{DeviceID: deviceID, SealedName: sealed}, err
	}
	if token {
		return SealedRename{}, errors.New(RenameNeedsNamesKey)
	}
	k := NewNameKey()
	sealed, err := SealName(k, deviceID, name, nil)
	if err != nil {
		return SealedRename{}, err
	}
	wrapped, err := WrapNameKey(wrapKey, k, nil)
	return SealedRename{DeviceID: deviceID, SealedName: sealed, NameKey: wrapped}, err
}

// PlainRename is the rename body for a hub that predates names v2.
type PlainRename struct {
	DeviceID     string `json:"deviceId"`
	FriendlyName string `json:"friendlyName"`
}

// HubCall makes one hub request and returns its parsed reply; body is nil
// for a request without one.
type HubCall func(ctx context.Context, method, route string, body any) (any, error)

// nameKeyExists is the TS's `err instanceof Error &&
// err.message.includes("NAME_KEY_EXISTS")`. An error that knows whether it
// was a JS Error says so; any other Go error counts as one.
func nameKeyExists(err error) bool {
	var js interface{ JSIsError() bool }
	if errors.As(err, &js) && !js.JSIsError() {
		return false
	}
	return strings.Contains(err.Error(), "NAME_KEY_EXISTS")
}

// RenameDevice renames deviceID, sealing the name on a v2 hub. It retries
// once when another device created the account's key between the list and
// the rename; any other failure, the hub's included, is returned as is.
func RenameDevice(ctx context.Context, call HubCall, credential *string, deviceID string, name any, namesWrap []byte) error {
	trimmed, err := CheckDeviceName(name)
	if err != nil {
		return err
	}
	for retried := false; ; retried = true {
		list, err := call(ctx, "GET", "/api/device/list", nil)
		if err != nil {
			return err
		}
		if !jsTruthy(list) || !speaksNamesV2(list) {
			_, err := call(ctx, "POST", "/api/device/rename", PlainRename{DeviceID: deviceID, FriendlyName: trimmed})
			return err
		}
		body, err := SealRename(list, credential, deviceID, trimmed, namesWrap)
		if err != nil {
			return err
		}
		_, err = call(ctx, "POST", "/api/device/rename", body)
		if err == nil {
			return nil
		}
		if retried || body.NameKey == "" || !nameKeyExists(err) {
			return err
		}
	}
}
