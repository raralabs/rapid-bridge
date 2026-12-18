package main

import (
	"fmt"
	"strings"
	"time"

	"rapid-bridge/pkg/directory"
)

// What the two programs pages (the wizard's first page and Rapid clients…)
// show about a Rapid client from the directory.

// maker makes Rapid Bridge. Its own programs are listed under a heading
// that says so, so nobody takes them for something Rapid Bridge needs.
const maker = "Rara Labs"

type clientInfo struct {
	Name    string // with its version
	About   string // the description, or the summary
	Details string // requirements · size · released
	InfoURL string // "" hides More about it
	Group   string // heading of the section it is in
	Note    string // the line under that heading
}

func clientInfoOf(rc directory.RapidClient) clientInfo {
	c := clientInfo{Name: rc.Name, About: rc.Description, InfoURL: rc.InfoURL}
	if rc.Version != "" {
		c.Name += " " + rc.Version
	}
	if c.About == "" {
		c.About = rc.Summary
	}
	var details []string
	if rc.Requirements != "" {
		details = append(details, rc.Requirements)
	}
	if rc.Download.Size > 0 {
		details = append(details, sizeText(rc.Download.Size))
	}
	if t, err := time.Parse("2006-01-02", rc.Released); err == nil {
		details = append(details, "Released "+t.Format("2 Jan 2006"))
	}
	c.Details = strings.Join(details, " · ")
	switch p := rc.Publisher; {
	case strings.EqualFold(p, maker):
		c.Group = "From " + maker
		c.Note = maker + " makes Rapid Bridge. These are its own programs that use it. They're optional."
	case p != "":
		c.Group = "From " + p
		c.Note = "Programs from " + p + " that work with Rapid Bridge. They're optional."
	default:
		c.Group = "Other programs"
		c.Note = "Programs that work with Rapid Bridge. They're optional."
	}
	return c
}

// sizeText is a download's size, e.g. "160 KB" or "2.4 MB".
func sizeText(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// byPublisher keeps each publisher's programs together, publishers in the
// order they first appear, so each section is listed once.
func byPublisher(list []directory.RapidClient) []directory.RapidClient {
	var order []string
	groups := map[string][]directory.RapidClient{}
	for _, rc := range list {
		g := clientInfoOf(rc).Group
		if _, ok := groups[g]; !ok {
			order = append(order, g)
		}
		groups[g] = append(groups[g], rc)
	}
	out := make([]directory.RapidClient, 0, len(list))
	for _, g := range order {
		out = append(out, groups[g]...)
	}
	return out
}

// groupBlocks is the section heading and its note, before the first row of
// a section.
func groupBlocks(prefix string, i int, c clientInfo) []block {
	return []block{
		row(20, item{ID: fmt.Sprintf("%s.group.%d", prefix, i), Kind: kLabel, Font: fontBold, Text: c.Group}),
		row(2, wrap(fmt.Sprintf("%s.groupNote.%d", prefix, i), c.Note, colorGrey)),
	}
}

// infoBlocks are the description, the details line and More about it,
// indented by indent.
func infoBlocks(prefix string, i int, c clientInfo, indent int, about colorKind) []block {
	id := func(s string) string { return fmt.Sprintf("%s.%s.%d", prefix, s, i) }
	return []block{
		{Indent: indent, Gap: 2, Left: []item{wrap(id("summary"), c.About, about)}},
		{Indent: indent, Gap: 2, Left: []item{wrap(id("details"), c.Details, colorGrey)}},
		{Indent: indent, Gap: 4, Left: []item{button(id("info"), "More about it")}, Hidden: c.InfoURL == ""},
	}
}

// infoURLOK is whether u may be handed to Explorer to open: the directory
// checked it is https://; this also keeps it to one quoted argument.
func infoURLOK(u string) bool {
	return strings.HasPrefix(u, "https://") && !strings.ContainsAny(u, "\"\r\n\t ")
}
