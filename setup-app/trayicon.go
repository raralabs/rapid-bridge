package main

import (
	"image"
	"image/color"
	"math"
)

// The icon near the clock is drawn here, for the exact size Windows wants
// and the taskbar's colour. The shapes are on a 16 by 16 grid.

// What the icon shows.
const (
	iconRunning = "running" // solid
	iconStopped = "stopped" // outline
	iconBusy    = "busy"    // half filled: starting or stopping
	iconWarn    = "warn"    // solid with a triangle: running, and something to do
	iconWarnOff = "warnoff" // outline with a triangle
)

type point struct{ x, y float64 }

type shape []point

func (s shape) line(x, y float64) shape { return append(s, point{x, y}) }

// arc goes clockwise round a circle of radius r to x, y, the short way.
func (s shape) arc(r, x, y float64) shape {
	from := s[len(s)-1]
	dx, dy := x-from.x, y-from.y
	d := math.Hypot(dx, dy)
	h := math.Sqrt(math.Max(0, r*r-d*d/4))
	cx, cy := (from.x+x)/2-dy/d*h, (from.y+y)/2+dx/d*h
	a, b := math.Atan2(from.y-cy, from.x-cx), math.Atan2(y-cy, x-cx)
	if b < a {
		b += 2 * math.Pi
	}
	const steps = 16
	for i := 1; i <= steps; i++ {
		t := a + (b-a)*float64(i)/steps
		s = append(s, point{cx + r*math.Cos(t), cy + r*math.Sin(t)})
	}
	return s
}

func (s shape) has(p point) bool {
	in := false
	for i, j := 0, len(s)-1; i < len(s); j, i = i, i+1 {
		a, b := s[i], s[j]
		if (a.y > p.y) != (b.y > p.y) && p.x < (b.x-a.x)*(p.y-a.y)/(b.y-a.y)+a.x {
			in = !in
		}
	}
	return in
}

// near is whether p is within r of the shape's edge.
func (s shape) near(p point, r float64) bool {
	for i, j := 0, len(s)-1; i < len(s); j, i = i, i+1 {
		a, b := s[j], s[i]
		dx, dy := b.x-a.x, b.y-a.y
		t := 0.0
		if l := dx*dx + dy*dy; l > 0 {
			t = math.Max(0, math.Min(1, ((p.x-a.x)*dx+(p.y-a.y)*dy)/l))
		}
		if math.Hypot(p.x-a.x-t*dx, p.y-a.y-t*dy) <= r {
			return true
		}
	}
	return false
}

var (
	markShape = shape{{1, 2.2}}.arc(1.2, 2.2, 1).line(9.6, 1).arc(4.7, 12.9, 9.1).arc(7.4, 15, 13.8).arc(1.2, 13.8, 15).line(2.2, 15).arc(1.2, 1, 13.8)
	markHole  = shape{{4.6, 5.2}, {6.4, 5.2}}.arc(6.6, 11.4, 8.5).line(4.6, 12.6)
	markLine  = shape{{1.75, 2.4}}.arc(.65, 2.4, 1.75).line(9.6, 1.75).arc(3.95, 12.1, 8.85).arc(6.8, 14.25, 13.6).arc(.65, 13.6, 14.25).line(2.4, 14.25).arc(.65, 1.75, 13.6)
	triangle  = shape{{10.9, 6.2}, {16, 16}, {5.8, 16}}
	around    = shape{{10.7, 4.4}, {17.4, 17}, {4.2, 17}} // the gap between the triangle and the rest

	colMark  = color.NRGBA{0x2f, 0x6b, 0xea, 0xff}
	colWarn  = color.NRGBA{0xf5, 0xb4, 0x00, 0xff}
	colSign  = color.NRGBA{0x1c, 0x16, 0x00, 0xff}
	colLight = color.NRGBA{0xff, 0xff, 0xff, 0xff} // lines on a dark taskbar
	colDark  = color.NRGBA{0x1b, 0x1b, 0x1b, 0xff} // and on a light one
)

// drawIcon draws the icon px pixels wide. light is a light taskbar.
func drawIcon(kind string, light bool, px int) *image.NRGBA {
	lines := colLight
	if light {
		lines = colDark
	}
	at := func(p point) color.NRGBA {
		if kind == iconWarn || kind == iconWarnOff {
			switch {
			case triangle.has(p):
				if p.x >= 10.1 && p.x < 11.7 && (p.y >= 9.2 && p.y < 12.6 || p.y >= 13.5 && p.y < 15) {
					return colSign
				}
				return colWarn
			case around.has(p):
				return color.NRGBA{}
			}
		}
		switch kind {
		case iconRunning, iconWarn:
			if markShape.has(p) && !markHole.has(p) {
				return colMark
			}
		default:
			if markLine.near(p, .75) || kind == iconBusy && p.y >= 8 && markShape.has(p) {
				return lines
			}
		}
		return color.NRGBA{}
	}
	const n = 6 // samples across a pixel
	m := image.NewNRGBA(image.Rect(0, 0, px, px))
	for y := 0; y < px; y++ {
		for x := 0; x < px; x++ {
			var r, g, b, a int
			for i := 0; i < n*n; i++ {
				c := at(point{(float64(x) + (float64(i%n)+.5)/n) * 16 / float64(px), (float64(y) + (float64(i/n)+.5)/n) * 16 / float64(px)})
				if c.A > 0 {
					r, g, b, a = r+int(c.R), g+int(c.G), b+int(c.B), a+1
				}
			}
			if a > 0 {
				m.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a * 255 / (n * n))})
			}
		}
	}
	return m
}
