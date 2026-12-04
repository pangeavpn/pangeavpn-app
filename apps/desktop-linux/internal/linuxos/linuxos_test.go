package linuxos

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestAccelerators(t *testing.T) {
	for _, tc := range []struct {
		acc     string
		mods    uint
		key     string
		trigger string
	}{
		{"CommandOrControl+Alt+Shift+F12", ModControl | ModAlt | ModShift, "F12", "CTRL+ALT+SHIFT+F12"},
		{"Ctrl+Shift+X", ModControl | ModShift, "x", "CTRL+SHIFT+x"},
		{"Super+Space", ModSuper, "space", "LOGO+space"},
		{"Alt+num5", ModAlt, "KP_5", "ALT+KP_5"},
		{"Ctrl++", ModControl, "plus", "CTRL+plus"},
		{"Option+/", ModAlt, "slash", "ALT+slash"},
		{"Escape", 0, "Escape", "Escape"},
	} {
		a, err := ParseAccelerator(tc.acc)
		if err != nil {
			t.Errorf("%s: %v", tc.acc, err)
			continue
		}
		if a.Mods != tc.mods || a.Keysym != tc.key || a.PortalTrigger() != tc.trigger {
			t.Errorf("%s: got %+v %q", tc.acc, a, a.PortalTrigger())
		}
	}
	for _, bad := range []string{"", "Ctrl+", "Ctrl+Shift", "Hyper+X", "X+Ctrl", "Ctrl+F25"} {
		if _, err := ParseAccelerator(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	if id := ShortcutID("CommandOrControl+Alt+Shift+F12"); id != "pangeavpn-commandorcontrol-alt-shift-f12" {
		t.Errorf("id %q", id)
	}
}

func TestLocale(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"LANG": "en_US.UTF-8"}, "en-US"},
		{map[string]string{"LANG": "de_DE.UTF-8", "LC_MESSAGES": "fr_FR.UTF-8"}, "fr-FR"},
		{map[string]string{"LANG": "de_DE.UTF-8", "LC_ALL": "C"}, "en-US"},
		{map[string]string{"LANGUAGE": "fa:en", "LANG": "en_US.UTF-8"}, "fa"},
		{map[string]string{"LANG": "sr_RS@latin"}, "sr-RS"},
		{map[string]string{}, "en-US"},
	} {
		if got := Locale(env(tc.env)); got != tc.want {
			t.Errorf("%v: got %q want %q", tc.env, got, tc.want)
		}
	}
}

func TestOpenerRunsXdgOpen(t *testing.T) {
	var got []string
	o := Opener{Run: func(_ context.Context, name string, args ...string) error {
		got = append([]string{name}, args...)
		if args[0] == "nope://x" {
			return errors.New("exit status 4")
		}
		return nil
	}}
	if err := o.OpenExternal("https://pangeavpn.org/app"); err != nil || got[0] != "xdg-open" || got[1] != "https://pangeavpn.org/app" {
		t.Fatalf("%v %v", got, err)
	}
	if err := o.OpenExternal("nope://x"); err == nil {
		t.Fatal("failure lost")
	}
	if err := o.OpenExternal("no scheme"); err == nil {
		t.Fatal("invalid url accepted")
	}
	dir := t.TempDir()
	if msg := o.OpenPath(dir); msg != "" || got[1] != dir {
		t.Fatalf("openPath %q %v", msg, got)
	}
	if msg := o.OpenPath(filepath.Join(dir, "missing")); msg == "" {
		t.Fatal("missing path opened")
	}
}

func TestPixmapsAreARGBInNetworkOrder(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	img.Set(0, 0, color.NRGBA{A: 0})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pms, err := PixmapsFromPNG(buf.Bytes(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(pms) != 2 || pms[0].Width != 2 || pms[1].Width != 4 || len(pms[1].Data) != 64 {
		t.Fatalf("pixmaps %+v", pms)
	}
	if d := pms[1].Data; d[0] != 0 || d[4] != 255 || d[5] != 10 || d[6] != 20 || d[7] != 30 {
		t.Fatalf("argb %v", d[:8])
	}
	// The scaled pixel covering the transparent corner is 3/4 opaque, colour unchanged.
	if d := pms[0].Data; d[0] != 191 || d[1] != 10 {
		t.Fatalf("scaled %v", d[:4])
	}
}

func TestRealTrayIconsDecode(t *testing.T) {
	raw, err := os.ReadFile("../../../desktop/build/PangeaVPN_linux.png")
	if err != nil {
		t.Skip(err)
	}
	pms, err := PixmapsFromPNG(raw, 22, 32, 48)
	if err != nil || len(pms) != 4 {
		t.Fatalf("%d pixmaps, %v", len(pms), err)
	}
}

func TestIconSize(t *testing.T) {
	if IconSize("small") != 16 || IconSize("normal") != 32 || IconSize("large") != 48 || IconSize("") != 32 {
		t.Fatal("sizes")
	}
}

func TestDOMKey(t *testing.T) {
	for _, c := range []struct {
		name string
		r    rune
		want string
	}{{"Return", 13, "Enter"}, {"Escape", 27, "Escape"}, {"Up", 0, "ArrowUp"}, {"a", 97, "a"}, {"A", 65, "A"}, {"F12", 0, "F12"}, {"space", 32, " "}, {"ISO_Left_Tab", 0, "Tab"}, {"XF86AudioMute", 0, ""}} {
		if got := DOMKey(c.name, c.r); got != c.want {
			t.Errorf("DOMKey(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}
