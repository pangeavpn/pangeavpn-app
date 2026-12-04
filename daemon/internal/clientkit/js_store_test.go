package clientkit

import (
	"math"
	"reflect"
	"testing"
)

func TestFormatJSNumber(t *testing.T) {
	cases := map[float64]string{
		0:                     "0",
		math.Copysign(0, -1):  "0",
		1:                     "1",
		-1.5:                  "-1.5",
		0.1:                   "0.1",
		1e21:                  "1e+21",
		1e20:                  "100000000000000000000",
		123456789012345680000: "123456789012345680000",
		1e-6:                  "0.000001",
		1e-7:                  "1e-7",
		1.5e-7:                "1.5e-7",
		2.5e300:               "2.5e+300",
		4242:                  "4242",
		math.NaN():            "NaN",
		math.Inf(1):           "Infinity",
		math.Inf(-1):          "-Infinity",
		0.30000000000000004:   "0.30000000000000004",
	}
	for in, want := range cases {
		if got := FormatJSNumber(in); got != want {
			t.Errorf("FormatJSNumber(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestOrderedJSONRoundTrip(t *testing.T) {
	v, err := DecodeOrderedJSON([]byte(`{"b":1,"a":[true,null,"x"],"2":"two","1":"one","b":3}`))
	if err != nil {
		t.Fatal(err)
	}
	obj := v.(*OrderedJSObject)
	if got, want := obj.Keys(), []string{"1", "2", "b", "a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	s, ok := StringifyJSON(obj)
	if !ok || s != `{"1":"one","2":"two","b":3,"a":[true,null,"x"]}` {
		t.Fatalf("stringify = %q", s)
	}
	obj.Delete("b")
	obj.Set("z", Undefined)
	if s, _ := StringifyJSON(obj); s != `{"1":"one","2":"two","a":[true,null,"x"]}` {
		t.Fatalf("after delete = %q", s)
	}
	if _, err := DecodeOrderedJSON([]byte(`{} x`)); err == nil {
		t.Fatal("trailing data accepted")
	}
	if _, ok := StringifyJSON(Undefined); ok {
		t.Fatal("undefined stringified")
	}
	if s, _ := StringifyJSON([]any{Undefined, math.NaN(), 1e21}); s != `[null,null,1e+21]` {
		t.Fatalf("array = %q", s)
	}
}

func TestQuoteJSONString(t *testing.T) {
	if got := QuoteJSONString("a\"\\\n\x01<>&\u2028é"); got != "\"a\\\"\\\\\\n\\u0001<>&\u2028é\"" {
		t.Fatalf("got %q", got)
	}
}

func TestDecodeUTF8Lossy(t *testing.T) {
	cases := []struct {
		in   []byte
		want string
	}{
		{[]byte("plain"), "plain"},
		{[]byte{0xff, 'a'}, "\ufffda"},
		{[]byte{0xe2, 0x82}, "\ufffd"},                   // truncated sequence: one replacement
		{[]byte{0xe2, 0x82, 'a'}, "\ufffda"},             // offending byte re-read
		{[]byte{0xed, 0xa0, 0x80}, "\ufffd\ufffd\ufffd"}, // surrogate: each byte
		{[]byte{0xf0, 0x9f, 0x98, 0x80}, "😀"},
	}
	for _, c := range cases {
		if got := DecodeUTF8Lossy(c.in); got != c.want {
			t.Errorf("DecodeUTF8Lossy(%x) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestEncodeUTF16LE(t *testing.T) {
	if got := EncodeUTF16LE("a😀"); !reflect.DeepEqual(got, []byte{'a', 0, 0x3d, 0xd8, 0x00, 0xde}) {
		t.Fatalf("got %x", got)
	}
}

func TestNodePathJoins(t *testing.T) {
	win := []struct {
		in   []string
		want string
	}{
		{[]string{`C:\Users\alice\AppData\Roaming`, "PangeaVPN"}, `C:\Users\alice\AppData\Roaming\PangeaVPN`},
		{[]string{`C:\a\`, `..\b`, "c"}, `C:\b\c`},
		{[]string{"//server", "share", "x"}, `\\server\share\x`},
		{[]string{`\`, `\server`}, `\server`},
		{[]string{"c:", "x"}, `c:\x`},
		{[]string{"", ""}, "."},
		{[]string{"a/", ""}, `a\`},
		{[]string{"..", "..", "x"}, `..\..\x`},
	}
	for _, c := range win {
		if got := NodePathWin32Join(c.in...); got != c.want {
			t.Errorf("win32.join(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	posix := []struct {
		in   []string
		want string
	}{
		{[]string{"/Users/alice", "Library", "Caches"}, "/Users/alice/Library/Caches"},
		{[]string{"/a/", ""}, "/a/"},
		{[]string{"", "Library"}, "Library"},
		{[]string{"/a", "../../b"}, "/b"},
		{[]string{"a", "../../b"}, "../b"},
		{[]string{"//a"}, "/a"},
		{nil, "."},
	}
	for _, c := range posix {
		if got := NodePathPosixJoin(c.in...); got != c.want {
			t.Errorf("posix.join(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
