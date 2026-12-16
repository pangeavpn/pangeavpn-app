package mock

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/netip"
	"strings"
)

// ?split=on|off previews a service that holds split tunnelling, switched on
// or off, with Discord already excluded. The catalog below is what the scan
// finds (a folder, an app that starts others, one that may not work and a
// script that cannot be excluded among them), some with icons, and "Find
// another app…" picks Retro. Writes change what the next read returns.
// Without ?split= the service has none (getSplitTunnel answers null), as in
// the JS mock.

type splitConfig struct {
	Enabled           bool     `json:"enabled"`
	Apps              []string `json:"apps"`
	Cidrs             []string `json:"cidrs"`
	AppsSupported     bool     `json:"appsSupported"`
	UnavailableReason string   `json:"unavailableReason"`
	Active            bool     `json:"active"`
	Pending           bool     `json:"pending"`
	CidrsDropped      bool     `json:"cidrsDropped"`
}

type splitEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Rule        string `json:"rule"`
	Exe         string `json:"exe"`
	Kind        string `json:"kind"`
	Warning     string `json:"warning,omitempty"`
	Unsupported string `json:"unsupported,omitempty"`
}

type splitInvalid struct {
	Field string `json:"field"`
	Index int    `json:"index"`
	Code  string `json:"code"`
	Value string `json:"value"`
}

