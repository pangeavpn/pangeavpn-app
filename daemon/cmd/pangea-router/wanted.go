package main

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// wanted is what the user asked for last. It outlives restarts: the boot script reads it before
// there is a network.
type wanted struct {
	On     bool   `json:"on"`
	Server string `json:"server,omitempty"`
}

func wantedPath(dir string) string { return filepath.Join(dir, "router.json") }

// loadWanted: a file that is there but unreadable counts as on, so that damage never opens the LAN.
func loadWanted(dir string) wanted {
	raw, err := os.ReadFile(wantedPath(dir))
	if os.IsNotExist(err) {
		return wanted{}
	}
	var w wanted
	if err != nil || json.Unmarshal(raw, &w) != nil {
		return wanted{On: true}
	}
	return w
}

func saveWanted(dir string, w wanted) error {
	raw, err := json.Marshal(w)
	if err != nil {
		return err
	}
	tmp := wantedPath(dir) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, wantedPath(dir))
}

// resolversOf reads the resolvers of a profile out of the daemon's config.
func resolversOf(config []byte, profileID string) []string {
	var c struct {
		Profiles []struct {
			ID        string `json:"id"`
			WireGuard struct {
				ConfigText string   `json:"configText"`
				DNS        []string `json:"dns"`
			} `json:"wireguard"`
		} `json:"profiles"`
	}
	if json.Unmarshal(config, &c) != nil {
		return nil
	}
	var out []string
	add := func(s string) {
		if a, err := netip.ParseAddr(strings.TrimSpace(s)); err == nil && !slices.Contains(out, a.String()) {
			out = append(out, a.String())
		}
	}
	for _, p := range c.Profiles {
		if p.ID != profileID {
			continue
		}
		for _, line := range strings.Split(p.WireGuard.ConfigText, "\n") {
			key, value, ok := strings.Cut(line, "=")
			if ok && strings.EqualFold(strings.TrimSpace(key), "DNS") {
				for _, s := range strings.Split(value, ",") {
					add(s)
				}
			}
		}
		for _, s := range p.WireGuard.DNS {
			add(s)
		}
	}
	return out
}
