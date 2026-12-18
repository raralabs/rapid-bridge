package main

// The window and its dialogs are laid out here, in pixels, from the
// monitor's DPI and the font metrics, instead of by walk's layout. That
// keeps the geometry the same at every scale.
//
// A page is a list of blocks stacked from the top. A block is a row of
// controls (some on the left, some on the right), a panel holding more
// blocks, or the row with the list, which takes the height left over.

type fontKind int

const (
	fontNormal fontKind = iota
	fontBold
	fontMono
	fontLogo
	fontCount
)

type fontSpec struct {
	Face   string
	Points int
	Bold   bool
}

var fontSpecs = [fontCount]fontSpec{
	fontNormal: {"Segoe UI", 9, false},
	fontBold:   {"Segoe UI", 9, true},
	fontMono:   {"Consolas", 10, false},
	fontLogo:   {"Segoe UI", 11, true},
}

type colorKind int

const (
	colorText colorKind = iota
	colorGrey
	colorBad
	colorOK
	colorWarn
	colorWhite
	colorBlue
	colorFace
	colorLine
	colorBadBg
)

type kind int

const (
	kLabel    kind = iota // one line of text
	kWrap                 // text that wraps; no height when empty
	kEdit                 // one-line text box
	kPassword             // one-line text box showing dots
	kButton
	kCheck
	kRadio
	kList  // the table on the main page
	kArea  // read-only text box of several lines
	kCombo // drop-down list; Text is its longest choice, for the check
	kPanel // a coloured box holding other controls
	kImage // the logo in the banner
	kProgress
	kScroll // the page's body: holds it, and scrolls it when it is too tall
)

type item struct {
	ID     string
	Kind   kind
	Text   string
	Font   fontKind
	Color  colorKind
	W      int // logical pixels: width of a text box, least width of a label or button
	Lines  int // text areas and the list: lines shown
	Center bool
	Hidden bool
	Extent int // kScroll: the height of what it holds, in pixels
}

type block struct {
	Left, Right []item
	Indent      int // logical pixels
	Gap         int // logical pixels above the block
	Panel       *panel
	Fill        bool // takes the height left over (one per page)
	Hidden      bool
}

type panel struct {
	ID     string
	Color  colorKind
	Pad    int
	Blocks []block
}

type pageSpec struct {
	Heading, Sub        string
	Body                []block
	FootLeft, FootRight []item
}

type dialogSpec struct {
	Title               string
	Width               int // logical pixels, client area
	Body                []block
	FootLeft, FootRight []item
}

// measurer gives text sizes in pixels at one DPI.
type measurer interface {
	TextWidth(f fontKind, s string) int
	LineHeight(f fontKind) int
	WrapHeight(f fontKind, s string, width int) int
}

type rect struct{ X, Y, W, H int }

// placed is a control and where it goes, in the client coordinates of the
// window or dialog. Parent is the panel it sits in ("" for none).
type placed struct {
	item
	Parent string
	R      rect
}

func (p placed) shown() bool { return !p.Hidden && p.R.W > 0 && p.R.H > 0 }

type layouter struct {
	dpi int
	m   measurer
	out []placed
}

func (l *layouter) s(v int) int { return (v*l.dpi + 48) / 96 }

func (l *layouter) put(it item, parent string, r rect) {
	l.out = append(l.out, placed{item: it, Parent: parent, R: r})
}

// hide records controls that aren't shown, so the window hides them.
func (l *layouter) hide(b block, parent string) {
	for _, it := range append(append([]item{}, b.Left...), b.Right...) {
		it.Hidden = true
		l.put(it, parent, rect{})
	}
	if b.Panel != nil {
		l.put(item{ID: b.Panel.ID, Kind: kPanel, Color: b.Panel.Color, Hidden: true}, parent, rect{})
		for _, c := range b.Panel.Blocks {
			l.hide(c, b.Panel.ID)
		}
	}
}

// ctlHeight is the height of a text box or button: 23 pixels at 96 DPI,
// more if the font needs it.
func (l *layouter) ctlHeight() int {
	h := l.m.LineHeight(fontNormal) + l.s(8)
	if min := l.s(23); h < min {
		h = min
	}
	return h
}

