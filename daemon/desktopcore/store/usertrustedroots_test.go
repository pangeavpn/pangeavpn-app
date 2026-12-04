package store

import (
	"errors"
	"strings"
	"testing"
)

func pemOf(body string) string {
	return "-----BEGIN CERTIFICATE-----\n" + body + "\n-----END CERTIFICATE-----\n"
}

func TestUserTrustedRootsKeepsOnlyUnbundled(t *testing.T) {
	school := pemOf("U0NIT09M")
	read := func(store string) ([]string, error) {
		if store == "bundled" {
			return []string{pemOf("UFVCTElD")}, nil
		}
		return []string{pemOf("UFVC\r\nTElD"), school, pemOf("U0 NIT09M")}, nil
	}
	// A no-break space is JS whitespace, so the third copy equals the second's body.
	if got := UserTrustedRootsPEM(read); got != school+"\n"+pemOf("U0 NIT09M") {
		t.Fatalf("got %q", got)
	}
}

func TestUserTrustedRootsFailsClosedToEmpty(t *testing.T) {
	fail := func(string) ([]string, error) { return nil, errors.New("no store") }
	if got := UserTrustedRootsPEM(fail); got != "" {
		t.Fatalf("got %q", got)
	}
	systemOnly := func(s string) ([]string, error) {
		if s == "system" {
			return nil, errors.New("no system store")
		}
		return nil, nil
	}
	if got := UserTrustedRootsPEM(systemOnly); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestUserTrustedRootsReadsThisMachine(t *testing.T) {
	bundle := UserTrustedRootsPEM(nil)
	bundled, err := readOSRoots("bundled")
	if err != nil {
		t.Skipf("no OS store here: %v", err)
	}
	set := map[string]bool{}
	for _, p := range bundled {
		set[pemBody(p)] = true
	}
	for _, p := range strings.SplitAfter(bundle, "-----END CERTIFICATE-----\n") {
		if strings.TrimSpace(p) != "" && set[pemBody(p)] {
			t.Fatalf("a bundled root was handed over: %q", p)
		}
	}
}
