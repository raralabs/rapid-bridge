package main

import "fmt"

// The first-run wizard (--wizard): the programs that will use Rapid Bridge,
// the bank, the keys for each program, then a summary. The bank and upload
// pages are the usual ones with a different footer; these are its own.

type wizProgramRow struct {
	clientInfo
	Unsupported bool // shown, but can't be chosen
	Picked      bool
}

type wizProgramsView struct {
	Installed string // "Rapid Bridge 1.5.0 is installed." in the installer's window
	Msg       string
	MsgColor  colorKind
	Rows      []wizProgramRow // grouped by publisher (byPublisher)
	SaveTo    string          // folder for downloads, shown under the last ticked program
}

const anotherProgram = "Another program: I'll enter its application details myself"

// wizProgramsPageSpec: Another program first, since any program the bank
// supports works; then the directory's programs in sections by publisher,
// none ticked unless the installer's APP names one. "Save downloads in"
// shows under the last ticked program, as it only matters once one is.
func wizProgramsPageSpec(v wizProgramsView) pageSpec {
	body := []block{
		row(0, wrap("wiz.installed", v.Installed, colorOK)),
		row(6, wrap("wiz.msg", v.Msg, v.MsgColor)),
		row(12, item{ID: "wiz.another", Kind: kCheck, Text: anotherProgram}),
		{Indent: 20, Gap: 2, Left: []item{wrap("wiz.anotherHint", "For a program that isn't listed. You need its application slug from your bank's portal.", colorGrey)}},
	}
	last := -1
	for i, r := range v.Rows {
		if r.Picked && !r.Unsupported {
			last = i
		}
	}
	for i, r := range v.Rows {
		id := func(s string) string { return fmt.Sprintf("wiz.%s.%d", s, i) }
		if i == 0 || r.Group != v.Rows[i-1].Group {
			body = append(body, groupBlocks("wiz", i, r.clientInfo)...)
		}
		if r.Unsupported {
			body = append(body, row(12, item{ID: id("name"), Kind: kLabel, Text: r.Name, Color: colorGrey}))
			body = append(body, infoBlocks("wiz", i, r.clientInfo, 20, colorGrey)...)
			body = append(body, block{Indent: 20, Gap: 2, Left: []item{wrap(id("unsupported"), unsupportedText, colorGrey)}})
			continue
		}
		body = append(body, row(12, item{ID: id("pick"), Kind: kCheck, Text: r.Name}))
		body = append(body, infoBlocks("wiz", i, r.clientInfo, 20, colorText)...)
		if i == last {
			body = append(body, saveToBlocks("wiz", v.SaveTo, 20)...)
		}
	}
	if last < 0 {
		body = append(body, saveToBlocks("wiz", "", 20)...)
	}
	return pageSpec{
		Heading:   "What will use Rapid Bridge?",
		Sub:       "Rapid Bridge works with any program your bank supports. Choose what you'll use on this PC, or nothing yet; you can add programs later.",
		Body:      body,
		FootRight: []item{button("wiz.next", "Next >"), button("wiz.cancel", "Cancel")},
	}
}

// saveToBlocks is the folder downloads go into, with Change…, indented by
// indent; hidden when dir is "".
func saveToBlocks(prefix, dir string, indent int) []block {
	return []block{
		{Indent: indent, Gap: 10, Left: []item{{ID: prefix + ".saveToLabel", Kind: kLabel, Font: fontBold, Text: "Save downloads in"}}, Hidden: dir == ""},
		{Indent: indent, Gap: 4, Left: []item{wrap(prefix+".saveTo", dir, colorText)}, Right: []item{button(prefix+".browse", "Change…")}, Hidden: dir == ""},
	}
}

// wizDoneRow is one program on the last page.
type wizDoneRow struct {
	Name         string
	State        string
	StateColor   colorKind
	Instructions string
	Saved        string // where Setup saved it; "" when the installer saves it
	Ready        bool   // downloaded and checked: it can be opened
}

type wizDoneView struct {
	Bank     string // the sentence about the bank
	Rows     []wizDoneRow
	Apps     []string // "Another program" applications: their slugs
	Msg      string
	MsgColor colorKind
	Reboot   bool
}

func wizDonePageSpec(v wizDoneView) pageSpec {
	body := []block{row(0, wrap("done.bank", v.Bank, colorText))}
	for i, r := range v.Rows {
		id := func(s string) string { return fmt.Sprintf("done.%s.%d", s, i) }
		body = append(body,
			row(14, item{ID: id("name"), Kind: kLabel, Font: fontBold, Text: r.Name}),
			row(2, wrap(id("state"), r.State, r.StateColor)),
			row(4, wrap(id("instructions"), r.Instructions, colorText)),
			block{Gap: 6, Left: []item{{ID: id("open"), Kind: kCheck, Text: "Open " + r.Name + " when I click Finish"}}, Right: []item{{ID: id("show"), Kind: kButton, Text: "Show in folder", Hidden: r.Saved == ""}}, Hidden: !r.Ready},
		)
	}
	for i, slug := range v.Apps {
		body = append(body,
			row(14, item{ID: fmt.Sprintf("done.app.%d", i), Kind: kLabel, Font: fontBold, Text: slug}),
			row(2, wrap(fmt.Sprintf("done.appText.%d", i), "Its keys are ready. Set up the program itself as its own instructions say.", colorText)),
		)
	}
	reboot := ""
	if v.Reboot {
		reboot = "Restart Windows to finish installing Rapid Bridge."
	}
	body = append(body,
		row(14, wrap("done.msg", v.Msg, v.MsgColor)),
		row(10, wrap("done.reboot", reboot, colorWarn)),
		row(14, wrap("done.later", "To add a bank or a program later, open Start > Rapid Bridge Setup.", colorGrey)),
	)
	return pageSpec{
		Heading:   "Rapid Bridge is set up",
		Sub:       "Here is what happens next.",
		Body:      body,
		FootRight: []item{button("done.finish", "Finish")},
	}
}
