package main

import (
	"testing"

	"rapid-bridge/pkg/directory"
)

func TestClientInfo(t *testing.T) {
	rc := directory.RapidClient{
		Name: "Rapid Treasury", Version: "1.4.0", Released: "2026-12-15",
		Summary: "Short.", Description: "Longer.", Publisher: "Rara Labs",
		Requirements: "64-bit Excel", InfoURL: "https://example.com/rt",
		Download: directory.File{Size: 163260},
	}
	c := clientInfoOf(rc)
	want := clientInfo{
		Name: "Rapid Treasury 1.4.0", About: "Longer.",
		Details: "64-bit Excel · 160 KB · Released 15 Dec 2026",
		InfoURL: "https://example.com/rt", Group: "From Rara Labs",
		Note: "Rara Labs makes Rapid Bridge. These are its own programs that use it. They're optional.",
	}
	if c != want {
		t.Fatalf("got %+v\nwant %+v", c, want)
	}

	c = clientInfoOf(directory.RapidClient{Name: "X", Summary: "Short.", Released: "soon"})
	if c.About != "Short." || c.Details != "" || c.Group != "Other programs" {
		t.Fatalf("without details: %+v", c)
	}
	if c := clientInfoOf(directory.RapidClient{Publisher: "Acme"}); c.Group != "From Acme" {
		t.Fatalf("other publisher: %+v", c)
	}
	if s := sizeText(5 << 20); s != "5.0 MB" {
		t.Fatalf("sizeText = %q", s)
	}
}

func TestByPublisher(t *testing.T) {
	list := []directory.RapidClient{
		{ID: "a", Publisher: "Rara Labs"}, {ID: "b", Publisher: "Acme"},
		{ID: "c"}, {ID: "d", Publisher: "rara labs"}, {ID: "e", Publisher: "Acme"},
	}
	var got string
	for _, rc := range byPublisher(list) {
		got += rc.ID
	}
	if got != "adbec" {
		t.Fatalf("order %q, want adbec", got)
	}
}

func TestInfoURLOK(t *testing.T) {
	for u, ok := range map[string]bool{
		"https://rapidlinks.io/treasury": true,
		"http://rapidlinks.io":           false,
		`https://x.io/"a`:                false,
		"https://x.io/a b":               false,
		"":                               false,
	} {
		if infoURLOK(u) != ok {
			t.Errorf("infoURLOK(%q) = %v", u, !ok)
		}
	}
}

// blockIndex is the index of the block holding the item id, or -1.
func blockIndex(bs []block, id string) (int, block) {
	for i, b := range bs {
		for _, it := range append(append([]item{}, b.Left...), b.Right...) {
			if it.ID == id {
				return i, b
			}
		}
	}
	return -1, block{}
}

func TestWizardSaveToFollowsTicks(t *testing.T) {
	rt := clientInfoOf(directory.RapidClient{Name: "Rapid Treasury", Publisher: "Rara Labs"})
	other := clientInfoOf(directory.RapidClient{Name: "Other", Publisher: "Rara Labs"})
	v := wizProgramsView{SaveTo: `C:\Users\me\Documents`, Rows: []wizProgramRow{{clientInfo: rt}, {clientInfo: other}}}

	spec := wizProgramsPageSpec(v)
	if _, b := blockIndex(spec.Body, "wiz.saveTo"); !b.Hidden {
		t.Fatal("Save downloads in shows with nothing ticked")
	}
	if i, _ := blockIndex(spec.Body, "wiz.another"); i > 3 {
		t.Fatalf("Another program is block %d; it comes first", i)
	}
	if n := countID(spec.Body, "wiz.group.0"); n != 1 {
		t.Fatalf("one section heading expected, got %d", n)
	}
	if n := countID(spec.Body, "wiz.group.1"); n != 0 {
		t.Fatal("the second program of a section got its own heading")
	}

	v.Rows[0].Picked = true
	spec = wizProgramsPageSpec(v)
	at, b := blockIndex(spec.Body, "wiz.saveTo")
	info, _ := blockIndex(spec.Body, "wiz.info.0")
	next, _ := blockIndex(spec.Body, "wiz.pick.1")
	if b.Hidden || at < info || at > next || b.Indent != 20 {
		t.Fatalf("Save downloads in at %d (hidden %v, indent %d); want under program 0 (blocks %d to %d)", at, b.Hidden, b.Indent, info, next)
	}

	v.Rows[1].Picked = true
	spec = wizProgramsPageSpec(v)
	if at, _ := blockIndex(spec.Body, "wiz.saveTo"); at < next {
		t.Fatal("Save downloads in isn't under the last ticked program")
	}
	if n := countID(spec.Body, "wiz.saveTo"); n != 1 {
		t.Fatalf("Save downloads in listed %d times", n)
	}
}

func countID(bs []block, id string) int {
	n := 0
	for _, b := range bs {
		for _, it := range append(append([]item{}, b.Left...), b.Right...) {
			if it.ID == id {
				n++
			}
		}
	}
	return n
}
