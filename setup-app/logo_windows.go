//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"

	"github.com/tailscale/walk"
	"golang.org/x/image/draw"
)

// The Rapid logo in the banner, on white. build/logo.png is large enough
// for 200%; it is scaled to the exact size the layout gives it, so it stays
// sharp at every DPI.
//
//go:embed build/logo.png
var logoPNG []byte

var (
	logoSrc  image.Image
	logoBmps = map[[3]int]*walk.Bitmap{} // width, height, DPI
)

func logoBitmap(w, h, dpi int) *walk.Bitmap {
	key := [3]int{w, h, dpi}
	if b, ok := logoBmps[key]; ok {
		return b
	}
	if logoSrc == nil {
		img, err := png.Decode(bytes.NewReader(logoPNG))
		if err != nil {
			return nil
		}
		logoSrc = img
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	// Fit the logo, keeping its shape, against the right edge.
	sb := logoSrc.Bounds()
	lw, lh := w, sb.Dy()*w/sb.Dx()
	if lh > h {
		lw, lh = sb.Dx()*h/sb.Dy(), h
	}
	r := image.Rect(w-lw, (h-lh)/2, w, (h-lh)/2+lh)
	draw.CatmullRom.Scale(dst, r, logoSrc, sb, draw.Src, nil)
	b, err := walk.NewBitmapFromImageForDPI(dst, dpi)
	if err != nil {
		return nil
	}
	logoBmps[key] = b
	return b
}
