package main

import (
	"fmt"
)

// The pages and dialogs: their controls, in order, with their text. The
// window (ui_windows.go) creates a control for each ID and puts it where
// layout.go says. IDs on the main window start with the page's name.

func lbl(id, text string) item { return item{ID: id, Kind: kLabel, Text: text} }
func grey(id, text string) item {
	return item{ID: id, Kind: kLabel, Text: text, Color: colorGrey}
}
func wrap(id, text string, c colorKind) item { return item{ID: id, Kind: kWrap, Text: text, Color: c} }
func button(id, text string) item            { return item{ID: id, Kind: kButton, Text: text} }
func edit(id string, w int) item             { return item{ID: id, Kind: kEdit, W: w} }
func row(gap int, left ...item) block        { return block{Left: left, Gap: gap} }

// ---------- main page ----------

type mainView struct {
	Status      string // the line at the top; empty when the bridge is stopped
	StatusColor colorKind
	Stopped     bool
	StopReason  string
	Problem     string
	Programs    bool // show Rapid clients… (a directory is built in)
}

const (
	stoppedTitle = "Rapid Bridge stopped because of an error, so programs on this PC can't reach the bank."
	noBanksYet   = "No banks yet. Click Add bank… You need the bank's Rapid portal address and bank code; the bank gives you both."
	addBankFirst = "Add a bank first. You need its Rapid portal address and bank code; the bank gives you both."
)

func mainPageSpec(v mainView) pageSpec {
	return pageSpec{
		Heading: "Banks and applications",
		Sub:     "What this PC is set up to reach.",
		Body: []block{
			{Left: []item{{ID: "main.led", Kind: kLabel, Text: "●", Color: v.StatusColor}, lbl("main.status", v.Status)}, Hidden: v.Status == ""},
			{Hidden: !v.Stopped, Panel: &panel{ID: "main.stop", Color: colorBadBg, Pad: 10, Blocks: []block{
				row(0, item{ID: "main.stopTitle", Kind: kWrap, Font: fontBold, Color: colorBad, Text: stoppedTitle}),
				row(6, wrap("main.stopReason", v.StopReason, colorText)),
				row(8, button("main.start", "Start it"), button("main.stopAdvanced", "Advanced…")),
			}}},
			row(8, wrap("main.problem", v.Problem, colorText)),
			{Left: []item{{ID: "main.list", Kind: kList, Lines: 3}}, Fill: true, Gap: 8},
			{Left: []item{button("main.upload", "Upload keys…"), button("main.renew", "Renew keys…")},
				Right: []item{button("main.addApp", "Add application…"), button("main.addBank", "Add bank…")}, Gap: 8},
		},
		FootLeft:  mainFootLeft(v.Programs),
		FootRight: []item{button("main.close", "Close")},
	}
}

func mainFootLeft(programs bool) []item {
	l := []item{button("main.advanced", "Advanced…")}
	if programs {
		l = append(l, button("main.programs", "Rapid clients…"))
	}
	return l
}

// ---------- add bank ----------

func wizardFoot(page string) ([]item, []item) {
	return []item{button(page+".advanced", "Advanced…")},
		[]item{button(page+".back", "< Back"), button(page+".next", "Next >"), button(page+".cancel", "Cancel")}
}

// bankOther is the last choice in Your bank: a bank that isn't listed.
const bankOther = "Another bank: enter its address and code below"

// bankPageSpec is Add a bank. banks are the names from the directory; with
// none (no directory, or it didn't load) the page asks only for the address
// and code. skip adds Skip, for the first-run wizard.
func bankPageSpec(msg string, msgColor colorKind, banks []string, skip bool) pageSpec {
	l, r := wizardFoot("bank")
	sub := "Choose your bank, or enter the Rapid portal address and bank code it gave you."
	if skip {
		r = []item{button("bank.back", "< Back"), button("bank.skip", "Skip"), button("bank.next", "Next >"), button("bank.cancel", "Cancel")}
		sub += " Skip it if you don't have them yet."
	}
	var body []block
	if len(banks) > 0 {
		longest := bankOther
		for _, b := range banks {
			if len(b) > len(longest) {
				longest = b
			}
		}
		body = append(body,
			row(0, lbl("bank.pickLabel", "Your bank:")),
			row(4, item{ID: "bank.pick", Kind: kCombo, W: 340, Text: longest}),
			row(4, grey("bank.pickHint", "Choosing a bank fills in its address and code.")),
		)
	}
	gap := 0
	if len(body) > 0 {
		gap = 14
	}
	body = append(body,
		row(gap, lbl("bank.portalLabel", "Rapid portal address:")),
		row(4, edit("bank.portal", 340)),
		row(10, lbl("bank.codeLabel", "Bank code:")),
		row(4, edit("bank.code", 180)),
		row(14, wrap("bank.msg", msg, msgColor)),
	)
	return pageSpec{
		Heading:  "Add a bank",
		Sub:      sub,
		Body:     body,
		FootLeft: l, FootRight: r,
	}
}

