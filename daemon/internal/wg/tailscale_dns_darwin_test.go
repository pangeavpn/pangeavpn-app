package wg

import "testing"

func TestScutilShowsResolver(t *testing.T) {
	const override = `<dictionary> {
  SearchDomains : <array> {
    0 : tail1.ts.net
  }
  SearchOrder : 100000
  ServerAddresses : <array> {
    0 : 100.100.100.100
  }
  SupplementalMatchDomains : <array> {
    0 : 
  }
}
`
	for name, c := range map[string]struct {
		out  string
		want bool
	}{
		"override":       {override, true},
		"MagicDNS alone": {"  No such key\n", false},
		"no resolver":    {"<dictionary> {\n  SearchOrder : 100000\n}\n", false},
		"no answer":      {"", false},
	} {
		if got := scutilShowsResolver(c.out); got != c.want {
			t.Errorf("%s: %t, want %t", name, got, c.want)
		}
	}
}

// The real tool, about a key nobody sets and about them all.
func TestDarwinScutil(t *testing.T) {
	out, err := darwinScutil("show State:/Network/Service/pangeavpn-test-absent/DNS")
	if err != nil || scutilShowsResolver(string(out)) {
		t.Errorf("absent key: %q, %v", out, err)
	}
	out, err = darwinScutil("list")
	if err != nil || len(out) == 0 {
		t.Errorf("list: %q, %v", out, err)
	}
}