func (l *layouter) size(it item, avail int) (int, int) {
	lh := l.m.LineHeight(it.Font)
	switch it.Kind {
	case kLabel:
		w := l.m.TextWidth(it.Font, it.Text)
		if min := l.s(it.W); w < min {
			w = min
		}
		return w, lh
	case kWrap:
		if it.Text == "" {
			return avail, 0
		}
		return avail, l.m.WrapHeight(it.Font, it.Text, avail)
	case kEdit, kPassword, kCombo:
		w := avail
		if it.W > 0 && l.s(it.W) < avail {
			w = l.s(it.W)
		}
		return w, l.ctlHeight()
	case kButton:
		w := l.m.TextWidth(it.Font, it.Text) + l.s(24)
		min := it.W
		if min == 0 {
			min = 80
		}
		if l.s(min) > w {
			w = l.s(min)
		}
		return w, l.ctlHeight()
	case kCheck, kRadio:
		h := lh
		if min := l.s(17); h < min {
			h = min
		}
		return l.m.TextWidth(it.Font, it.Text) + l.s(22), h
	case kArea:
		return avail, it.Lines*l.m.LineHeight(it.Font) + l.s(8)
	case kProgress:
		return avail, l.s(18)
	case kList:
		return avail, l.s(26) + it.Lines*(lh+l.s(6))
	}
	return 0, 0
}

func (l *layouter) spacing(it item) int {
	if it.Kind == kButton {
		return l.s(8)
	}
	return l.s(6)
}

type sized struct {
	it   item
	w, h int
}

// row works out the sizes of a row's shown controls: right ones first,
// then left ones in the width that is left.
func (l *layouter) row(b block, w int) (left, right []sized, h int) {
	rw := 0
	for _, it := range b.Right {
		if it.Hidden {
			continue
		}
		iw, ih := l.size(it, w)
		right = append(right, sized{it, iw, ih})
		rw += iw + l.spacing(it)
	}
	x := l.s(b.Indent)
	for _, it := range b.Left {
		if it.Hidden {
			continue
		}
		iw, ih := l.size(it, w-rw-x)
		left = append(left, sized{it, iw, ih})
		x += iw + l.spacing(it)
	}
	for _, s := range append(append([]sized{}, left...), right...) {
		if s.h > h {
			h = s.h
		}
	}
	return left, right, h
}

func (l *layouter) placeRow(b block, x, y, w, h int, parent string) {
	left, right, _ := l.row(b, w)
	rx := x + w
	for i := len(right) - 1; i >= 0; i-- {
		s := right[i]
		rx -= s.w
		l.put(s.it, parent, rect{rx, y + (h-s.h)/2, s.w, s.h})
		rx -= l.spacing(s.it)
	}
	lx := x + l.s(b.Indent)
	for _, s := range left {
		ih := s.h
		if b.Fill {
			ih = h
		}
		l.put(s.it, parent, rect{lx, y + (h-ih)/2, s.w, ih})
		lx += s.w + l.spacing(s.it)
	}
	for _, it := range append(append([]item{}, b.Left...), b.Right...) {
		if it.Hidden {
			l.put(it, parent, rect{})
		}
	}
}

func (l *layouter) blockHeight(b block, w int) int {
	if b.Hidden {
		return 0
	}
	if b.Panel != nil {
		p := l.s(b.Panel.Pad)
		return 2*p + l.flowHeight(b.Panel.Blocks, w-2*p)
	}
	_, _, h := l.row(b, w)
	return h
}

func (l *layouter) flowHeight(bs []block, w int) int {
	y, first := 0, true
	for _, b := range bs {
		h := l.blockHeight(b, w)
		if h == 0 {
			continue
		}
		if !first {
			y += l.s(b.Gap)
		}
		y += h
		first = false
	}
	return y
}

// flow stacks blocks from (x, y) in width w. The Fill block takes what is
// left of availH.
func (l *layouter) flow(bs []block, x, y, w, availH int, parent string) {
	extra := availH - l.flowHeight(bs, w)
	if extra < 0 {
		extra = 0
	}
	first := true
	for _, b := range bs {
		h := l.blockHeight(b, w)
		if h == 0 {
			l.hide(b, parent)
			continue
		}
		if !first {
			y += l.s(b.Gap)
		}
		first = false
		if b.Fill {
			h += extra
		}
		if b.Panel != nil {
			p := l.s(b.Panel.Pad)
			l.put(item{ID: b.Panel.ID, Kind: kPanel, Color: b.Panel.Color}, parent, rect{x, y, w, h})
			l.flow(b.Panel.Blocks, x+p, y+p, w-2*p, h-2*p, b.Panel.ID)
		} else {
			l.placeRow(b, x, y, w, h, parent)
		}
		y += h
	}
}

// ---------- the window and dialogs ----------

// The window is about the size of the installer's dialogs.
const (
	winW, winH = 620, 460
	minW, minH = 580, 460
)

