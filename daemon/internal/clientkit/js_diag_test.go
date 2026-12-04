package clientkit

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Expected values below are what node (V8) gives for the same expression.

func TestJSRegExpReplace(t *testing.T) {
	cases := []struct {
		pattern, flags, input, repl, want string
	}{
		{`(?<![A-Za-z0-9])pgt1_[A-Za-z0-9_-]{43}(?![A-Za-z0-9_-])`, "g", "x pgt1_aB3-_xaB3-_xaB3-_xaB3-_xaB3-_xaB3-_xaB3-_xQ.", "[r]", "x [r]."},
		{`\bBearer\s+[A-Za-z0-9\-_.]+`, "gi", "Bearer abc123.def-GHI and bearer X", "Bearer [r]", "Bearer [r] and Bearer [r]"},
		{`(x-license-key["']?\s*[:=]\s*["']?)[^\s"',}]+`, "gi", `X-License-Key: ABCD-1234, x-license-key="zz"`, "$1[r]", `X-License-Key: [r], x-license-key="[r]"`},
		{`(?<![\d.])(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?![\d.])`, "g", "10.8.0.2/32 1.2.3.4.5 203.0.113.44", "<$4.$3.$2.$1>", "<2.0.8.10>/32 1.2.3.4.5 <44.113.0.203>"},
		{`(?<![\w.-])\/root(?=[/\s"':,;)\]}]|$)`, "gm", "/root/.x /rooted x/root\n/root", "/[u]", "/[u]/.x /rooted x/root\n/[u]"},
		{`x*`, "g", "axxb", "-", "-a--b-"},
		{`(?<=(\d)(\d))x`, "g", "12x 3x", "[$2$1]", "12[21] 3x"},
		{`(?:(a)|b)+`, "g", "ab ba", "[$1]", "[] [a]"},
		{`K`, "i", "k K K", "_", "k K _"},
		{`[a-z]+`, "gi", "Kſ Kx", "_", "Kſ _"},
		{`ß`, "i", "SS ẞ ß", "_", "SS ẞ _"},
		{`(a)\1`, "gi", "aA Aa ab", "_", "_ _ ab"},
		{`$`, "gm", "a\nb", "!", "a!\nb!"},
		{`.`, "gu", "\U0001F600x", "_", "__"},
		{`.`, "g", "x", "$$-$&-$'-$`-$9-$<n>", "$-x---$9-$<n>"},
		{`(?<n>x)`, "g", "x", "$<n>$<m>", "x"},
		{`[\d-z]`, "g", "-dz0", "_", "_d__"},
		{`\x41B\103`, "g", "ABC", "_", "_"},
		{`a{,3}`, "g", "a{,3}", "_", "_"},
	}
	for _, c := range cases {
		re, err := CompileJS(c.pattern, c.flags)
		if err != nil {
			t.Fatalf("/%s/%s: %v", c.pattern, c.flags, err)
		}
		if got := re.Replace(c.input, c.repl); got != c.want {
			t.Errorf("/%s/%s on %q: got %q, want %q", c.pattern, c.flags, c.input, got, c.want)
		}
	}
}

func TestJSRegExpExecSplitAndLastIndex(t *testing.T) {
	re := MustCompileJS(`(a|ab)(c|bcd)(d*)`, "")
	m := re.Exec("abcd")
	if m == nil || !reflect.DeepEqual(m.Groups, []string{"abcd", "a", "bcd", ""}) {
		t.Fatalf("exec: %+v", m)
	}
	if got := MustCompileJS(`[0-9A-Za-z]{4}`, "").Split("K7M2 - Q9X4", -1); !reflect.DeepEqual(got, []string{"", " - ", ""}) {
		t.Errorf("split: %q", got)
	}
	if got := MustCompileJS(`(-)`, "").Split("a-b", -1); !reflect.DeepEqual(got, []string{"a", "-", "b"}) {
		t.Errorf("split with capture: %q", got)
	}
	if got := MustCompileJS(`x*`, "").Split("", -1); len(got) != 0 {
		t.Errorf("split of empty: %q", got)
	}
	g := MustCompileJS(`a`, "g")
	if !g.Test("aa") || g.LastIndex != 1 || !g.Test("aa") || g.LastIndex != 2 || g.Test("aa") || g.LastIndex != 0 {
		t.Errorf("global test does not walk lastIndex like JavaScript")
	}
	if _, err := CompileJS(`(`, ""); err == nil {
		t.Error("an unterminated group compiled")
	}
	if _, err := CompileJS(`a`, "gg"); err == nil {
		t.Error("duplicate flags compiled")
	}
	unsafe := MustCompileJS(`[\p{Cc}؜‎‏‪-‮⁦-⁩]`, "u")
	for s, want := range map[string]bool{"a\u0085b": true, "Phone‮gpj": true, "ok": false, "\U0001F600": false} {
		if unsafe.Test(s) != want {
			t.Errorf("unsafe chars on %q: want %v", s, want)
		}
	}
}

