//go:build windows

package main

import (
	"syscall"
	"unsafe"

	"github.com/tailscale/win"
)

// gdiMeasurer measures text with the same fonts the window uses, at one DPI.
type gdiMeasurer struct {
	dpi   int
	dc    win.HDC
	fonts [fontCount]win.HFONT
	lh    [fontCount]int
}

func newGDIMeasurer(dpi int) *gdiMeasurer {
	m := &gdiMeasurer{dpi: dpi, dc: win.CreateCompatibleDC(0)}
	for f, spec := range fontSpecs {
		lf := win.LOGFONT{
			// As walk does for a font of this point size at this DPI.
			LfHeight:  -win.MulDiv(int32(spec.Points), int32(dpi), 72),
			LfWeight:  win.FW_NORMAL,
			LfCharSet: win.DEFAULT_CHARSET,
		}
		if spec.Bold {
			lf.LfWeight = win.FW_BOLD
		}
		name, _ := syscall.UTF16FromString(spec.Face)
		copy(lf.LfFaceName[:], name)
		m.fonts[f] = win.CreateFontIndirect(&lf)
		win.SelectObject(m.dc, win.HGDIOBJ(m.fonts[f]))
		var tm win.TEXTMETRIC
		win.GetTextMetrics(m.dc, &tm)
		m.lh[f] = int(tm.TmHeight)
	}
	return m
}

func (m *gdiMeasurer) TextWidth(f fontKind, s string) int {
	if s == "" {
		return 0
	}
	win.SelectObject(m.dc, win.HGDIOBJ(m.fonts[f]))
	u, _ := syscall.UTF16FromString(s)
	var sz win.SIZE
	win.GetTextExtentPoint32(m.dc, &u[0], int32(len(u)-1), &sz)
	return int(sz.CX)
}

func (m *gdiMeasurer) LineHeight(f fontKind) int { return m.lh[f] }

// WrapHeight asks Windows how high the text is when wrapped at width, as
// the text controls draw it.
func (m *gdiMeasurer) WrapHeight(f fontKind, s string, width int) int {
	if s == "" {
		return 0
	}
	win.SelectObject(m.dc, win.HGDIOBJ(m.fonts[f]))
	u, _ := syscall.UTF16FromString(s)
	r := win.RECT{Right: int32(width)}
	win.DrawTextEx(m.dc, &u[0], int32(len(u)-1), &r, win.DT_CALCRECT|win.DT_WORDBREAK|win.DT_EDITCONTROL|win.DT_NOPREFIX, nil)
	if int(r.Right) > width { // a word longer than the line
		return int(r.Bottom) + m.lh[f]
	}
	return int(r.Bottom)
}

// workArea is the part of the window's monitor not under the taskbar.
func workArea(hwnd win.HWND) rect {
	var mi win.MONITORINFO
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	win.GetMonitorInfo(win.MonitorFromWindow(hwnd, win.MONITOR_DEFAULTTONEAREST), &mi)
	r := mi.RcWork
	return rect{int(r.Left), int(r.Top), int(r.Right - r.Left), int(r.Bottom - r.Top)}
}
