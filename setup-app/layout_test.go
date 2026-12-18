package main

import (
	"fmt"
	"testing"
)

// fixedMeasure: every character 7 pixels wide, lines 16 high.
type fixedMeasure struct{}

func (fixedMeasure) TextWidth(f fontKind, s string) int { return 7 * len(s) }
func (fixedMeasure) LineHeight(f fontKind) int          { return 16 }
func (fixedMeasure) WrapHeight(f fontKind, s string, width int) int {
	if s == "" {
		return 0
	}
	perLine := width / 7
	if perLine < 1 {
		perLine = 1
	}
	return 16 * ((len(s) + perLine - 1) / perLine)
}

func pageWith(lines int) pageSpec {
	p := pageSpec{Heading: "H", Sub: "S", FootRight: []item{button("next", "Next >")}}
	for i := 0; i < lines; i++ {
		p.Body = append(p.Body, row(6, wrap(fmt.Sprintf("l.%d", i), "A line of text.", colorText)))
	}
	return p
}

func TestBodyScrollsOnlyWhenTooTall(t *testing.T) {
	client := rect{0, 0, 620, 420}

	items := layoutPage(pageWith(3), 96, client, fixedMeasure{})
	body := find(items, bodyID)
	if body.Kind != kScroll || body.Extent != body.R.H {
		t.Fatalf("short page: body %+v; its extent should be its height", body)
	}
	short := find(items, "l.0")
	if short.Parent != bodyID {
		t.Fatalf("body rows sit in %q, want %q", short.Parent, bodyID)
	}
	if foot := find(items, "next"); foot.Parent != "" || foot.R.Y < body.R.Y+body.R.H {
		t.Fatalf("the footer button is in the body or above its end: %+v", foot)
	}

	items = layoutPage(pageWith(40), 96, client, fixedMeasure{})
	body = find(items, bodyID)
	if body.Extent <= body.R.H {
		t.Fatalf("tall page: extent %d, box %d; want it to scroll", body.Extent, body.R.H)
	}
	last := find(items, "l.39")
	if end := last.R.Y + last.R.H; end > body.R.Y+body.Extent {
		t.Fatalf("last row ends at %d, past the body's extent %d", end, body.R.Y+body.Extent)
	}
	if tall := find(items, "l.0"); tall.R.W >= short.R.W {
		t.Fatalf("rows keep width %d with a scroll bar (was %d)", tall.R.W, short.R.W)
	}
}