var splitCatalog = []splitEntry{
	{ID: "lnk:discord", Name: "Discord", Rule: `C:\Users\Preview\AppData\Local\Discord\Update.exe`, Exe: `C:\Users\Preview\AppData\Local\Discord\Update.exe`, Kind: "file", Warning: "inherits"},
	{ID: "lnk:firefox", Name: "Firefox", Rule: `C:\Program Files\Mozilla Firefox\firefox.exe`, Exe: `C:\Program Files\Mozilla Firefox\firefox.exe`, Kind: "file"},
	{ID: "steam:730", Name: "Counter-Strike 2", Rule: `C:\Program Files (x86)\Steam\steamapps\common\Counter-Strike Global Offensive\`, Kind: "dir"},
	{ID: "lnk:code", Name: "Visual Studio Code", Rule: `C:\Users\Preview\AppData\Local\Programs\Microsoft VS Code\Code.exe`, Exe: `C:\Users\Preview\AppData\Local\Programs\Microsoft VS Code\Code.exe`, Kind: "file"},
	{ID: "lnk:spotify", Name: "Spotify", Rule: `C:\Users\Preview\AppData\Roaming\Spotify\Spotify.exe`, Exe: `C:\Users\Preview\AppData\Roaming\Spotify\Spotify.exe`, Kind: "file", Warning: "mayNotWork"},
	{ID: "lnk:backup", Name: "Nightly backup", Exe: `C:\Tools\backup.cmd`, Kind: "file", Unsupported: "script"},
	{ID: "lnk:telegram", Name: "Telegram", Rule: `C:\Users\Preview\AppData\Roaming\Telegram Desktop\Telegram.exe`, Exe: `C:\Users\Preview\AppData\Roaming\Telegram Desktop\Telegram.exe`, Kind: "file"},
}

var splitPicked = splitEntry{ID: "pick:retro", Name: "Retro", Rule: `C:\Games\Retro\retro.exe`, Exe: `C:\Games\Retro\retro.exe`, Kind: "file"}

// splitIconColors are the catalog ids with an icon, and its colour.
var splitIconColors = map[string]color.NRGBA{
	"lnk:discord":  {88, 101, 242, 255},
	"lnk:firefox":  {255, 113, 57, 255},
	"lnk:code":     {0, 122, 204, 255},
	"lnk:telegram": {38, 165, 228, 255},
	"pick:retro":   {214, 64, 96, 255},
}

// splitIcon is a 24px rounded tile in c, as a PNG data URL.
func splitIcon(c color.NRGBA) string {
	img := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	for y := range 24 {
		for x := range 24 {
			dx, dy := max(0, max(4-x, x-19)), max(0, max(4-y, y-19))
			if dx*dx+dy*dy <= 16 {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func (p *Preview) splitOn() bool { return p.Query.Get("split") != "" }

// splitState is the stored config, made on first use.
func (p *Preview) splitState() *splitConfig {
	if p.split == nil {
		p.split = &splitConfig{
			Enabled:       p.Query.Get("split") != "off",
			Apps:          []string{splitCatalog[0].Rule},
			Cidrs:         []string{},
			AppsSupported: true,
		}
	}
	return p.split
}

// splitCopy is the stored config as the service would send it.
func (p *Preview) splitCopy() splitConfig {
	c := *p.splitState()
	c.Apps = append([]string{}, c.Apps...)
	c.Cidrs = append([]string{}, c.Cidrs...)
	return c
}

func (p *Preview) splitResult() any {
	return map[string]any{"ok": true, "config": p.splitCopy()}
}

func splitArg[T any](args []json.RawMessage, i int) (T, bool) {
	var v T
	if i >= len(args) {
		return v, false
	}
	return v, json.Unmarshal(args[i], &v) == nil
}

// splitAnswer answers the split-tunnel methods under ?split=; ok is false
// for any other method, or without ?split=.
func (p *Preview) splitAnswer(method string, args []json.RawMessage) (any, bool) {
	if !p.splitOn() || !strings.Contains(strings.ToLower(method), "splittunnel") {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch method {
	case "getSplitTunnel":
		return p.splitCopy(), true
	case "setSplitTunnelEnabled":
		on, _ := splitArg[bool](args, 0)
		p.splitState().Enabled = on
		return p.splitResult(), true
	case "setSplitTunnelApp":
		rule, _ := splitArg[string](args, 0)
		excluded, _ := splitArg[bool](args, 1)
		c := p.splitState()
		kept := []string{}
		for _, r := range c.Apps {
			if !strings.EqualFold(r, rule) {
				kept = append(kept, r)
			}
		}
		if excluded {
			kept = append(kept, rule)
		}
		c.Apps = kept
		return p.splitResult(), true
	case "setSplitTunnelCidrs":
		text, _ := splitArg[string](args, 0)
		cidrs := []string{}
		invalid := []splitInvalid{}
		for _, token := range strings.Split(text, ",") {
			token = strings.TrimSpace(token)
			if token == "" {
				continue
			}
			prefix, err := netip.ParsePrefix(token)
			if err != nil {
				if addr, aerr := netip.ParseAddr(token); aerr == nil {
					prefix, err = addr.Prefix(addr.BitLen())
				}
			}
			if err != nil || !prefix.Addr().Is4() {
				invalid = append(invalid, splitInvalid{Field: "cidrs", Index: len(cidrs) + len(invalid), Code: "invalid", Value: token})
				continue
			}
			cidrs = append(cidrs, prefix.Masked().String())
		}
		if len(invalid) > 0 {
			return map[string]any{"ok": false, "invalid": invalid}, true
		}
		p.splitState().Cidrs = cidrs
		return p.splitResult(), true
	case "listSplitTunnelApps":
		return splitCatalog, true
	case "describeSplitTunnelApps":
		rules, _ := splitArg[[]string](args, 0)
		out := []splitEntry{}
		for _, rule := range rules {
			for _, e := range append(append([]splitEntry{}, splitCatalog...), splitPicked) {
				if e.Rule != "" && strings.EqualFold(e.Rule, rule) {
					out = append(out, e)
					break
				}
			}
		}
		return out, true
	case "getSplitTunnelIcons":
		keys, _ := splitArg[[]string](args, 0)
		out := []map[string]any{}
		for _, key := range keys {
			icon := any(nil)
			if c, ok := splitIconColors[key]; ok {
				icon = splitIcon(c)
			}
			out = append(out, map[string]any{"key": key, "icon": icon})
		}
		return out, true
	case "browseSplitTunnelApp":
		return map[string]any{"ok": true, "entry": splitPicked}, true
	}
	return nil, false
}
