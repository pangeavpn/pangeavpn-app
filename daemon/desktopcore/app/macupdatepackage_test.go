package app

import (
	"strings"
	"testing"
)

func TestMacPackageAsset(t *testing.T) {
	a := MacPackageAssetFor(" v0.8.2-rc.1\n", "x64")
	if a == nil || a.URL != "https://github.com/pangeavpn/pangeavpn-app/releases/download/v0.8.2-rc.1/PangeaVPN-0.8.2-rc.1-x64.pkg" ||
		a.ChecksumsURL != "https://github.com/pangeavpn/pangeavpn-app/releases/download/v0.8.2-rc.1/SHA256SUMS.txt" {
		t.Fatalf("got %+v", a)
	}
	for _, v := range []string{"", "0.8", "0.8.2/../x", "0.8.2-rc..1", "0.8.2\n1.2.3", "vv0.8.2"} {
		if MacPackageAssetFor(v, "arm64") != nil {
			t.Errorf("%q should be refused", v)
		}
	}
	if MacPackageAssetFor("0.8.2", "ia32") != nil {
		t.Error("ia32 has no pkg")
	}
}

func TestExpectedDigest(t *testing.T) {
	arm, x64 := strings.Repeat("a", 64), strings.Repeat("B", 64)
	sums := "  " + arm + "  PangeaVPN-0.8.2-arm64.pkg  \r\n" + x64 + " *PangeaVPN-0.8.2-x64.pkg\n"
	if d, ok := ExpectedDigest(sums, "PangeaVPN-0.8.2-arm64.pkg"); !ok || d != arm {
		t.Errorf("arm: %q %v", d, ok)
	}
	if d, ok := ExpectedDigest(sums, "PangeaVPN-0.8.2-x64.pkg"); !ok || d != strings.ToLower(x64) {
		t.Errorf("x64: %q %v", d, ok)
	}
	if _, ok := ExpectedDigest(sums, "PangeaVPN-0.8.2-arm64.pkg.evil"); ok {
		t.Error("a longer name must not match")
	}
}