// bankDonePageSpec ends Add a bank. Its button opens Add an application
// with this bank chosen.
func bankDonePageSpec(code, portal string) pageSpec {
	return pageSpec{
		Heading: code + " is added",
		Sub:     "Rapid Bridge can now reach this bank.",
		Body: []block{
			row(0, wrap("bankDone.keys", fmt.Sprintf("Rapid Bridge has %s's public keys from %s.", code, portal), colorText)),
			row(10, wrap("bankDone.next", "Next, upload an application's keys to this bank. Add a new application now, or click Upload keys… in the main window for one you already have.", colorText)),
			row(10, button("bankDone.addApp", "Add an application…")),
		},
		FootRight: []item{button("bankDone.back", "< Back"), button("bankDone.finish", "Finish")},
	}
}

// ---------- add application ----------

type appView struct {
	Msg      string
	MsgColor colorKind
}

func appPageSpec(v appView) pageSpec {
	l, r := wizardFoot("app")
	body := []block{
		row(0, lbl("app.slugLabel", "Application slug:")),
		row(4, edit("app.slug", 300)),
		row(4, grey("app.hint", "Shown on the application's page in the portal.")),
		row(14, wrap("app.create", "Click Next to create the keys for this application. The same keys go to every bank it calls.", colorText)),
		row(10, wrap("app.msg", v.Msg, v.MsgColor)),
	}
	return pageSpec{
		Heading: "Add an application",
		Sub:     "Step 1 of 2. Find the application in the portal: open the business, then Applications.",
		Body:    body, FootLeft: l, FootRight: r,
	}
}

// ---------- renew ----------

func renewPageSpec(slug, current, until, msg string, msgColor colorKind) pageSpec {
	l, r := wizardFoot("renew")
	return pageSpec{
		Heading: "Renew the keys for " + slug,
		Sub:     "Step 1 of 2. New keys replace the current ones at each bank once it has them.",
		Body: []block{
			row(0, wrap("renew.text", fmt.Sprintf("This makes new keys for %s. Upload them to each bank it calls on the next page.", slug), colorText)),
			row(10, wrap("renew.current", fmt.Sprintf("Until a bank has the new keys, the current ones keep working there until %s, so upload the new ones before then.", current), colorText)),
			row(10, wrap("renew.until", fmt.Sprintf("The new keys are valid until %s.", until), colorText)),
			row(10, wrap("renew.msg", msg, msgColor)),
		},
		FootLeft: l, FootRight: r,
	}
}

// ---------- upload keys ----------

type uploadView struct {
	// Banks are the choices in the Bank list, as "code (portal)"; with
	// none the page asks for a bank first.
	Banks              []string
	Slug, Step         string
	Fingerprint, Until string
	Msg                string
	MsgColor           colorKind
	// Finish is the last button's text: Finish, or Next > in the wizard.
	Finish string
}

const uploadThen = "Then test the connection from the program that uses this application."

func uploadPageSpec(u uploadView) pageSpec {
	sub := fmt.Sprintf("Each bank %s calls needs them before programs on this PC can use it there.", u.Slug)
	if u.Step != "" {
		sub = u.Step + ". " + sub
	}
	fp := func(id, name, value string) block {
		return row(4, item{ID: id + "Name", Kind: kLabel, Text: name, W: 110}, item{ID: id, Kind: kLabel, Font: fontMono, Text: value})
	}
	fpRows := []block{fp("upload.fingerprint", "Fingerprint", u.Fingerprint), fp("upload.until", "Valid until", u.Until)}
	fpRows[0].Gap = 0
	var bankRows []block
	if len(u.Banks) == 0 {
		bankRows = []block{
			row(0, wrap("upload.noBanks", addBankFirst, colorText)),
			row(8, button("upload.addBank", "Add a bank…")),
		}
	} else {
		longest := ""
		for _, b := range u.Banks {
			if len(b) > len(longest) {
				longest = b
			}
		}
		bankRows = []block{
			row(0, lbl("upload.bankLabel", "Bank:")),
			row(4, item{ID: "upload.bank", Kind: kCombo, W: 340, Text: longest}),
		}
	}
	body := bankRows
	if len(u.Banks) > 0 {
		// The steps start with choosing a bank, so they wait until there is one.
		body = append(body,
			row(10, wrap("upload.step1", "1. Choose the bank and click Open upload page. Your browser opens its portal; log in if it asks.", colorText)),
			row(6, wrap("upload.step2", "2. Check that the portal shows this fingerprint, then click Upload there. Repeat for each bank.", colorText)))
	}
	body = append(body,
		block{Gap: 8, Panel: &panel{ID: "upload.fp", Color: colorWhite, Pad: 10, Blocks: fpRows}},
		row(10, button("upload.open", "Open upload page"), button("upload.copy", "Copy link"), button("upload.byHand", "Copy the keys by hand…")),
		row(8, wrap("upload.msg", u.Msg, u.MsgColor)),
		row(8, wrap("upload.then", uploadThen, colorGrey)),
	)
	return pageSpec{
		Heading:   "Upload the keys for " + u.Slug,
		Sub:       sub,
		Body:      body,
		FootRight: []item{button("upload.finish", u.finishText())},
	}
}

