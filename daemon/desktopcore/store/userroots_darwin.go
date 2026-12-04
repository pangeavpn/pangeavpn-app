//go:build darwin

package store

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const securityTool = "/usr/bin/security"

// readOSRoots: "bundled" is Apple's system roots; "system" adds every
// certificate the user's own trust settings mark as trusted (what Keychain
// Access does when a school's root is set to "Always Trust"). Certificates
// that merely sit in the login keychain are not roots and are left out.
func readOSRoots(store string) ([]string, error) {
	switch store {
	case "bundled":
		return keychainPEMs("/System/Library/Keychains/SystemRootCertificates.keychain")
	case "system":
		system, err := keychainPEMs("/System/Library/Keychains/SystemRootCertificates.keychain")
		if err != nil {
			return nil, err
		}
		user, err := userTrustedCertificates()
		if err != nil {
			return nil, err
		}
		return append(system, user...), nil
	}
	return nil, fmt.Errorf("unknown certificate store %q", store)
}

func runSecurity(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, securityTool, args...).Output()
}

func keychainPEMs(keychains ...string) ([]string, error) {
	out, err := runSecurity(append([]string{"find-certificate", "-a", "-p"}, keychains...)...)
	if err != nil {
		return nil, err
	}
	var pems []string
	for rest := out; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return pems, nil
		}
		if block.Type == "CERTIFICATE" {
			pems = append(pems, string(pem.EncodeToMemory(block)))
		}
	}
}

// userTrustedCertificates matches the user domain's trust settings (keyed
// by SHA-1) against the certificates in the user's keychains.
func userTrustedCertificates() ([]string, error) {
	dir, err := os.MkdirTemp("", "pangea-trust-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	plist := filepath.Join(dir, "trust.plist")
	if _, err := runSecurity("trust-settings-export", plist); err != nil {
		// No user trust settings at all is the common case, and an error here.
		return nil, nil
	}
	raw, err := os.ReadFile(plist)
	if err != nil {
		return nil, err
	}
	trusted := trustedSHA1s(raw)
	if len(trusted) == 0 {
		return nil, nil
	}
	pems, err := keychainPEMs()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range pems {
		block, _ := pem.Decode([]byte(p))
		if block == nil {
			continue
		}
		sum := sha1.Sum(block.Bytes)
		if trusted[strings.ToUpper(hex.EncodeToString(sum[:]))] {
			out = append(out, p)
		}
	}
	return out, nil
}

// trustedSHA1s reads the exported trust-settings plist: trustList maps each
// certificate's SHA-1 to its settings, and any setting whose result is Deny
// (3) or Unspecified (4) keeps that certificate out. An empty settings array
// means "always trust as a root".
func trustedSHA1s(plist []byte) map[string]bool {
	dec := xml.NewDecoder(bytes.NewReader(plist))
	trusted := map[string]bool{}
	depth, listDepth := 0, -1
	var lastKey, current string
	var pendingKey bool
	for {
		tok, err := dec.Token()
		if err != nil {
			return trusted
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "key" {
				pendingKey = true
			}
			if t.Name.Local == "dict" && lastKey == "trustList" && listDepth < 0 {
				listDepth = depth
			}
		case xml.EndElement:
			if t.Name.Local == "dict" && depth == listDepth {
				listDepth = -1
			}
			depth--
		case xml.CharData:
			text := strings.TrimSpace(string(t))
			if pendingKey {
				lastKey = text
				pendingKey = false
				if listDepth > 0 && depth == listDepth+1 && len(text) == 40 {
					current = strings.ToUpper(text)
					trusted[current] = true
				}
				continue
			}
			if lastKey == "kSecTrustSettingsResult" && current != "" && (text == "3" || text == "4") {
				trusted[current] = false
			}
		}
	}
}