func TestJSRegExpLongRunsAreLinear(t *testing.T) {
	re := MustCompileJS(`(?<![0-9A-Za-z])[0-9A-Za-z]{4}(?:[\t -]{0,3}[0-9A-Za-z]{4}){5,}(?![0-9A-Za-z])`, "g")
	input := strings.Repeat("wifi ", 40000) + "wifiX"
	n := 0
	re.ReplaceFunc(input, func(m *JSMatch) string { n++; return m.Groups[0] })
	if n != 1 {
		t.Fatalf("matched %d runs, want 1", n)
	}
	// The email rule rescans a run from every start; its cached run keeps a
	// 64 KiB run of word characters linear (V8 takes seconds here).
	email := MustCompileJS(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`, "g")
	started := time.Now()
	if got := email.Replace(strings.Repeat("x", 65536)+" a@b.co", "E"); got != strings.Repeat("x", 65536)+" E" {
		t.Fatalf("email rule on a long run: %q", got[len(got)-10:])
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("email rule on a long run took %v", took)
	}
}

func TestNodeUTF8DecodeISOAndJSON(t *testing.T) {
	// Buffer.from([0x61,0xe2,0x82,0x62,0xff,0xf0,0x9f,0x98]).toString() in node.
	if got := NodeUTF8Decode([]byte{0x61, 0xe2, 0x82, 0x62, 0xff, 0xf0, 0x9f, 0x98}); got != "a�b��" {
		t.Errorf("utf8 decode: %q", got)
	}
	for ms, want := range map[float64]string{0: "1970-01-01T00:00:00.000Z", 1.9: "1970-01-01T00:00:00.001Z", -62198755200000: "-000001-01-01T00:00:00.000Z", 8.64e15: "+275760-09-13T00:00:00.000Z"} {
		if got, err := JSDateISO(ms); err != nil || got != want {
			t.Errorf("JSDateISO(%v) = %q, %v; want %q", ms, got, err, want)
		}
	}
	if _, err := JSDateISO(math.NaN()); err != ErrInvalidTimeValue {
		t.Error("an invalid date formatted")
	}
	v, err := JSONParse([]byte(`{"b":1,"a":{"2":1,"1":2,"x":[1.0,"é\n\u0001",null,1e21]},"10":true,"b":2,"e":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	// JSON.stringify(JSON.parse(same), null, 2) in node.
	want := "{\n  \"10\": true,\n  \"b\": 2,\n  \"a\": {\n    \"1\": 2,\n    \"2\": 1,\n    \"x\": [\n      1,\n      \"é\\n\\u0001\",\n      null,\n      1e+21\n    ]\n  },\n  \"e\": {}\n}"
	if got, ok := JSONStringify(v, "  "); !ok || got != want {
		t.Errorf("stringify:\n%s\nwant\n%s", got, want)
	}
	if _, ok := JSONStringify(Undefined, "  "); ok {
		t.Error("undefined stringified")
	}
}

func TestJSNumberToStringFromDiag(t *testing.T) {
	for f, want := range map[float64]string{
		0: "0", math.Copysign(0, -1): "0", 42: "42", -1.5: "-1.5", 0.30000000000000004: "0.30000000000000004",
		1e21: "1e+21", 1e20: "100000000000000000000", 1e-7: "1e-7", 0.000001: "0.000001",
		123456789012345680000: "123456789012345680000", 1.5e-10: "1.5e-10", math.Inf(1): "Infinity",
		math.NaN(): "NaN", 5e-324: "5e-324", 1.7976931348623157e308: "1.7976931348623157e+308",
	} {
		if got := JSNumberToString(f); got != want {
			t.Errorf("JSNumberToString(%v) = %q, want %q", f, got, want)
		}
	}
}

func TestJSStringAndCase(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{{nil, "null"}, {Undefined, "undefined"}, {42.0, "42"}, {true, "true"}, {map[string]any{"a": 1.0}, "[object Object]"}, {[]any{1.0, nil, "x"}, "1,,x"}} {
		if got, _ := JSStringOrThrow(c.v); got != c.want {
			t.Errorf("JSStringOrThrow(%v) = %q, want %q", c.v, got, c.want)
		}
	}
	if got := JSToUpperCase("straße ﬁ ǰ"); got != "STRASSE FI J̌" {
		t.Errorf("toUpperCase: %q", got)
	}
	if got := JSToLowerCase("ΟΔΟΣ İ"); got != "οδος i̇" {
		t.Errorf("toLowerCase: %q", got)
	}
	if JSParseInt("fe80", 16) != 0xfe80 || JSParseInt("0x1fz", 16) != 31 || JSParseInt(" -12px", 10) != -12 || !math.IsNaN(JSParseInt("zz", 16)) {
		t.Error("parseInt")
	}
	if JSLength("a😀") != 3 || JSSlice("a😀b", 0, 3) != "a😀" {
		t.Error("UTF-16 length or slice")
	}
}