// windowBounds is the window's outer rectangle: the usual size at this
// DPI, centred on the work area and never larger than it.
func windowBounds(dpi int, work rect) rect {
	l := &layouter{dpi: dpi}
	w, h := l.s(winW), l.s(winH)
	if w > work.W {
		w = work.W
	}
	if h > work.H {
		h = work.H
	}
	return rect{work.X + (work.W-w)/2, work.Y + (work.H-h)/2, w, h}
}

// layoutPage places a page of the main window in a client area of the
// given size: banner, page, buttons along the bottom.
func layoutPage(p pageSpec, dpi int, client rect, m measurer) []placed {
	l := &layouter{dpi: dpi, m: m}
	cw, ch := client.W, client.H

	// The logo is about 3.8 times as wide as it is high.
	side, logoW, logoH := l.s(16), l.s(96), l.s(25)
	tw := cw - 2*side - logoW - l.s(16)
	hh := m.LineHeight(fontBold)
	subIndent := l.s(14)
	sh := m.WrapHeight(fontNormal, p.Sub, tw-subIndent)
	textH := hh + l.s(4) + sh
	bh := l.s(10) + textH + l.s(10)
	if min := l.s(60); bh < min {
		bh = min
	}
	ty := (bh - textH) / 2
	l.put(item{ID: "banner", Kind: kPanel, Color: colorWhite}, "", rect{0, 0, cw, bh})
	l.put(item{ID: "heading", Kind: kLabel, Font: fontBold, Text: p.Heading}, "banner", rect{side, ty, tw, hh})
	l.put(item{ID: "sub", Kind: kWrap, Text: p.Sub}, "banner", rect{side + subIndent, ty + hh + l.s(4), tw - subIndent, sh})
	l.put(item{ID: "logo", Kind: kImage}, "banner", rect{cw - side - logoW, (bh - logoH) / 2, logoW, logoH})
	l.put(item{ID: "line1", Kind: kPanel, Color: colorLine}, "", rect{0, bh, cw, l.s(1)})

	bt := l.ctlHeight()
	fh := l.s(10) + bt + l.s(10)
	fy := ch - fh
	l.put(item{ID: "line2", Kind: kPanel, Color: colorLine}, "", rect{0, fy - l.s(1), cw, l.s(1)})
	l.placeRow(block{Left: p.FootLeft, Right: p.FootRight}, l.s(12), fy+l.s(10), cw-l.s(24), bt, "")

	// The body sits in a box between the two lines. When it is taller than
	// the box, it gets a scroll bar on the right and the box holds all of
	// it: Extent is its full height, and the window shows a part of it.
	top, bottom := bh+l.s(1), fy-l.s(1)
	padTop, padBottom := l.s(14), l.s(10)
	bx, bw := l.s(22), cw-l.s(44)
	availH := bottom - top - padTop - padBottom
	extent := bottom - top
	if contentH := l.flowHeight(p.Body, bw); contentH > availH {
		bw -= scrollBarWidth(l)
		contentH = l.flowHeight(p.Body, bw)
		availH = contentH
		extent = padTop + contentH + padBottom
	}
	l.put(item{ID: bodyID, Kind: kScroll, Extent: extent}, "", rect{0, top, cw, bottom - top})
	l.flow(p.Body, bx, top+padTop, bw, availH, bodyID)
	return l.out
}

// bodyID is the box holding a page's body.
const bodyID = "body"

// scrollBarWidth is the width of a vertical scroll bar: 17 pixels at 96
// DPI, as Windows draws it.
func scrollBarWidth(l *layouter) int { return l.s(17) }

// layoutDialog places a dialog; its height follows its content.
func layoutDialog(d dialogSpec, dpi int, m measurer) (rect, []placed) {
	l := &layouter{dpi: dpi, m: m}
	pad := l.s(14)
	cw := l.s(d.Width)
	bodyH := l.flowHeight(d.Body, cw-2*pad)
	bt := l.ctlHeight()
	ch := pad + bodyH + l.s(16) + bt + pad
	l.flow(d.Body, pad, pad, cw-2*pad, bodyH, "")
	l.placeRow(block{Left: d.FootLeft, Right: d.FootRight}, pad, ch-pad-bt, cw-2*pad, bt, "")
	return rect{0, 0, cw, ch}, l.out
}

// find returns the placed control with this ID.
func find(items []placed, id string) placed {
	for _, p := range items {
		if p.ID == id {
			return p
		}
	}
	return placed{}
}
