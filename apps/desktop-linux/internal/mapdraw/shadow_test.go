package mapdraw

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestBlurSigmaIsBlinks(t *testing.T) {
	if got := BlurSigma(18); math.Abs(got-5.696) > 0.001 {
		t.Errorf("BlurSigma(18) = %v", got)
	}
	if BlurSigma(0) != 0 {
		t.Error("no blur has no sigma")
	}
}

// Three boxes keep the Gaussian's variance: sum of (w^2-1)/12.
func TestBoxRadiiMatchTheVariance(t *testing.T) {
	for _, sigma := range []float64{1.5, 5.7, 9, 14} {
		v := 0.0
		for _, r := range boxRadii(sigma, 3) {
			w := float64(2*r + 1)
			v += (w*w - 1) / 12
		}
		if math.Abs(math.Sqrt(v)-sigma) > 0.6 {
			t.Errorf("sigma %v: boxes give %v", sigma, math.Sqrt(v))
		}
	}
}

// One opaque pixel spreads into a tinted, premultiplied halo whose alpha
// sums to the source's (times the colour's alpha) and peaks at the centre.
func TestDropShadowSpreadsAndTints(t *testing.T) {
	const w, h = 41, 41
	stride := 4 * w
	src := make([]byte, stride*h)
	binary.NativeEndian.PutUint32(src[20*stride+4*20:], 0xff000000)
	dst := make([]byte, stride*h)
	DropShadow(dst, src, w, h, stride, 3, RGBA{1, 0.5, 0, 0.5})
	px := func(x, y int) uint32 { return binary.NativeEndian.Uint32(dst[y*stride+4*x:]) }
	sum := 0.0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := px(x, y)
			a, r, g, b := p>>24, p>>16&0xff, p>>8&0xff, p&0xff
			sum += float64(a)
			if r > a || g > a || b != 0 {
				t.Fatalf("(%d,%d) = %08x is not premultiplied orange", x, y, p)
			}
		}
	}
	// Rounding each of the ~1600 pixels loses a little.
	if math.Abs(sum-127.5) > 20 {
		t.Errorf("total alpha %v, want about 127.5", sum)
	}
	if px(20, 20)>>24 <= px(25, 20)>>24 || px(25, 20)>>24 < px(30, 20)>>24 {
		t.Errorf("not peaked at the centre: %08x %08x %08x", px(20, 20), px(25, 20), px(30, 20))
	}
	if px(20, 20) == 0 {
		t.Error("centre is empty")
	}
}
