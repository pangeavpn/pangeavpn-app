package mapdraw

import (
	"encoding/binary"
	"math"
)

// BlurSigma is the Gaussian's standard deviation Chromium gives a CSS blur
// radius (Blink's BlurRadiusToStdDev, Skia's ConvertRadiusToSigma(r/2)).
func BlurSigma(radius float64) float64 {
	if radius <= 0 {
		return 0
	}
	return 0.288675*radius + 0.5
}

// DropShadow is filter: drop-shadow(0 0 <blur> c) for an image: src and
// dst are cairo ARGB32 pixels (premultiplied, native-endian words), w x h
// with the given stride. dst gets src's alpha blurred by a Gaussian of
// sigma, tinted c (c.A scales the alpha). src must have room round its
// content for the blur to fade out (three sigmas).
func DropShadow(dst, src []byte, w, h, stride int, sigma float64, c RGBA) {
	a := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a[y*w+x] = float64(binary.NativeEndian.Uint32(src[y*stride+4*x:]) >> 24)
		}
	}
	gaussian(a, w, h, sigma)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			al := a[y*w+x] / 255 * c.A
			if al < 0 {
				al = 0
			} else if al > 1 {
				al = 1
			}
			px := uint32(math.Round(al*255))<<24 |
				uint32(math.Round(c.R*al*255))<<16 |
				uint32(math.Round(c.G*al*255))<<8 |
				uint32(math.Round(c.B*al*255))
			binary.NativeEndian.PutUint32(dst[y*stride+4*x:], px)
		}
	}
}

// gaussian blurs a plane in place with three box blurs (the box widths
// that best match sigma), horizontally then vertically.
func gaussian(a []float64, w, h int, sigma float64) {
	if sigma <= 0 {
		return
	}
	tmp := make([]float64, len(a))
	for _, r := range boxRadii(sigma, 3) {
		boxH(a, tmp, w, h, r)
		boxV(tmp, a, w, h, r)
	}
}

// boxRadii are the radii of n box blurs approximating a Gaussian
// (W. Jarosz / I. Kuckir's widths).
func boxRadii(sigma float64, n int) []int {
	wIdeal := math.Sqrt(12*sigma*sigma/float64(n) + 1)
	wl := int(math.Floor(wIdeal))
	if wl%2 == 0 {
		wl--
	}
	wu := wl + 2
	mIdeal := (12*sigma*sigma - float64(n*wl*wl) - 4*float64(n*wl) - 3*float64(n)) / (-4*float64(wl) - 4)
	m := int(math.Round(mIdeal))
	out := make([]int, n)
	for i := range out {
		if i < m {
			out[i] = (wl - 1) / 2
		} else {
			out[i] = (wu - 1) / 2
		}
	}
	return out
}

// boxH is a horizontal box blur of radius r from src to dst; outside the
// plane is transparent.
func boxH(src, dst []float64, w, h, r int) {
	n := float64(2*r + 1)
	for y := 0; y < h; y++ {
		row := src[y*w : y*w+w]
		sum := 0.0
		for x := 0; x <= r && x < w; x++ {
			sum += row[x]
		}
		for x := 0; x < w; x++ {
			dst[y*w+x] = sum / n
			if i := x + r + 1; i < w {
				sum += row[i]
			}
			if i := x - r; i >= 0 {
				sum -= row[i]
			}
		}
	}
}

func boxV(src, dst []float64, w, h, r int) {
	n := float64(2*r + 1)
	for x := 0; x < w; x++ {
		sum := 0.0
		for y := 0; y <= r && y < h; y++ {
			sum += src[y*w+x]
		}
		for y := 0; y < h; y++ {
			dst[y*w+x] = sum / n
			if i := y + r + 1; i < h {
				sum += src[i*w+x]
			}
			if i := y - r; i >= 0 {
				sum -= src[i*w+x]
			}
		}
	}
}