func (u uploadView) finishText() string {
	if u.Finish == "" {
		return "Finish"
	}
	return u.Finish
}

// ---------- programs ----------

type programRow struct {
	clientInfo
	State      string // what happened to its download
	StateColor colorKind
	Saved      string // path once downloaded
	// Unsupported: Setup can't handle this kind yet (an installer, or a
	// kind newer than this Setup); there is no Download button.
	Unsupported bool
}

// unsupportedText is shown under a Rapid client Setup can't set up yet.
const unsupportedText = "This version of Rapid Bridge Setup can't install this program yet."

type programsView struct {
	Msg      string // loading, or why the list could not be loaded
	MsgColor colorKind
	Rows     []programRow
	SaveTo   string // the folder downloads go into
}

// programsPageSpec lists the Rapid clients in the directory, in sections by
// publisher (byPublisher), under the folder downloads go into. Each has
// Download, then Show in folder once it is saved.
func programsPageSpec(v programsView) pageSpec {
	body := []block{row(0, wrap("prog.msg", v.Msg, v.MsgColor))}
	saveTo := ""
	if len(v.Rows) > 0 {
		saveTo = v.SaveTo
	}
	body = append(body, saveToBlocks("prog", saveTo, 0)...)
	for i, r := range v.Rows {
		id := func(s string) string { return fmt.Sprintf("prog.%s.%d", s, i) }
		if i == 0 || r.Group != v.Rows[i-1].Group {
			body = append(body, groupBlocks("prog", i, r.clientInfo)...)
		}
		body = append(body, row(14, item{ID: id("name"), Kind: kLabel, Font: fontBold, Text: r.Name}))
		body = append(body, infoBlocks("prog", i, r.clientInfo, 0, colorText)...)
		body = append(body,
			block{Gap: 6, Left: []item{button(id("get"), "Download")}, Hidden: r.Saved != "" || r.Unsupported},
			block{Gap: 6, Left: []item{button(id("show"), "Show in folder")}, Hidden: r.Saved == ""},
			row(4, wrap(id("state"), r.State, r.StateColor)),
		)
	}
	return pageSpec{
		Heading:   "Rapid clients",
		Sub:       "Programs that work with Rapid Bridge. Each download is checked before it is saved.",
		Body:      body,
		FootRight: []item{button("prog.back", "< Back")},
	}
}

// ---------- dialogs ----------

type advancedView struct {
	PasswordHint string
	Address      string
	Certificate  string
	Home         string
	Version      string
	Msg          string
	MsgColor     colorKind
}

func advancedSpec(v advancedView) dialogSpec {
	detail := func(id, name, value string) block {
		return row(4, item{ID: id + "Name", Kind: kLabel, Text: name, Color: colorGrey, W: 110}, lbl(id, value))
	}
	body := append(connectionBlocks(v.PasswordHint),
		row(8, item{ID: "adv.startWithWindows", Kind: kCheck, Text: "Start Rapid Bridge when Windows starts"}),
		block{Indent: 20, Gap: 2, Left: []item{grey("adv.startHint", "Otherwise it runs once someone starts it here or from a program that uses it.")}},
		detail("adv.address", "Address", v.Address),
		detail("adv.cert", "Certificate", v.Certificate),
		detail("adv.home", "Banks and keys", v.Home),
		detail("adv.version", "Version", v.Version),
		row(8, item{ID: "adv.showVersions", Kind: kCheck, Text: "Show key versions in the list"}),
		row(10, wrap("adv.msg", v.Msg, v.MsgColor)),
	)
	return dialogSpec{
		Title: "Advanced", Width: 520, Body: body,
		FootLeft:  []item{button("adv.log", "Open the log")},
		FootRight: []item{button("adv.ok", "OK"), button("adv.cancel", "Cancel")},
	}
}

