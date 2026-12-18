//go:build windows

package main

import (
	"unsafe"

	"github.com/tailscale/walk"
	"github.com/tailscale/win"
	"golang.org/x/sys/windows"
)

// The page's body is a plain box (kScroll) with the window's own vertical
// scroll bar. Setup's layout places every control; the box only clips them
// and moves them up by the scroll position, so walk's layout stays out of
// it. Windows shows the bar when the range is larger than the page and
// hides it otherwise.

type scrollBox struct {
	s         *surface
	hwnd      win.HWND
	old       uintptr // the window procedure walk gave it
	pos       int     // pixels scrolled
	extent    int     // the height of what it holds
	page      int     // the height shown
	line      int     // pixels per arrow click or wheel notch
	onChanged func()
}

var (
	scrollProc  uintptr
	scrollBoxes = map[win.HWND]*scrollBox{}
)

func newScrollBox(s *surface, parent walk.Container) (*walk.Composite, error) {
	c, err := walk.NewComposite(parent)
	if err != nil {
		return nil, err
	}
	c.SetBackground(brush(colorFace))
	h := c.Handle()
	win.SetWindowLong(h, win.GWL_STYLE, win.GetWindowLong(h, win.GWL_STYLE)|win.WS_VSCROLL)
	if scrollProc == 0 {
		scrollProc = windows.NewCallback(scrollWndProc)
	}
	b := &scrollBox{s: s, hwnd: h}
	b.old = win.SetWindowLongPtr(h, win.GWLP_WNDPROC, scrollProc)
	scrollBoxes[h] = b
	s.scroll = b
	return c, nil
}

// set records the sizes after a layout, keeps the position in range and
// updates the bar. It returns the position.
func (b *scrollBox) set(extent, page, line int) int {
	b.extent, b.page, b.line = extent, page, line
	b.pos = b.clamp(b.pos)
	var si win.SCROLLINFO
	si.CbSize = uint32(unsafe.Sizeof(si))
	si.FMask = win.SIF_PAGE | win.SIF_RANGE | win.SIF_POS
	si.NMax = int32(extent - 1)
	si.NPage = uint32(page)
	si.NPos = int32(b.pos)
	win.SetScrollInfo(b.hwnd, win.SB_VERT, &si, true)
	return b.pos
}

func (b *scrollBox) clamp(pos int) int {
	if max := b.extent - b.page; pos > max {
		pos = max
	}
	if pos < 0 {
		pos = 0
	}
	return pos
}

func (b *scrollBox) scrollTo(pos int) {
	if pos = b.clamp(pos); pos == b.pos {
		return
	}
	b.pos = pos
	if b.onChanged != nil {
		b.onChanged()
	}
}

func scrollWndProc(hwnd win.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	b := scrollBoxes[hwnd]
	if b == nil {
		return win.DefWindowProc(hwnd, msg, wParam, lParam)
	}
	switch msg {
	case win.WM_VSCROLL:
		switch win.LOWORD(uint32(wParam)) {
		case win.SB_LINEUP:
			b.scrollTo(b.pos - b.line)
		case win.SB_LINEDOWN:
			b.scrollTo(b.pos + b.line)
		case win.SB_PAGEUP:
			b.scrollTo(b.pos - b.page)
		case win.SB_PAGEDOWN:
			b.scrollTo(b.pos + b.page)
		case win.SB_TOP:
			b.scrollTo(0)
		case win.SB_BOTTOM:
			b.scrollTo(b.extent)
		case win.SB_THUMBTRACK, win.SB_THUMBPOSITION:
			var si win.SCROLLINFO
			si.CbSize = uint32(unsafe.Sizeof(si))
			si.FMask = win.SIF_TRACKPOS
			win.GetScrollInfo(hwnd, win.SB_VERT, &si)
			b.scrollTo(int(si.NTrackPos))
		}
		return 0
	case win.WM_MOUSEWHEEL:
		if b.extent > b.page {
			// Three lines a notch, as Windows does by default.
			notches := float64(int16(win.HIWORD(uint32(wParam)))) / 120
			b.scrollTo(b.pos - int(notches*float64(3*b.line)))
			return 0
		}
	case win.WM_NCDESTROY:
		delete(scrollBoxes, hwnd)
	}
	return win.CallWindowProc(b.old, hwnd, msg, wParam, lParam)
}
