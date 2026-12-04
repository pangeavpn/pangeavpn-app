package clientkit

import (
	"encoding/hex"
	"math"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestJSTruthy(t *testing.T) {
	for _, c := range []struct {
		v    any
		want bool
	}{
		{nil, false}, {Undefined, false}, {false, false}, {true, true},
		{0.0, false}, {math.Copysign(0, -1), false}, {math.NaN(), false}, {1.0, true}, {-1.0, true},
		{"", false}, {"0", true}, {" ", true}, {"false", true},
		{[]any{}, true}, {map[string]any{}, true}, {0, false}, {3, true},
	} {
		if got := JSTruthy(c.v); got != c.want {
			t.Errorf("JSTruthy(%#v) = %v, want %v", c.v, got, c.want)
		}
	}
}

func TestJSStringLength(t *testing.T) {
	for s, want := range map[string]int{"": 0, "abc": 3, "\u00e9": 1, "\u20ac": 1, "\U0001f600": 2, "a\U0001f600b": 4} {
		if got := JSStringLength(s); got != want {
			t.Errorf("JSStringLength(%q) = %d, want %d", s, got, want)
		}
	}
}

// Expected values are what node's "".toLowerCase() returns.
func TestJSToLowerCase(t *testing.T) {
	for in, want := range map[string]string{
		"Relay-A.Example.COM":                   "relay-a.example.com",
		"\u0130stanbul":                         "i\u0307stanbul",
		"\u212a":                                "k", // Kelvin sign lowercases to ASCII k
		"\u039f\u0394\u039f\u03a3":              "\u03bf\u03b4\u03bf\u03c2",
		"\u039f\u0394\u039f\u03a3.":             "\u03bf\u03b4\u03bf\u03c2.",
		"\u039f\u0394\u039f\u03a3 \u03a3\u0391": "\u03bf\u03b4\u03bf\u03c2 \u03c3\u03b1",
		"\u03a3":                                "\u03c3",
		"A\u03a3'B":                             "a\u03c3'b",
		"\u00c0\u00c9\u00ce":                    "\u00e0\u00e9\u00ee",
	} {
		if got := JSToLowerCase(in); got != want {
			t.Errorf("JSToLowerCase(%q) = %q, want %q", in, got, want)
		}
	}
}

type dateVector struct {
	in   string
	want float64
}

// Expected values are node's Date.parse with TZ=UTC.
var dateVectorsUTC = []dateVector{
	{"", math.NaN()},
	{"not a date", math.NaN()},
	{"2026-08-21", 1787270400000},
	{"2026-08-21T00:00:00Z", 1787270400000},
	{"2026-08-21T00:00:00", 1787270400000},
	{"2026-08-21T24:00:00Z", 1787356800000},
	{"2026-08-21T24:00:01Z", math.NaN()},
	{"2026-08-21T00:00:00.0001234567891Z", 1787270400123},
	{"2026-08-21T00:00:00+0530", 1787250600000},
	{"2026-08-21T00:00:00.5Z trailing", math.NaN()},
	{"+275760-09-13T00:00:00Z", 8640000000000000},
	{"+275760-09-13T00:00:00.001Z", math.NaN()},
	{"-000000-01-01", 978307200000},
	{"Aug 21", 998352000000},
	{"1", 978307200000},
	{"x 1", 978307200000},
	{"x1", math.NaN()},
	{"21 Aug 2026", 1787270400000},
	{"Thu, 01 Jan 1970 00:00:00 GMT", 0},
	{"12:00 pm 1/2/2026", 1767355200000},
	{"1/2/2026 13:00 pm", math.NaN()},
	{"2026-08-21 00:00:00", 1787270400000},
	{"2026-08-21\u00002", 1787270400000},
	{"Thu, 01 Jan 1970 00:00:00 GMT+1193047:", -1904000},
	{"Jan 1 2000 10:00:00 (comment) EST", 946738800000},
	{"1/1/1000001", math.NaN()},
	{"2026-11-01T01:30:00", 1793496600000},
	{"2026-03-08T02:30:00", 1772937000000},
}

// Expected values are node's Date.parse with TZ=America/New_York: local
// forms move by the zone's offset, and the DST gap and overlap resolve as V8
// resolves them (the earlier instant, the pre-change offset).
var dateVectorsNewYork = []dateVector{
	{"", math.NaN()},
	{"not a date", math.NaN()},
	{"2026-08-21", 1787270400000},
	{"2026-08-21T00:00:00Z", 1787270400000},
	{"2026-08-21T00:00:00", 1787284800000},
	{"2026-08-21T24:00:00Z", 1787356800000},
	{"2026-08-21T24:00:01Z", math.NaN()},
	{"2026-08-21T00:00:00.0001234567891Z", 1787270400123},
	{"2026-08-21T00:00:00+0530", 1787250600000},
	{"2026-08-21T00:00:00.5Z trailing", math.NaN()},
	{"+275760-09-13T00:00:00Z", 8640000000000000},
	{"+275760-09-13T00:00:00.001Z", math.NaN()},
	{"-000000-01-01", 978325200000},
	{"Aug 21", 998366400000},
	{"1", 978325200000},
	{"x 1", 978325200000},
	{"x1", math.NaN()},
	{"21 Aug 2026", 1787284800000},
	{"Thu, 01 Jan 1970 00:00:00 GMT", 0},
	{"12:00 pm 1/2/2026", 1767373200000},
	{"1/2/2026 13:00 pm", math.NaN()},
	{"2026-08-21 00:00:00", 1787284800000},
	{"2026-08-21\u00002", 1787270400000},
	{"Thu, 01 Jan 1970 00:00:00 GMT+1193047:", -1904000},
	{"Jan 1 2000 10:00:00 (comment) EST", 946738800000},
	{"1/1/1000001", math.NaN()},
	{"2026-11-01T01:30:00", 1793511000000},
	{"2026-03-08T02:30:00", 1772955000000},
}

func TestJSDateParse(t *testing.T) {
	saved := time.Local
	defer func() { time.Local = saved }()
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, zone := range []struct {
		loc     *time.Location
		vectors []dateVector
	}{{time.UTC, dateVectorsUTC}, {newYork, dateVectorsNewYork}} {
		time.Local = zone.loc
		for _, v := range zone.vectors {
			got := JSDateParse(v.in)
			if !(got == v.want || (math.IsNaN(got) && math.IsNaN(v.want))) {
				t.Errorf("%s: JSDateParse(%q) = %v, want %v", zone.loc, v.in, got, v.want)
			}
		}
	}
}

// Expected values are node's Buffer.from(s, "base64").
func TestJSBufferFromBase64(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"Q", ""},
		{"QQ", "41"},
		{"QQ==QUJD", "41"},
		{"Q Q", "41"},
		{"QUJD\nRA", "41424344"},
		{"-_-_", "fbffbf"},
		{"\u0141\u0141\u0141\u0141", "000000"},
		{"QUJD=QUJD", "414243"},
		{"QR==", "41"},
		{"*Q*U*J*D*", "414243"},
	} {
		if got := hex.EncodeToString(JSBufferFromBase64(c.in)); got != c.want {
			t.Errorf("JSBufferFromBase64(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

// Expected values are node's Buffer#toString("utf8").
func TestJSDecodeUTF8FromHub(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"e28241", "\ufffdA"},
		{"f09f98eda080", "\ufffd\ufffd\ufffd\ufffd"},
		{"eda080", "\ufffd\ufffd\ufffd"},
		{"c0af", "\ufffd\ufffd"},
		{"efbbbf42", "\ufeffB"},
		{"f4908080", "\ufffd\ufffd\ufffd\ufffd"},
		{"e0a080", "\u0800"},
		{"e09f80", "\ufffd\ufffd\ufffd"},
		{"f0908080", "\U00010000"},
		{"41ff42", "A\ufffdB"},
		{"c2", "\ufffd"},
	} {
		b, _ := hex.DecodeString(c.in)
		if got := JSDecodeUTF8(b); got != c.want {
			t.Errorf("JSDecodeUTF8(%s) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestJSParseJSON(t *testing.T) {
	v, err := JSParseJSON(` {"a":1,"a":[1e400,-0,"\uD83D\uDE00\uD800"],"__proto__":null} `)
	if err != nil {
		t.Fatal(err)
	}
	obj := v.(map[string]any)
	arr := obj["a"].([]any)
	if !math.IsInf(arr[0].(float64), 1) || !math.Signbit(arr[1].(float64)) || arr[2] != "\U0001F600\ufffd" {
		t.Fatalf("parsed %#v", v)
	}
	if _, ok := obj["__proto__"]; !ok {
		t.Fatal("__proto__ is an ordinary key")
	}
	for _, bad := range []string{"", "{}x", "[1,]", "{,}", "01", "1.", ".5", "+1", "NaN", "\ufeff{}", "\u00a0{}", `"\x41"`, "\"a\tb\"", `{"a" 1}`} {
		if _, err := JSParseJSON(bad); err == nil {
			t.Errorf("JSParseJSON(%q) must fail", bad)
		}
	}
	// node parses a million levels of nesting; so must this, without recursion.
	deep := strings.Repeat("[", 1_000_000) + strings.Repeat("]", 1_000_000)
	if _, err := JSParseJSON(deep); err != nil {
		t.Fatal(err)
	}
}