// connectionBlocks are the proxy and port settings, in Advanced and in the
// installer's Advanced.
func connectionBlocks(passwordHint string) []block {
	return []block{
		row(0, item{ID: "adv.netTitle", Kind: kLabel, Font: fontBold, Text: "Internet connection to the bank"}),
		row(6, item{ID: "adv.direct", Kind: kRadio, Text: "Connect directly"}),
		row(2, item{ID: "adv.proxy", Kind: kRadio, Text: "Use a proxy server"}),
		{Indent: 20, Gap: 4, Left: []item{lbl("adv.hostLabel", "Address"), edit("adv.host", 190), lbl("adv.portLabel", "Port"), edit("adv.port", 60)}},
		{Indent: 20, Gap: 6, Left: []item{{ID: "adv.auth", Kind: kCheck, Text: "The proxy needs a user name and password"}}},
		{Indent: 40, Gap: 4, Left: []item{lbl("adv.userLabel", "User name"), edit("adv.user", 130), lbl("adv.passwordLabel", "Password"), {ID: "adv.password", Kind: kPassword, W: 130}}},
		{Indent: 20, Gap: 4, Left: []item{grey("adv.passwordHint", passwordHint)}, Hidden: passwordHint == ""},
		{Indent: 20, Gap: 4, Left: []item{grey("adv.ask", "Ask your IT team if you are not sure.")}},
		row(16, item{ID: "adv.pcTitle", Kind: kLabel, Font: fontBold, Text: "This PC"}),
		row(6, lbl("adv.bridgePortLabel", "Port for programs on this PC"), edit("adv.bridgePort", 60)),
		row(2, grey("adv.bridgePortHint", "Change it only if another program already uses this port.")),
	}
}

func bankAdvancedSpec() dialogSpec {
	return dialogSpec{
		Title: "Advanced", Width: 440,
		Body: []block{
			row(0, wrap("bankAdv.text", "Only if the bank gave you separate addresses. Leave both empty to use the portal address.", colorText)),
			row(10, lbl("bankAdv.apiLabel", "Portal API address:")),
			row(4, edit("bankAdv.api", 0)),
			row(8, lbl("bankAdv.connectLabel", "Rapid API address:")),
			row(4, edit("bankAdv.connect", 0)),
		},
		FootRight: []item{button("bankAdv.ok", "OK"), button("bankAdv.cancel", "Cancel")},
	}
}

func daysSpec() dialogSpec {
	return dialogSpec{
		Title: "Advanced", Width: 400,
		Body: []block{
			row(0, lbl("days.label", "Keys are valid for"), edit("days.value", 60), lbl("days.unit", "days.")),
			row(8, wrap("days.hint", "The portal accepts up to one year (365 days). You renew them in this program before they expire.", colorGrey)),
		},
		FootRight: []item{button("days.ok", "OK"), button("days.cancel", "Cancel")},
	}
}

func keysByHandSpec(k Keys, saved string) dialogSpec {
	value := func(id, name string, lines, gap int) []block {
		return []block{
			{Gap: gap, Left: []item{{ID: id + "Name", Kind: kLabel, Font: fontBold, Text: name}}, Right: []item{button(id+"Copy", "Copy")}},
			row(4, item{ID: id, Kind: kArea, Font: fontMono, Lines: lines}),
		}
	}
	portal := k.Portal
	if portal == "" {
		portal = "the bank's portal"
	}
	body := []block{row(0, wrap("byHand.text", fmt.Sprintf("In %s: open the business, then the application %s, then Keys, then Upload Keys. Copy each value into the form.", portal, k.Slug), colorText))}
	body = append(body, value("byHand.version", "Key version", 1, 10)...)
	body = append(body, value("byHand.ed", "ED25519 public key", 3, 8)...)
	body = append(body, value("byHand.rsa", "RSA public key", 5, 8)...)
	body = append(body, value("byHand.until", "Valid until", 1, 8)...)
	return dialogSpec{
		Title: "Copy the keys by hand", Width: 580, Body: body,
		FootLeft:  []item{button("byHand.save", "Save as text file…"), grey("byHand.saved", saved)},
		FootRight: []item{button("byHand.close", "Close")},
	}
}
