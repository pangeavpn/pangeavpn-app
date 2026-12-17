//go:build linux

package gtkui

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"net/url"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// picture is an <img>: its data: URL source drawn contained in the box
// (object-fit: contain). The only one the page makes is an excluded app's
// icon (split.go's showSplitIcon), whose error handler puts the app glyph
// back; the shell has no error event to send, so a picture that does not
// decode draws that glyph itself, as the Windows shell's row does.
type picture struct {
	*gtk.Box
	pic   *gtk.Picture
	glyph *icon
	src   string
}

// imgFallbackGlyph is split.go's splitAppGlyph.
const imgFallbackGlyph = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="4.5" width="17" height="15" rx="3"/><path d="M3.5 9h17"/><path d="M7 6.8h.01M9.5 6.8h.01"/></svg>`

func newPicture(w, h int) *picture {
	p := &picture{Box: gtk.NewBox(gtk.OrientationVertical, 0), pic: gtk.NewPicture()}
	p.SetSizeRequest(w, h)
	p.SetHAlign(gtk.AlignCenter)
	p.SetVAlign(gtk.AlignCenter)
	p.SetCanTarget(false)
	p.pic.SetContentFit(gtk.ContentFitContain)
	p.pic.SetCanShrink(true)
	p.pic.SetHExpand(true)
	p.pic.SetVExpand(true)
	p.Append(p.pic)
	return p
}

// set takes a new source; an unchanged one is not decoded again.
func (p *picture) set(src string) {
	if src == p.src {
		return
	}
	p.src = src
	tex, err := textureOf(src)
	if p.glyph != nil {
		p.Remove(p.glyph)
		p.glyph = nil
	}
	if err != nil {
		log.Printf("ui: img: %v", err)
		p.pic.SetPaintable(nil)
		p.pic.SetVisible(false)
		// .split-app-icon svg: 20px, centred, in the cell's colour.
		p.glyph = newIcon(20, 20)
		p.glyph.SetVExpand(true)
		p.glyph.set(imgFallbackGlyph)
		p.Append(p.glyph)
		return
	}
	p.pic.SetPaintable(tex)
	p.pic.SetVisible(true)
}

// decodedTextures holds textures by data URL: each visit to the picker
// makes its rows anew, and the same few dozen icons come back every time.
var decodedTextures = map[string]*gdk.MemoryTexture{}

// maxImageSide bounds what a data URL may ask the shell to allocate.
const maxImageSide = 1024

// textureOf decodes a data: URL with Go's image decoders (PNG, JPEG, GIF),
// not GdkPixbuf's loaders, into a texture.
func textureOf(src string) (*gdk.MemoryTexture, error) {
	if t, ok := decodedTextures[src]; ok {
		return t, nil
	}
	meta, data, ok := strings.Cut(src, ",")
	if !ok || !strings.HasPrefix(meta, "data:image/") {
		return nil, errors.New("not an image data: URL")
	}
	var raw []byte
	if strings.HasSuffix(meta, ";base64") {
		b, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return nil, fmt.Errorf("base64: %w", err)
		}
		raw = b
	} else {
		s, err := url.PathUnescape(data)
		if err != nil {
			return nil, err
		}
		raw = []byte(s)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageSide || cfg.Height > maxImageSide {
		return nil, fmt.Errorf("%dx%d image", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	rgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	tex := gdk.NewMemoryTexture(b.Dx(), b.Dy(), gdk.MemoryR8G8B8A8, glib.NewBytes(rgba.Pix), uint(rgba.Stride))
	if len(decodedTextures) >= 512 {
		clear(decodedTextures)
	}
	decodedTextures[src] = tex
	return tex, nil
}
