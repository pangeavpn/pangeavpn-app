//go:build darwin || linux || windows

package wg

import "testing"

func TestHasPresharedKey(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   bool
	}{
		{
			name: "keyed peer",
			config: `[Interface]
PrivateKey = YWJj
Address = 10.7.0.2/32

[Peer]
PublicKey = eHl6
PresharedKey = cHNr
AllowedIPs = 0.0.0.0/0
`,
			want: true,
		},
		{
			name:   "case-insensitive key name",
			config: "[Interface]\nPrivateKey = a\n[Peer]\npresharedkey = b\n",
			want:   true,
		},
		{
			name:   "no peer at all",
			config: "[Interface]\nPrivateKey = a\n",
			want:   false,
		},
		{
			name:   "peer without a key",
			config: "[Interface]\nPrivateKey = a\n[Peer]\nPublicKey = b\n",
			want:   false,
		},
		{
			name:   "empty value counts as absent",
			config: "[Interface]\nPrivateKey = a\n[Peer]\nPresharedKey = \n",
			want:   false,
		},
		{
			name:   "one keyed peer among two is not enough",
			config: "[Interface]\nPrivateKey = a\n[Peer]\nPresharedKey = b\n[Peer]\nPublicKey = c\n",
			want:   false,
		},
		{
			name:   "unparseable config",
			config: "[Bogus]\nx = y\n",
			want:   false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasPresharedKey(tc.config); got != tc.want {
				t.Fatalf("HasPresharedKey = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestKeyReplaced(t *testing.T) {
	config := func(key, dns string) string {
		return "[Interface]\nPrivateKey = " + key + "\nDNS = " + dns + "\n[Peer]\nPublicKey = eHl6\n"
	}
	for name, c := range map[string]struct {
		before, after string
		want          bool
	}{
		"another key":           {config("YWJj", "10.8.0.1"), config("ZGVm", "10.8.0.1"), true},
		"only the rest changed": {config("YWJj", "10.8.0.1"), config("YWJj", "1.1.1.1"), false},
		"no key to compare":     {config("YWJj", "10.8.0.1"), "[Peer]\nPublicKey = eHl6\n", false},
	} {
		if got := KeyReplaced(c.before, c.after); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
