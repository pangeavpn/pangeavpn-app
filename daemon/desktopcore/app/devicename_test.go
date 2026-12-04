package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

type namesVectors struct {
	NamesKeyHex         string   `json:"names_key_hex"`
	AccountNumber       string   `json:"account_number"`
	AccountNumberInputs []string `json:"account_number_inputs"`
	DeviceID            string   `json:"device_id"`
	OtherDeviceID       string   `json:"other_device_id"`
	NumberWrapKeyHex    string   `json:"number_wrap_key_hex"`
	NameKey             struct {
		NonceHex string `json:"nonce_hex"`
		Sealed   string `json:"sealed"`
	} `json:"name_key"`
	SealedNames []struct {
		Plain    string `json:"plain"`
		NonceHex string `json:"nonce_hex"`
		Sealed   string `json:"sealed"`
	} `json:"sealed_names"`
}

func loadNamesVectors(t *testing.T) namesVectors {
	t.Helper()
	raw, err := os.ReadFile("../../mobile/testdata/names_v2_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v namesVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDeviceNameVectors(t *testing.T) {
	v := loadNamesVectors(t)
	k := mustHex(t, v.NamesKeyHex)
	for _, in := range append([]string{v.AccountNumber}, v.AccountNumberInputs...) {
		in := in
		if got := hex.EncodeToString(NumberWrapKey(&in)); got != v.NumberWrapKeyHex {
			t.Fatalf("NumberWrapKey(%q) = %s", in, got)
		}
	}
	wrapKey := mustHex(t, v.NumberWrapKeyHex)
	wrapped, err := WrapNameKey(wrapKey, k, mustHex(t, v.NameKey.NonceHex))
	if err != nil || wrapped != v.NameKey.Sealed {
		t.Fatalf("WrapNameKey = %q, %v", wrapped, err)
	}
	if got := UnwrapNameKey(wrapKey, v.NameKey.Sealed); hex.EncodeToString(got) != v.NamesKeyHex {
		t.Fatalf("UnwrapNameKey = %x", got)
	}
	for _, s := range v.SealedNames {
		sealed, err := SealName(k, v.DeviceID, s.Plain, mustHex(t, s.NonceHex))
		if err != nil || sealed != s.Sealed {
			t.Fatalf("SealName(%q) = %q, %v", s.Plain, sealed, err)
		}
		if name, ok := OpenName(k, v.DeviceID, s.Sealed); !ok || name != s.Plain {
			t.Fatalf("OpenName = %q, %v", name, ok)
		}
		// The name is bound to its device.
		if _, ok := OpenName(k, v.OtherDeviceID, s.Sealed); ok {
			t.Fatal("OpenName opened another device's name")
		}
	}
}

func TestOpenValueNodeBase64(t *testing.T) {
	v := loadNamesVectors(t)
	k := mustHex(t, v.NamesKeyHex)
	s := v.SealedNames[0]
	// Buffer.from(x, "base64") ignores a missing or extra "=".
	for _, stored := range []string{s.Sealed, s.Sealed + "=", s.Sealed + "=="} {
		if name, ok := OpenName(k, v.DeviceID, stored); !ok || name != s.Plain {
			t.Fatalf("OpenName(%q) = %q, %v", stored, name, ok)
		}
	}
	for _, stored := range []any{"zk2:", "zk1:" + s.Sealed[4:], 5, nil, clientkit.Undefined} {
		if _, ok := OpenName(k, v.DeviceID, stored); ok {
			t.Fatalf("OpenName(%v) opened", stored)
		}
	}
	if _, ok := OpenName(nil, v.DeviceID, s.Sealed); ok {
		t.Fatal("OpenName without a key opened")
	}
}

func TestSealValueErrors(t *testing.T) {
	if _, err := SealValue("x:", make([]byte, 16), []byte("a"), "aad", nil); err == nil || err.Error() != "Invalid key length" {
		t.Fatalf("short key: %v", err)
	}
}

func TestCheckDeviceName(t *testing.T) {
	cases := []struct {
		raw  any
		want string
		err  bool
	}{
		{"  Work Phone \n", "Work Phone", false},
		{"", "", true},
		{"a\x00b", "", true},
		{"a\xe2\x80\x8bb", "a\xe2\x80\x8bb", false}, // U+200B is not on the TS list
		{"a\xe2\x80\xaeb", "", true},                // U+202E is
		{42, "", true},
	}
	for _, c := range cases {
		got, err := CheckDeviceName(c.raw)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("CheckDeviceName(%q) = %q, %v", c.raw, got, err)
		}
	}
}

func row(props ...any) clientkit.JSObject {
	var obj clientkit.JSObject
	for i := 0; i < len(props); i += 2 {
		obj = append(obj, clientkit.JSProp{Key: props[i].(string), Value: props[i+1]})
	}
	return obj
}

func TestShownDevicesKeepsOrderAndFields(t *testing.T) {
	v := loadNamesVectors(t)
	list := row("nameKey", v.NameKey.Sealed, "devices", []any{
		row("status", "active", "id", v.DeviceID, "label", "L", "sealedName", v.SealedNames[0].Sealed, "friendlyName", "F", "extra", 1.0),
		row("id", "abcdefghijklmnop", "label", 0.0, "friendlyName", 7.0),
	})
	account := v.AccountNumber
	rows, err := ShownDevices(list, &account, nil)
	if err != nil {
		t.Fatal(err)
	}
	first := rows[0].(clientkit.JSObject)
	want := []string{"status", "id", "friendlyName", "extra"}
	if len(first) != len(want) {
		t.Fatalf("row = %v", first)
	}
	for i, key := range want {
		if first[i].Key != key {
			t.Fatalf("row keys = %v", first)
		}
	}
	if jsGet(first, "friendlyName") != v.SealedNames[0].Plain {
		t.Fatalf("friendlyName = %v", jsGet(first, "friendlyName"))
	}
	// label 0 is falsy, so a non-string friendlyName passes through.
	if got := jsGet(rows[1], "friendlyName"); got != 7.0 {
		t.Fatalf("second friendlyName = %v", got)
	}
	var typeErr *TypeError
	if _, err := SealRename(clientkit.Undefined, &account, "d", "n", nil); !errors.As(err, &typeErr) {
		t.Fatalf("SealRename(undefined) = %v", err)
	}
}

func TestRenameDeviceRetriesOnce(t *testing.T) {
	v := loadNamesVectors(t)
	account := v.AccountNumber
	var renames int
	call := func(_ context.Context, method, route string, body any) (any, error) {
		if method == "GET" {
			return row("nameKey", nil, "devices", []any{}), nil
		}
		renames++
		return nil, errors.New("409 NAME_KEY_EXISTS")
	}
	err := RenameDevice(context.Background(), call, &account, v.DeviceID, "Laptop", nil)
	if err == nil || renames != 2 {
		t.Fatalf("err = %v, renames = %d", err, renames)
	}
}
