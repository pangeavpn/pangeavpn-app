package linuxos

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/png" // tray icons are PNG files
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Locale is app.getLocale() on Linux: Chromium took the first of glib's
// language names (LANGUAGE, LC_ALL, LC_MESSAGES, LANG) and spelled it as a
// BCP 47 tag; C and POSIX are en-US.
func Locale(getenv func(string) string) string {
	for _, name := range []string{"LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		v := getenv(name)
		if name == "LANGUAGE" {
			v, _, _ = strings.Cut(v, ":")
		}
		if v = strings.TrimSpace(v); v != "" {
			return bcp47(v)
		}
	}
	return "en-US"
}

func bcp47(posix string) string {
	// language[_territory][.codeset][@modifier]
	tag, _, _ := strings.Cut(posix, ".")
	tag, _, _ = strings.Cut(tag, "@")
	if tag == "C" || tag == "POSIX" || tag == "" {
		return "en-US"
	}
	lang, region, ok := strings.Cut(tag, "_")
	if !ok {
		return strings.ToLower(lang)
	}
	return strings.ToLower(lang) + "-" + strings.ToUpper(region)
}

// Runner runs a command and waits for it. Tests replace it.
type Runner func(ctx context.Context, name string, args ...string) error

// ExecRunner runs a real process.
func ExecRunner(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = ChildEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// Opener is shell.openExternal and shell.openPath as Electron did them on
// Linux: both hand the target to xdg-open and wait for its exit status.
type Opener struct {
	Run     Runner
	Timeout time.Duration
}

// OpenExternal opens a URL in the user's default handler.
func (o Opener) OpenExternal(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return fmt.Errorf("invalid url: %q", raw)
	}
	return o.xdgOpen(raw)
}

// OpenPath opens a file or folder; "" on success, else the error text.
func (o Opener) OpenPath(path string) string {
	if _, err := os.Stat(path); err != nil {
		return "Failed to open path"
	}
	if err := o.xdgOpen(path); err != nil {
		return "Failed to open path"
	}
	return ""
}

func (o Opener) xdgOpen(target string) error {
	run := o.Run
	if run == nil {
		run = ExecRunner
	}
	timeout := o.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return run(ctx, "xdg-open", target)
}

// ErrNotWindows is readShortcutLink anywhere but Windows, as Electron threw.
var ErrNotWindows = errors.New("readShortcutLink is only available on Windows")

// Pixmap is one StatusNotifierItem IconPixmap entry: ARGB32 in network
// byte order.
type Pixmap struct {
	Width, Height int32
	Data          []byte
}

// PixmapsFromPNG decodes a PNG and returns it at each requested size (and
// its own size), as SNI hosts pick the best fit.
func PixmapsFromPNG(raw []byte, sizes ...int) ([]Pixmap, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	var out []Pixmap
	seen := map[int]bool{}
	for _, s := range append(sizes, b.Dx()) {
		if s <= 0 || seen[s] {
			continue
		}
		seen[s] = true
		var src image.Image = img
		w, h := b.Dx(), b.Dy()
		if s != b.Dx() {
			h = (b.Dy()*s + b.Dx()/2) / b.Dx()
			w = s
			src = downscale(img, w, h)
		}
		out = append(out, toARGB(src, w, h))
	}
	return out, nil
}

// downscale averages the source pixels each target pixel covers (in
// premultiplied alpha, so transparent edges do not darken).
func downscale(img image.Image, w, h int) image.Image {
	b := img.Bounds()
	src := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := y*b.Dy()/h, max((y+1)*b.Dy()/h, y*b.Dy()/h+1)
		for x := 0; x < w; x++ {
			x0, x1 := x*b.Dx()/w, max((x+1)*b.Dx()/w, x*b.Dx()/w+1)
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					i := sy*src.Stride + sx*4
					pa := uint64(src.Pix[i+3])
					r += uint64(src.Pix[i]) * pa
					g += uint64(src.Pix[i+1]) * pa
					bl += uint64(src.Pix[i+2]) * pa
					a += pa
					n++
				}
			}
			o := y*dst.Stride + x*4
			if a > 0 {
				dst.Pix[o] = uint8(r / a)
				dst.Pix[o+1] = uint8(g / a)
				dst.Pix[o+2] = uint8(bl / a)
			}
			dst.Pix[o+3] = uint8(a / n)
		}
	}
	return dst
}

func toARGB(img image.Image, w, h int) Pixmap {
	nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(nrgba, nrgba.Bounds(), img, img.Bounds().Min, draw.Src)
	data := make([]byte, 0, w*h*4)
	for i := 0; i < len(nrgba.Pix); i += 4 {
		r, g, b, a := nrgba.Pix[i], nrgba.Pix[i+1], nrgba.Pix[i+2], nrgba.Pix[i+3]
		data = append(data, a, r, g, b)
	}
	return Pixmap{Width: int32(w), Height: int32(h), Data: data}
}

// IconSize is app.getFileIcon's size on Linux: small 16, normal 32, large 48.
func IconSize(size string) int {
	switch size {
	case "small":
		return 16
	case "large":
		return 48
	}
	return 32
}
