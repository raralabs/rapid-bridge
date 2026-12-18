//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tailscale/walk"
	"github.com/tailscale/win"

	"rapid-bridge/pkg/directory"
)

// The window copies the installer's dialogs: white banner with a bold
// heading and an indented line under it, grey body, buttons along the
// bottom with Advanced… on the left. Add bank, Add application, Renew and
// Upload keys are wizard pages in the same window. What goes where is in
// pages.go and layout.go; this file creates the controls and handles them.

var palette = map[colorKind]walk.Color{
	colorText:  walk.RGB(0, 0, 0),
	colorGrey:  walk.RGB(85, 85, 85),
	colorBad:   walk.RGB(196, 43, 28),
	colorOK:    walk.RGB(16, 124, 16),
	colorWarn:  walk.RGB(154, 91, 0),
	colorWhite: walk.RGB(255, 255, 255),
	colorBlue:  walk.RGB(31, 78, 140),
	colorFace:  walk.RGB(240, 240, 240),
	colorLine:  walk.RGB(213, 213, 213),
	colorBadBg: walk.RGB(253, 243, 242),
}

const keyVersionsSetting = "ShowKeyVersions"

// saveDirSetting is the folder chosen for downloads.
const saveDirSetting = "DownloadFolder"

var brushes = map[colorKind]walk.Brush{}

func brush(c colorKind) walk.Brush {
	if b, ok := brushes[c]; ok {
		return b
	}
	b, err := walk.NewSolidColorBrush(palette[c])
	if err != nil {
		return nil
	}
	brushes[c] = b
	return b
}

var measurers = map[int]*gdiMeasurer{}

func measureAt(dpi int) *gdiMeasurer {
	if m, ok := measurers[dpi]; ok {
		return m
	}
	m := newGDIMeasurer(dpi)
	measurers[dpi] = m
	return m
}

// ---------- surface: controls placed by layout.go ----------

// surface holds the controls of the main window or a dialog. They sit on
// canvas, a plain box with no layout of its own that fills the client area.
type surface struct {
	host   walk.Form
	canvas *walk.Composite
	ctl    map[string]walk.Window
	at     map[string]rect // where each panel is, for its children
	on     map[string]func()
	fonts  [fontCount]*walk.Font
	scroll *scrollBox // the page's body, once made
}

func newSurface(host walk.Form) (*surface, error) {
	// walk needs a layout on the form. The canvas has none, so walk's
	// layout skips it and leaves its controls where apply puts them.
	box := walk.NewHBoxLayout()
	box.SetMargins(walk.Margins{})
	if err := host.SetLayout(box); err != nil {
		return nil, err
	}
	c, err := walk.NewComposite(host)
	if err != nil {
		return nil, err
	}
	c.SetBackground(brush(colorFace))
	s := &surface{host: host, canvas: c, ctl: map[string]walk.Window{}, at: map[string]rect{}, on: map[string]func(){}}
	for f, spec := range fontSpecs {
		style := walk.FontStyle(0)
		if spec.Bold {
			style = walk.FontBold
		}
		s.fonts[f], _ = walk.NewFont(spec.Face, spec.Points, style)
	}
	return s, nil
}

func (s *surface) dpi() int { return int(win.GetDpiForWindow(s.host.Handle())) }

// scale turns logical pixels into pixels at the window's DPI.
func (s *surface) scale(v int) int { return (v*s.dpi() + 48) / 96 }

// scrollTop scrolls the page's body back to the top, for a new page.
func (s *surface) scrollTop() {
	if s.scroll != nil {
		s.scroll.pos = 0
	}
}

// fit sizes the canvas to the client area.
func (s *surface) fit(client rect) {
	s.canvas.SetBoundsPixels(walk.Rectangle{Width: client.W, Height: client.H})
}

func (s *surface) attach(ev *walk.Event, id string) {
	ev.Attach(func() {
		if f := s.on[id]; f != nil {
			f()
		}
	})
}

func (s *surface) create(it item, parent walk.Container) walk.Window {
	var c walk.Window
	switch it.Kind {
	case kScroll:
		p, err := newScrollBox(s, parent)
		if err != nil {
			return nil
		}
		c = p
	case kPanel:
		p, err := walk.NewComposite(parent)
		if err != nil {
			return nil
		}
		p.SetBackground(brush(it.Color))
		c = p
	case kLabel:
		l, err := walk.NewLabel(parent)
		if err != nil {
			return nil
		}
		if it.Center {
			l.SetTextAlignment(walk.AlignCenter)
		}
		c = l
	case kWrap:
		l, err := walk.NewTextLabel(parent)
		if err != nil {
			return nil
		}
		c = l
	case kEdit, kPassword:
		e, err := walk.NewLineEdit(parent)
		if err != nil {
			return nil
		}
		e.SetPasswordMode(it.Kind == kPassword)
		c = e
	case kButton:
		b, err := walk.NewPushButton(parent)
		if err != nil {
			return nil
		}
		s.attach(b.Clicked(), it.ID)
		c = b
	case kCheck:
		b, err := walk.NewCheckBox(parent)
		if err != nil {
			return nil
		}
		s.attach(b.Clicked(), it.ID)
		c = b
	case kRadio:
		b, err := walk.NewRadioButton(parent)
		if err != nil {
			return nil
		}
		s.attach(b.Clicked(), it.ID)
		c = b
	case kCombo:
		cb, err := walk.NewDropDownBox(parent)
		if err != nil {
			return nil
		}
		s.attach(cb.CurrentIndexChanged(), it.ID)
		c = cb
	case kArea:
		t, err := walk.NewTextEdit(parent)
		if err != nil {
			return nil
		}
		t.SetReadOnly(true)
		c = t
	case kProgress:
		pb, err := walk.NewProgressBar(parent)
		if err != nil {
			return nil
		}
		pb.SetRange(0, 100)
		c = pb
	case kImage:
		iv, err := walk.NewImageView(parent)
		if err != nil {
			return nil
		}
		iv.SetBackground(brush(colorWhite))
		iv.SetMode(walk.ImageViewModeCorner)
		c = iv
	default:
		return nil
	}
	c.SetFont(s.fonts[it.Font])
	return c
}

func update(c walk.Window, it item) {
	type texter interface {
		Text() string
		SetText(string) error
	}
	switch c.(type) {
	case *walk.Label, *walk.TextLabel, *walk.PushButton, *walk.CheckBox, *walk.RadioButton:
		if t := c.(texter); t.Text() != it.Text {
			t.SetText(it.Text)
		}
	}
	switch v := c.(type) {
	case *walk.Label:
		v.SetTextColor(palette[it.Color])
	case *walk.TextLabel:
		v.SetTextColor(palette[it.Color])
	}
}

// apply creates the controls it hasn't yet, puts each where the layout
// says and hides every control the layout doesn't show. A control made
// for one parent (a list made on the canvas) is moved to the one the
// layout gives it.
func (s *surface) apply(items []placed) {
	seen := map[string]bool{}
	for _, p := range items {
		var parent walk.Container = s.canvas
		var origin rect
		if p.Parent != "" {
			if pc, ok := s.ctl[p.Parent].(*walk.Composite); ok {
				parent, origin = pc, s.at[p.Parent]
			}
		}
		c := s.ctl[p.ID]
		if c == nil {
			if c = s.create(p.item, parent); c == nil {
				continue
			}
			s.ctl[p.ID] = c
		}
		if wg, ok := c.(walk.Widget); ok && wg.Parent() != nil && wg.Parent().Handle() != parent.Handle() {
			wg.SetParent(parent)
		}
		if !p.shown() {
			continue
		}
		seen[p.ID] = true
		switch p.Kind {
		case kPanel:
			s.at[p.ID] = p.R
		case kScroll:
			// Its children are placed as if it weren't scrolled.
			pos := s.scroll.set(p.Extent, p.R.H, s.scale(20))
			s.at[p.ID] = rect{p.R.X, p.R.Y + pos, p.R.W, p.R.H}
		}
		update(c, p.item)
		c.SetBoundsPixels(walk.Rectangle{X: p.R.X - origin.X, Y: p.R.Y - origin.Y, Width: p.R.W, Height: p.R.H})
		if iv, ok := c.(*walk.ImageView); ok {
			if b := logoBitmap(p.R.W, p.R.H, s.dpi()); b != nil && iv.Image() != walk.Image(b) {
				iv.SetImage(b)
			}
		}
		show(c, true)
	}
	for id, c := range s.ctl {
		if !seen[id] {
			show(c, false)
		}
	}
}

// show sets a control's own WS_VISIBLE style. walk's SetVisible compares
// with IsWindowVisible, which is false for every control until the window
// is on screen, so before Show it would leave hidden controls showing.
func show(c walk.Window, on bool) {
	h := c.Handle()
	if (win.GetWindowLong(h, win.GWL_STYLE)&win.WS_VISIBLE != 0) == on {
		return
	}
	if on {
		win.ShowWindow(h, win.SW_SHOWNA)
	} else {
		win.ShowWindow(h, win.SW_HIDE)
	}
}

func (s *surface) cue(id, text string) {
	if e, ok := s.ctl[id].(*walk.LineEdit); ok {
		e.SetCueBanner(text)
	}
}

func (s *surface) text(id string) string {
	if e, ok := s.ctl[id].(*walk.LineEdit); ok {
		return e.Text()
	}
	return ""
}

func (s *surface) setText(id, text string) {
	switch c := s.ctl[id].(type) {
	case *walk.LineEdit:
		c.SetText(text)
	case *walk.TextEdit:
		c.SetText(text)
	}
}

// setChoices fills a drop-down list and selects choice i (-1: none).
func (s *surface) setChoices(id string, choices []string, i int) {
	if c, ok := s.ctl[id].(*walk.ComboBox); ok {
		c.SetModel(choices)
		c.SetCurrentIndex(i)
	}
}

// choice is the index of the selected choice, or -1.
func (s *surface) choice(id string) int {
	if c, ok := s.ctl[id].(*walk.ComboBox); ok {
		return c.CurrentIndex()
	}
	return -1
}

func (s *surface) checked(id string) bool {
	switch c := s.ctl[id].(type) {
	case *walk.CheckBox:
		return c.Checked()
	case *walk.RadioButton:
		return c.Checked()
	}
	return false
}

func (s *surface) setChecked(id string, on bool) {
	switch c := s.ctl[id].(type) {
	case *walk.CheckBox:
		c.SetChecked(on)
	case *walk.RadioButton:
		c.SetChecked(on)
	}
}

// setProgress sets a progress bar to percent, or makes it just move for -1.
func (s *surface) setProgress(id string, percent int) {
	pb, ok := s.ctl[id].(*walk.ProgressBar)
	if !ok {
		return
	}
	if percent < 0 {
		if !pb.MarqueeMode() {
			pb.SetMarqueeMode(true)
		}
		return
	}
	if pb.MarqueeMode() {
		pb.SetMarqueeMode(false)
	}
	pb.SetValue(percent)
}

func (s *surface) enable(id string, on bool) {
	if c := s.ctl[id]; c != nil {
		c.SetEnabled(on)
	}
}

func (s *surface) focus(id string) {
	if c, ok := s.ctl[id].(walk.Widget); ok {
		c.SetFocus()
	}
}

// ---------- dialogs ----------

type dialog struct {
	dlg  *walk.Dialog
	s    *surface
	spec dialogSpec
}

// newDialog makes a dialog the size its content needs, centred over the
// main window. Run it with d.dlg.Run().
func (w *window) newDialog(spec dialogSpec) (*dialog, error) {
	dlg, err := walk.NewDialogWithFixedSize(w.mw)
	if err != nil {
		return nil, err
	}
	dlg.SetTitle(spec.Title)
	s, err := newSurface(dlg)
	if err != nil {
		return nil, err
	}
	d := &dialog{dlg: dlg, s: s}
	d.relayout(spec)
	return d, nil
}

// relayout lays the dialog out again, for new text; it may grow.
func (d *dialog) relayout(spec dialogSpec) {
	d.spec = spec
	dpi := int(win.GetDpiForWindow(d.dlg.Owner().Handle()))
	client, items := layoutDialog(spec, dpi, measureAt(dpi))
	d.s.apply(items)
	ob, cb := d.dlg.BoundsPixels(), d.dlg.ClientBoundsPixels()
	outer := walk.Size{Width: client.W + ob.Width - cb.Width, Height: client.H + ob.Height - cb.Height}
	d.dlg.SetMinMaxSizePixels(outer, outer)
	if d.dlg.Visible() {
		b := d.dlg.BoundsPixels()
		d.dlg.SetBoundsPixels(walk.Rectangle{X: b.X, Y: b.Y, Width: outer.Width, Height: outer.Height})
	} else {
		d.dlg.SetSizePixels(outer)
	}
	d.s.fit(client)
	for id, c := range d.s.ctl {
		if b, ok := c.(*walk.PushButton); ok {
			switch {
			case strings.HasSuffix(id, ".ok") || id == "byHand.close":
				d.dlg.SetDefaultButton(b)
			}
			if strings.HasSuffix(id, ".cancel") || id == "byHand.close" {
				d.dlg.SetCancelButton(b)
			}
		}
	}
}

// ---------- the main window ----------

type window struct {
	app  *App
	opts options
	st   Status
	mw   *walk.MainWindow
	s    *surface
	tv   *walk.TableView
	bold *walk.Font

	model *listModel
	page  func() pageSpec

	view mainView

	// add bank
	bankMsg            string
	bankMsgColor       colorKind
	apiURL, connectURL string
	bankPortal         string // as typed, for < Back on the bank added page
	added              *Bank  // the bank the bank added page is about
	// banks is the directory's list of banks, once it has loaded for the page.
	banks    []directory.Bank
	bankOpen bool // Add a bank is showing; render clears it
	bankGen  int  // bumped each time the page opens; a late list is dropped
	filling  bool // Your bank is being filled in, not chosen

	// add application and renew
	appPage             appView
	days                int
	renewSlug, renewMsg string
	renewMsgColor       colorKind

	// upload
	keys    *Keys
	up      uploadView
	upBanks []string // bank codes, in the order of the Bank list
	upBank  string   // the bank chosen last, kept for the next upload
	// afterBank is the upload page that Add a bank… was opened from, to
	// return to once the bank is added or the page is left.
	afterBank *uploadReturn

	// programs
	progs   []directory.RapidClient
	prog    programsView
	progGen int // bumped when the page opens or closes; a late list is dropped

	// wiz is the first-run wizard (--wizard); nil otherwise.
	wiz *wizard
	// inst is the installer's window (--install) until it opens the main
	// page; nil otherwise.
	inst     *installer
	exitCode int
	saveDir  string // where downloads go

	busy        bool
	pendingSlug string // slug to fill in on the application page (--app)
}

type uploadReturn struct {
	keys *Keys
	step string
}

func runGUI(app *App, opts options) int {
	if _, err := walk.InitApp(); err != nil {
		return 1
	}
	w := &window{app: app, opts: opts, model: &listModel{}, days: defaultKeyDays}
	if err := w.create(); err != nil {
		walk.MsgBox(nil, "Rapid Bridge Setup", err.Error(), walk.MsgBoxIconError)
		return 1
	}
	w.start()
	code := walk.App().Run()
	if opts.install != "" {
		return w.exitCode
	}
	return code
}

func (w *window) create() error {
	mw, err := walk.NewMainWindow()
	if err != nil {
		return err
	}
	w.mw = mw
	mw.SetTitle("Rapid Bridge Setup")
	if icon, err := walk.NewIconFromResource("APP"); err == nil { // go-winres names the icon APP
		mw.SetIcon(icon)
	} else if icon, err := walk.NewIconFromResourceId(1); err == nil {
		mw.SetIcon(icon)
	}
	if tb := mw.ToolBar(); tb != nil {
		show(tb, false) // walk makes one; this window has none
	}
	if w.s, err = newSurface(mw); err != nil {
		return err
	}
	w.bold = w.s.fonts[fontBold]
	if err := w.createList(); err != nil {
		return err
	}
	w.handlers()

	// The usual size at this monitor's DPI, centred on its work area and
	// never larger than it. walk keeps the minimum in 96-DPI units.
	dpi := w.s.dpi()
	work := workArea(mw.Handle())
	b := windowBounds(dpi, work)
	mw.SetMinMaxSize(walk.Size{Width: min(minW, work.W*96/dpi), Height: min(minH, work.H*96/dpi)}, walk.Size{})
	mw.SetBoundsPixels(walk.Rectangle{X: b.X, Y: b.Y, Width: b.W, Height: b.H})
	mw.SizeChanged().Attach(w.relayout)
	return nil
}

func (w *window) createList() error {
	tv, err := walk.NewTableView(w.s.canvas)
	if err != nil {
		return err
	}
	w.tv = tv
	tv.SetFont(w.s.fonts[fontNormal])
	for _, title := range []string{"Name", "Keys valid until", "Key version", "Status"} {
		c := walk.NewTableViewColumn()
		c.SetTitle(title)
		tv.Columns().Add(c)
	}
	tv.SetLastColumnStretched(true)
	tv.SetCellStyler(w)
	if err := tv.SetModel(w.model); err != nil {
		return err
	}
	tv.CurrentIndexChanged().Attach(w.updateButtons)
	tv.ItemActivated().Attach(func() {
		if r := w.selected(); r != nil && r.app != nil {
			w.openUpload(r.app.Slug)
		}
	})
	w.s.ctl["main.list"] = tv
	return nil
}

func (w *window) handlers() {
	on := w.s.on
	on["main.advanced"] = w.openAdvanced
	on["main.stopAdvanced"] = w.openAdvanced
	on["main.close"] = func() { w.mw.Close() }
	on["main.start"] = w.startService
	on["main.upload"] = func() {
		if r := w.selected(); r != nil && r.app != nil {
			w.openUpload(r.app.Slug)
		}
	}
	on["main.renew"] = func() {
		if r := w.selected(); r != nil && r.app != nil {
			w.showRenew(r.app.Slug)
		}
	}
	on["main.addApp"] = func() { w.showApp() }
	on["main.addBank"] = func() { w.afterBank = nil; w.showBank("", "", "", "") }
	for _, p := range []string{"bank", "app", "renew"} {
		on[p+".back"] = w.showMain
		on[p+".cancel"] = w.showMain
	}
	// Opened by a program to renew (--renew): Cancel goes back to it.
	on["renew.cancel"] = func() {
		if w.opts.renew != "" {
			w.mw.Close()
			return
		}
		w.showMain()
	}
	on["bank.back"] = w.leaveBank
	on["bank.cancel"] = w.leaveBank
	on["bank.skip"] = func() { w.wizAfterBank(nil) }
	on["app.back"] = func() {
		if w.wiz != nil {
			w.wizShowBank()
			return
		}
		w.showMain()
	}
	on["app.cancel"] = func() {
		if w.wiz != nil {
			w.mw.Close()
			return
		}
		w.showMain()
	}
	w.wizHandlers()
	w.installHandlers()
	on["prog.browse"] = func() {
		if w.chooseSaveDir() {
			w.prog.SaveTo = w.saveDir
			w.relayout()
		}
	}
	on["bank.advanced"] = w.openBankAdvanced
	on["bank.next"] = w.addBank
	on["bank.pick"] = w.bankPicked
	on["bankDone.addApp"] = func() { w.upBank = w.added.Slug; w.showApp() }
	on["bankDone.back"] = func() { w.showBank(w.bankPortal, w.added.Slug, "", w.pendingSlug) }
	on["bankDone.finish"] = w.finish
	on["app.advanced"] = w.openDaysAdvanced
	on["app.next"] = w.addApp
	on["renew.advanced"] = w.openDaysAdvanced
	on["renew.next"] = w.renew
	on["upload.open"] = w.openLink
	on["upload.copy"] = w.copyLink
	on["upload.byHand"] = w.openKeysByHand
	on["upload.finish"] = func() {
		if w.wiz != nil {
			w.wizNextUpload()
			return
		}
		// Opened by a program for this page (--upload or --renew): back to it.
		if w.opts.upload != "" || w.opts.renew != "" {
			w.mw.Close()
			return
		}
		w.finish()
	}
	on["main.programs"] = w.showPrograms
	on["prog.back"] = func() { w.progGen++; w.showMain() }
	on["upload.bank"] = w.uploadBankChanged
	on["upload.addBank"] = func() {
		w.afterBank = &uploadReturn{keys: w.keys, step: w.up.Step}
		w.showBank("", "", "", "")
	}
}

// relayout places the current page in the window as it is now.
func (w *window) relayout() {
	if w.page == nil {
		return
	}
	cb := w.mw.ClientBoundsPixels()
	if cb.Width <= 0 || cb.Height <= 0 {
		return
	}
	dpi := w.s.dpi()
	client := rect{0, 0, cb.Width, cb.Height}
	w.s.fit(client)
	items := layoutPage(w.page(), dpi, client, measureAt(dpi))
	w.s.apply(items)
	w.sizeColumns(find(items, "main.list").R.W, dpi)
}

// sizeColumns shares the list's width between its columns (walk wants
// them in 96-DPI units).
func (w *window) sizeColumns(width, dpi int) {
	if width <= 0 {
		return
	}
	u := (width - 4) * 96 / dpi
	versions := w.app.sys.UserSetting(keyVersionsSetting) == "1"
	cols := w.tv.Columns()
	if versions {
		cols.At(0).SetWidth(u * 34 / 100)
		cols.At(1).SetWidth(u * 18 / 100)
		cols.At(2).SetWidth(u * 20 / 100)
	} else {
		cols.At(0).SetWidth(u * 42 / 100)
		cols.At(1).SetWidth(u * 20 / 100)
	}
	cols.At(2).SetVisible(versions)
}

func (w *window) render(page func() pageSpec) {
	w.page = page
	w.bankOpen = false
	w.s.scrollTop()
	w.relayout()
	if w.s.scroll != nil {
		w.s.scroll.onChanged = w.relayout
	}
}

func (w *window) start() {
	w.saveDir = w.defaultSaveDir()
	if w.opts.install != "" {
		w.startInstall()
		w.mw.Show()
		return
	}
	if w.opts.wizard {
		w.startWizard()
		w.mw.Show()
		return
	}
	w.showMain()
	w.mw.Show()
	switch {
	case w.opts.addBank:
		w.showBank(w.opts.portal, w.opts.bank, "", w.opts.app)
	case w.opts.upload != "":
		w.openUpload(w.opts.upload)
	case w.opts.renew != "":
		if w.st.app(w.opts.renew) == nil {
			walk.MsgBox(w.mw, "Renew keys", fmt.Sprintf("%s has no keys on this PC. Add it with Add an application.", w.opts.renew), walk.MsgBoxIconError)
			return
		}
		w.showRenew(w.opts.renew)
	}
}

// defaultSaveDir is the Documents folder the installer saves into, or the
// folder chosen last, or Documents.
func (w *window) defaultSaveDir() string {
	if w.opts.documents != "" {
		return w.opts.documents
	}
	if d := w.app.sys.UserSetting(saveDirSetting); d != "" {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d
		}
	}
	d, _ := w.app.sys.Documents()
	return d
}

// finish ends a task: back to the main page.
func (w *window) finish() { w.showMain() }

// ---------- programs ----------

// showPrograms opens the Programs page and loads the list.
func (w *window) showPrograms() {
	w.progGen++
	gen := w.progGen
	w.progs = nil
	w.prog = programsView{Msg: "Getting the list of Rapid clients…", MsgColor: colorGrey, SaveTo: w.saveDir}
	w.render(func() pageSpec { return programsPageSpec(w.prog) })
	go func() {
		list, err := w.app.RapidClients()
		w.mw.Synchronize(func() {
			if gen != w.progGen {
				return // the page was left
			}
			if err != nil {
				w.prog.Msg, w.prog.MsgColor = err.Error(), colorBad
				w.relayout()
				return
			}
			list = byPublisher(list)
			w.progs = list
			w.prog.Msg = ""
			if len(list) == 0 {
				w.prog.Msg, w.prog.MsgColor = "No Rapid clients are offered at the moment.", colorGrey
			}
			for i, a := range list {
				row := programRow{clientInfo: clientInfoOf(a), Unsupported: !a.Supported()}
				if row.Unsupported {
					row.State, row.StateColor = unsupportedText, colorGrey
				}
				w.prog.Rows = append(w.prog.Rows, row)
				w.s.on[fmt.Sprintf("prog.get.%d", i)] = func() { w.getProgram(i) }
				w.s.on[fmt.Sprintf("prog.info.%d", i)] = func() {
					if err := w.openInfo(a.InfoURL); err != nil {
						w.prog.Rows[i].State, w.prog.Rows[i].StateColor = err.Error(), colorBad
						w.relayout()
					}
				}
				w.s.on[fmt.Sprintf("prog.show.%d", i)] = func() {
					if err := w.app.sys.ShowInFolder(w.prog.Rows[i].Saved); err != nil {
						w.prog.Rows[i].State, w.prog.Rows[i].StateColor = err.Error(), colorBad
						w.relayout()
					}
				}
			}
			w.relayout()
		})
	}()
}

func (w *window) getProgram(i int) {
	if i >= len(w.progs) {
		return
	}
	a := w.progs[i]
	if !a.Supported() {
		w.prog.Rows[i].State, w.prog.Rows[i].StateColor = unsupportedText, colorBad
		w.relayout()
		return
	}
	var path string
	w.run(func(t string, c colorKind) { w.prog.Rows[i].State, w.prog.Rows[i].StateColor = t, c },
		fmt.Sprintf("Downloading %s and checking it…", a.Name),
		func() (err error) {
			path, err = w.app.DownloadTo(a, w.saveDir)
			return err
		},
		func(err error) {
			if err != nil {
				w.prog.Rows[i].State, w.prog.Rows[i].StateColor = err.Error(), colorBad
				return
			}
			w.prog.Rows[i].Saved = path
			state := "Saved to " + path + ". Open it from there."
			if a.Instructions != "" {
				state += "\n\n" + a.Instructions
			}
			w.prog.Rows[i].State, w.prog.Rows[i].StateColor = state, colorOK
		})
}

// ---------- main page ----------

func (w *window) showMain() {
	w.render(func() pageSpec { return mainPageSpec(w.view) })
	w.updateButtons()
	w.refresh()
}

// refresh reads the status in the background and fills the main page.
func (w *window) refresh() {
	go func() {
		st := w.app.Status()
		w.mw.Synchronize(func() { w.fill(st) })
	}()
}

func (w *window) fill(st Status) {
	w.st = st
	// The setup can change whether or not the service runs; it reads the
	// files again on every request.
	usable := st.Bridge.Installed && st.Problem == ""
	v := mainView{}
	switch {
	case !st.Bridge.Installed:
		v.Status, v.StatusColor = "Rapid Bridge is not installed on this PC.", colorBad
	case st.Bridge.State == "running":
		v.Status, v.StatusColor = "Rapid Bridge is running.", colorOK
	case st.Bridge.LastError == "":
		// Stopped normally: it starts when a program needs it.
		v.Status, v.StatusColor = "Rapid Bridge is stopped. Programs start it when they need it.", colorGrey
	default:
		v.Stopped = true
		v.StopReason = "Its log says: " + st.Bridge.LastError
		if strings.Contains(st.Bridge.LastError, "listen") {
			v.StopReason += " Choose another port in Advanced…"
		}
	}
	v.Problem = st.Problem
	v.Programs = w.app.DirectoryOffered()
	if usable && len(st.Banks) == 0 {
		v.Problem = noBanksYet
	}
	w.view = v

	cur := ""
	if r := w.selected(); r != nil {
		cur = r.key()
	}
	w.model.fill(st)
	idx := -1
	for i, r := range w.model.rows {
		if cur != "" && r.key() == cur {
			idx = i
		}
	}
	if idx < 0 {
		for i, r := range w.model.rows { // first application that needs something
			if r.app != nil && r.level != levelOK {
				idx = i
				break
			}
		}
	}
	if w.page != nil && w.page().Heading == "Banks and applications" {
		w.relayout()
	}
	w.tv.SetCurrentIndex(idx)
	w.updateButtons()
}

func (w *window) selected() *listRow {
	i := w.tv.CurrentIndex()
	if i < 0 || i >= len(w.model.rows) {
		return nil
	}
	return &w.model.rows[i]
}

func (w *window) updateButtons() {
	r := w.selected()
	usable := w.st.Bridge.Installed && w.st.Problem == ""
	isApp := r != nil && r.app != nil
	w.s.enable("main.upload", usable && isApp)
	w.s.enable("main.renew", usable && isApp)
	w.s.enable("main.addApp", usable)
	w.s.enable("main.addBank", usable)
}

func (w *window) StyleCell(s *walk.CellStyle) {
	if s.Row() < 0 || s.Row() >= len(w.model.rows) {
		return
	}
	r := w.model.rows[s.Row()]
	switch r.kind {
	case rowHeading:
		s.Font = w.bold
		if s.Col() == 0 {
			s.TextColor = palette[colorBlue]
		}
	case rowEmpty:
		s.TextColor = palette[colorGrey]
	case rowBank:
		if s.Col() == 3 {
			s.TextColor = palette[colorBad]
		}
	case rowApp:
		if s.Col() == 3 || (s.Col() == 1 && r.level != levelOK) {
			switch r.level {
			case levelOK:
				s.TextColor = palette[colorOK]
			case levelWarn:
				s.TextColor = palette[colorWarn]
			case levelBad:
				s.TextColor = palette[colorBad]
			}
		}
	}
}

func (w *window) startService() {
	w.run(func(t string, c colorKind) { w.view.Status, w.view.StatusColor = t, c }, "Starting Rapid Bridge…",
		func() error { return w.app.StartService() },
		func(err error) {
			if err != nil {
				walk.MsgBox(w.mw, "Start Rapid Bridge", err.Error(), walk.MsgBoxIconError)
			}
			w.refresh()
		})
}

// run does slow work off the window's thread. While it runs the buttons
// are disabled and set shows busyText on the page.
func (w *window) run(set func(string, colorKind), busyText string, work func() error, done func(error)) {
	if w.busy {
		return
	}
	w.busy = true
	if set != nil {
		set(busyText, colorGrey)
		w.relayout()
	}
	buttons := func(on bool) {
		for _, c := range w.s.ctl {
			if b, ok := c.(*walk.PushButton); ok {
				b.SetEnabled(on)
			}
		}
	}
	buttons(false)
	go func() {
		err := work()
		w.mw.Synchronize(func() {
			w.busy = false
			buttons(true)
			if set != nil {
				set("", colorText)
			}
			done(err)
			w.relayout()
			w.updateButtons()
		})
	}()
}

// ---------- add bank ----------

func (w *window) showBank(portal, code, message, app string) {
	w.apiURL, w.connectURL = "", ""
	w.bankMsg, w.bankMsgColor = message, colorBad
	w.banks = nil
	w.render(func() pageSpec { return bankPageSpec(w.bankMsg, w.bankMsgColor, w.bankNames(), w.wiz != nil) })
	w.bankOpen = true
	w.s.setText("bank.portal", portal)
	w.s.cue("bank.portal", "portal.bankabc.rapidlinks.io")
	w.s.setText("bank.code", code)
	w.pendingSlug = app
	w.s.focus("bank.portal")
	w.loadBanks()
}

// bankNames are the choices in Your bank, or nil without a list.
func (w *window) bankNames() []string {
	if len(w.banks) == 0 {
		return nil
	}
	names := make([]string, 0, len(w.banks)+1)
	for _, b := range w.banks {
		names = append(names, b.Name)
	}
	return append(names, bankOther)
}

// loadBanks reads the directory's banks in the background and, if there
// are any, adds Your bank to the page. Without them the page works as
// before.
func (w *window) loadBanks() {
	if !w.app.DirectoryOffered() {
		return
	}
	w.bankGen++
	gen := w.bankGen
	go func() {
		list, err := w.app.Banks()
		w.mw.Synchronize(func() {
			if gen != w.bankGen || !w.bankOpen || err != nil || len(list) == 0 {
				return
			}
			w.banks = list
			w.relayout()
			// A bank already filled in (--add-bank --bank) is chosen.
			pick := -1
			code := strings.TrimSpace(w.s.text("bank.code"))
			for i, b := range w.banks {
				if code != "" && strings.EqualFold(b.Code, code) {
					pick = i
				}
			}
			w.filling = true
			w.s.setChoices("bank.pick", w.bankNames(), pick)
			w.filling = false
			if strings.TrimSpace(w.s.text("bank.portal")) == "" && code == "" {
				w.s.focus("bank.pick")
			}
		})
	}()
}

// bankPicked fills in the chosen bank's address and code. Another bank
// empties them for typing.
func (w *window) bankPicked() {
	if w.filling {
		return
	}
	i := w.s.choice("bank.pick")
	switch {
	case i >= 0 && i < len(w.banks):
		w.s.setText("bank.portal", w.banks[i].Portal)
		w.s.setText("bank.code", w.banks[i].Code)
	case i == len(w.banks):
		w.s.setText("bank.portal", "")
		w.s.setText("bank.code", "")
		w.s.focus("bank.portal")
	}
}

// leaveBank is Back or Cancel on Add a bank: back to the upload page it was
// opened from, or to the main window.
func (w *window) leaveBank() {
	if w.wiz != nil {
		w.wizLeaveBank()
		return
	}
	r := w.afterBank
	w.afterBank = nil
	if r == nil {
		w.showMain()
		return
	}
	w.showUpload(r.keys, r.step)
}

func (w *window) addBank() {
	portal, code := w.s.text("bank.portal"), strings.TrimSpace(w.s.text("bank.code"))
	apiURL, connectURL := w.apiURL, w.connectURL
	if b := w.listedBank(portal, code); b != nil && apiURL == "" && connectURL == "" {
		// The directory knows the bank's addresses; Advanced still wins.
		apiURL, connectURL = b.RapidURL, b.RapidAPIURL
	}
	var bank *Bank
	var st Status
	w.run(func(t string, c colorKind) { w.bankMsg, w.bankMsgColor = t, c }, "Fetching the bank's keys from the portal…", func() (err error) {
		bank, err = w.app.AddBank(portal, code, apiURL, connectURL)
		if errors.Is(err, errAlreadyAdded) {
			err = nil // nothing to do; the next page says it is there
		}
		st = w.app.Status()
		return err
	}, func(err error) {
		if err != nil {
			w.bankMsg, w.bankMsgColor = err.Error(), colorBad
			return
		}
		w.bankPortal = portal
		if w.wiz != nil {
			w.st = st
			w.wizAfterBank(bank)
			return
		}
		if r := w.afterBank; r != nil {
			// Opened from an application's upload page: go back there,
			// with the new bank chosen.
			w.afterBank = nil
			w.st = st
			w.upBank = bank.Slug
			w.showUpload(r.keys, r.step)
			return
		}
		w.showBankDone(bank)
	})
}

// listedBank is the directory's bank with this portal and code, or nil
// when they were typed or changed after choosing.
func (w *window) listedBank(portal, code string) *directory.Bank {
	portal = strings.TrimSpace(portal)
	for i, b := range w.banks {
		if strings.EqualFold(b.Code, code) && strings.EqualFold(b.Portal, portal) {
			return &w.banks[i]
		}
	}
	return nil
}

func (w *window) showBankDone(b *Bank) {
	w.added = b
	w.render(func() pageSpec { return bankDonePageSpec(b.Slug, b.Portal) })
	w.s.focus("bankDone.addApp")
}

func (w *window) openBankAdvanced() {
	d, err := w.newDialog(bankAdvancedSpec())
	if err != nil {
		return
	}
	d.s.setText("bankAdv.api", w.apiURL)
	d.s.cue("bankAdv.api", "https://portal.bankabc.rapidlinks.io/api/v1")
	d.s.setText("bankAdv.connect", w.connectURL)
	d.s.cue("bankAdv.connect", "https://portal.bankabc.rapidlinks.io/connect")
	d.s.on["bankAdv.ok"] = func() { d.dlg.Accept() }
	d.s.on["bankAdv.cancel"] = func() { d.dlg.Cancel() }
	if d.dlg.Run() == walk.DlgCmdOK {
		w.apiURL, w.connectURL = strings.TrimSpace(d.s.text("bankAdv.api")), strings.TrimSpace(d.s.text("bankAdv.connect"))
	}
}

// ---------- add application and renew ----------

func (w *window) until() string {
	return w.app.now().AddDate(0, 0, w.days).Format(time.DateOnly)
}

// showApp opens Add an application.
func (w *window) showApp() {
	w.days = defaultKeyDays
	w.appPage = appView{}
	w.render(func() pageSpec { return appPageSpec(w.appPage) })
	w.s.setText("app.slug", w.pendingSlug)
	w.s.focus("app.slug")
}

func (w *window) addApp() {
	slug := strings.TrimSpace(w.s.text("app.slug"))
	var keys *Keys
	var st Status
	w.run(func(t string, c colorKind) { w.appPage.Msg, w.appPage.MsgColor = t, c }, "Making the keys…", func() (err error) {
		keys, err = w.app.AddApplication(slug, w.days)
		st = w.app.Status() // banks added since the list was read
		return err
	}, func(err error) {
		if err != nil {
			w.appPage.Msg, w.appPage.MsgColor = err.Error(), colorBad
			return
		}
		w.pendingSlug = ""
		w.st = st
		if w.wiz != nil {
			w.wiz.keys = append(w.wiz.keys, keys)
			w.wiz.apps = append(w.wiz.apps, keys.Slug)
			w.wizUploads()
			return
		}
		w.showUpload(keys, "Step 2 of 2")
	})
}

func (w *window) showRenew(slug string) {
	a := w.st.app(slug)
	if a == nil {
		return
	}
	w.renewSlug = slug
	w.days = defaultKeyDays
	w.renewMsg = ""
	current := a.ValidUntil
	w.render(func() pageSpec {
		return renewPageSpec(slug, current, w.until(), w.renewMsg, w.renewMsgColor)
	})
}

func (w *window) renew() {
	var keys *Keys
	var st Status
	w.run(func(t string, c colorKind) { w.renewMsg, w.renewMsgColor = t, c }, "Making the keys…", func() (err error) {
		keys, err = w.app.RenewKeys(w.renewSlug, w.days)
		st = w.app.Status() // banks added since the list was read
		return err
	}, func(err error) {
		if err != nil {
			w.renewMsg, w.renewMsgColor = err.Error(), colorBad
			return
		}
		w.st = st
		w.showUpload(keys, "Step 2 of 2")
	})
}

func (w *window) openDaysAdvanced() {
	d, err := w.newDialog(daysSpec())
	if err != nil {
		return
	}
	d.s.setText("days.value", strconv.Itoa(w.days))
	d.s.on["days.ok"] = func() {
		n, err := strconv.Atoi(strings.TrimSpace(d.s.text("days.value")))
		if err != nil || n < 1 || n > 365 {
			d.s.focus("days.value")
			return
		}
		w.days = n
		d.dlg.Accept()
	}
	d.s.on["days.cancel"] = func() { d.dlg.Cancel() }
	if d.dlg.Run() == walk.DlgCmdOK {
		w.relayout() // the date on the page
	}
}

// ---------- upload ----------

func (w *window) openUpload(slug string) {
	var keys *Keys
	var st Status
	w.run(nil, "", func() (err error) {
		keys, err = w.app.ShowKeys(slug)
		st = w.app.Status() // banks added since the list was read
		return err
	}, func(err error) {
		if err != nil {
			walk.MsgBox(w.mw, "Upload keys", err.Error(), walk.MsgBoxIconError)
			return
		}
		w.st = st
		w.showUpload(keys, "")
	})
}

// showUpload opens Upload keys. The bank is the one chosen last time, or
// the only one.
func (w *window) showUpload(k *Keys, step string) {
	w.keys = k
	fp, err := fingerprint(*k)
	if err != nil {
		fp = "unreadable"
	}
	w.up = uploadView{Slug: k.Slug, Step: step, Fingerprint: fp, Until: uploadDate(*k), MsgColor: colorGrey}
	if w.wiz != nil {
		w.up.Finish = "Next >"
	}
	w.upBanks = nil
	pick := -1
	for i, b := range w.st.Banks {
		w.upBanks = append(w.upBanks, b.Slug)
		w.up.Banks = append(w.up.Banks, fmt.Sprintf("%s (%s)", b.Slug, b.Portal))
		if b.Slug == w.upBank {
			pick = i
		}
	}
	if pick < 0 && len(w.upBanks) == 1 {
		pick = 0
	}
	w.render(func() pageSpec { return uploadPageSpec(w.up) })
	w.s.setChoices("upload.bank", w.up.Banks, pick)
	w.uploadBankChanged()
}

// uploadBankChanged points the links at the chosen bank.
func (w *window) uploadBankChanged() {
	i := w.s.choice("upload.bank")
	var b *Bank
	if i >= 0 && i < len(w.upBanks) {
		b = w.st.bank(w.upBanks[i])
		w.upBank = w.upBanks[i]
	}
	w.keys.setBank(b)
	_, linkErr := uploadLink(*w.keys)
	w.s.enable("upload.open", linkErr == nil)
	w.s.enable("upload.copy", linkErr == nil)
}

func (w *window) uploadMsg(text string, c colorKind) {
	w.up.Msg, w.up.MsgColor = text, c
	w.relayout()
}

func (w *window) openLink() {
	link, err := uploadLink(*w.keys)
	if err == nil {
		err = w.app.sys.Open(link)
	}
	if err != nil {
		w.uploadMsg(err.Error(), colorBad)
		return
	}
	w.uploadMsg("The upload page is open in your browser.", colorGrey)
}

func (w *window) copyLink() {
	link, err := uploadLink(*w.keys)
	if err == nil {
		err = walk.Clipboard().SetText(link)
	}
	if err != nil {
		w.uploadMsg(err.Error(), colorBad)
		return
	}
	w.uploadMsg("Link copied. Paste it into a browser on the computer you log in to the portal from.", colorGrey)
}

func (w *window) keysByHandDialog() (*dialog, error) {
	k := w.keys
	d, err := w.newDialog(keysByHandSpec(*k, ""))
	if err != nil {
		return nil, err
	}
	crlf := func(s string) string { return strings.ReplaceAll(strings.TrimSpace(s), "\n", "\r\n") }
	values := map[string]string{"byHand.version": k.KeyVersion, "byHand.ed": k.Ed25519, "byHand.rsa": k.RSA, "byHand.until": uploadDate(*k)}
	for id, v := range values {
		v := v
		d.s.setText(id, crlf(v))
		d.s.on[id+"Copy"] = func() { walk.Clipboard().SetText(v) }
	}
	d.s.on["byHand.save"] = func() {
		fd := walk.FileDialog{Title: "Save the keys", Filter: "Text file (*.txt)|*.txt", FilePath: keysFileName(*k)}
		ok, err := fd.ShowSave(d.dlg)
		if err != nil || !ok {
			return
		}
		path := fd.FilePath
		if filepath.Ext(path) == "" {
			path += ".txt"
		}
		saved := "Saved."
		if err := os.WriteFile(path, []byte(keysText(*k)), 0o644); err != nil {
			saved = "Not saved: " + err.Error()
		}
		d.relayout(keysByHandSpec(*k, saved))
	}
	d.s.on["byHand.close"] = func() { d.dlg.Accept() }
	return d, nil
}

func (w *window) openKeysByHand() {
	if d, err := w.keysByHandDialog(); err == nil {
		d.dlg.Run()
	}
}

// ---------- Advanced (port, proxy, details) ----------

func passwordHint(user string) string {
	if user != "" {
		return "Leave the password empty to keep the saved one."
	}
	return ""
}

func serviceText(state string) string {
	switch state {
	case "running":
		return "Running"
	case "starting":
		return "Starting"
	case "missing":
		return "Not installed"
	}
	return "Stopped"
}

func (w *window) advancedDialog() (*dialog, error) {
	st := w.st
	if !st.Bridge.Installed {
		st = w.app.Status()
	}
	pf := splitProxy(st.Bridge.Proxy)
	v := advancedView{
		PasswordHint: passwordHint(pf.User),
		Address:      st.Bridge.Address,
		Certificate:  "Trusted on this PC, valid until " + w.app.CertificateExpiry(st.Bridge.Home),
		Home:         st.Bridge.Home,
		Version:      w.app.version,
	}
	d, err := w.newDialog(advancedSpec(v))
	if err != nil {
		return nil, err
	}
	s := d.s
	s.setText("adv.host", pf.Host)
	s.setText("adv.port", pf.Port)
	s.setText("adv.user", pf.User)
	s.setText("adv.bridgePort", st.Bridge.Port)
	s.setChecked("adv.auth", pf.User != "")
	s.setChecked("adv.showVersions", w.app.sys.UserSetting(keyVersionsSetting) == "1")
	s.setChecked("adv.startWithWindows", st.Bridge.StartWithWindows)
	s.setChecked("adv.proxy", st.Bridge.Proxy != "")
	s.setChecked("adv.direct", st.Bridge.Proxy == "")
	enable := func() {
		on := s.checked("adv.proxy")
		for _, id := range []string{"adv.host", "adv.port", "adv.auth", "adv.hostLabel", "adv.portLabel"} {
			s.enable(id, on)
		}
		auth := on && s.checked("adv.auth")
		for _, id := range []string{"adv.user", "adv.password", "adv.userLabel", "adv.passwordLabel"} {
			s.enable(id, auth)
		}
	}
	enable()
	s.on["adv.direct"] = enable
	s.on["adv.proxy"] = enable
	s.on["adv.auth"] = enable
	msg := func(text string, c colorKind) {
		v.Msg, v.MsgColor = text, c
		d.relayout(advancedSpec(v))
	}
	s.on["adv.log"] = func() {
		if err := w.app.OpenLog(); err != nil {
			msg(err.Error(), colorBad)
		}
	}
	s.on["adv.cancel"] = func() { d.dlg.Cancel() }
	s.on["adv.ok"] = func() { w.applyAdvanced(d, st, msg) }
	return d, nil
}

func (w *window) openAdvanced() {
	d, err := w.advancedDialog()
	if err != nil {
		walk.MsgBox(w.mw, "Advanced", err.Error(), walk.MsgBoxIconError)
		return
	}
	d.dlg.Run()
	w.refresh()
}

func (w *window) applyAdvanced(d *dialog, st Status, msg func(string, colorKind)) {
	s := d.s
	if s.checked("adv.showVersions") {
		w.app.sys.SetUserSetting(keyVersionsSetting, "1")
	} else {
		w.app.sys.SetUserSetting(keyVersionsSetting, "0")
	}
	port, err := parsePort(s.text("adv.bridgePort"))
	if err != nil {
		msg(err.Error(), colorBad)
		return
	}
	proxy := ""
	f := proxyFields{}
	if s.checked("adv.proxy") {
		f = proxyFields{Host: s.text("adv.host"), Port: s.text("adv.port")}
		if s.checked("adv.auth") {
			f.User, f.Password = s.text("adv.user"), s.text("adv.password")
		}
		if proxy, err = proxyURL(f); err != nil {
			msg(err.Error(), colorBad)
			return
		}
	}
	unchanged := strconv.Itoa(port) == st.Bridge.Port && f.Password == "" &&
		((proxy == "" && st.Bridge.Proxy == "") || (proxy != "" && proxySame(proxy, st.Bridge.Proxy)))
	start := s.checked("adv.startWithWindows")
	startChanged := start != st.Bridge.StartWithWindows
	if unchanged && !startChanged {
		d.dlg.Accept()
		return
	}
	s.enable("adv.ok", false)
	s.enable("adv.cancel", false)
	if unchanged {
		msg("Changing how Rapid Bridge starts…", colorGrey)
	} else {
		msg("Changing the settings and restarting Rapid Bridge…", colorGrey)
	}
	go func() {
		var err error
		if !unchanged {
			err = w.app.Configure(port, proxy)
		}
		if err == nil && startChanged {
			err = w.app.SetStartWithWindows(start)
		}
		w.mw.Synchronize(func() {
			s.enable("adv.ok", true)
			s.enable("adv.cancel", true)
			if err != nil {
				msg(err.Error(), colorBad)
				return
			}
			d.dlg.Accept()
		})
	}()
}

// proxySame compares a proxy typed in Advanced with the saved one (which
// has no password).
func proxySame(typed, saved string) bool {
	a, b := splitProxy(typed), splitProxy(saved)
	return strings.EqualFold(a.Host, b.Host) && a.Port == b.Port && a.User == b.User
}

// ---------- list ----------

const (
	rowHeading = iota
	rowBank
	rowApp
	rowEmpty
)

type listRow struct {
	kind  int
	bank  string
	app   *Application
	cells [4]string
	level int
}

func (r listRow) key() string {
	if r.app != nil {
		return "a:" + r.app.Slug
	}
	return "b:" + r.bank
}

type listModel struct {
	walk.TableModelBase
	rows []listRow
}

func (m *listModel) RowCount() int { return len(m.rows) }

func (m *listModel) Value(row, col int) interface{} {
	if row < 0 || row >= len(m.rows) || col < 0 || col > 3 {
		return ""
	}
	return m.rows[row].cells[col]
}

func (m *listModel) fill(st Status) {
	m.rows = m.rows[:0]
	m.rows = append(m.rows, listRow{kind: rowHeading, cells: [4]string{"Banks", "", "", ""}})
	if len(st.Banks) == 0 {
		m.rows = append(m.rows, listRow{kind: rowEmpty, cells: [4]string{"      No bank yet", "", "", "Add bank…"}})
	}
	for i := range st.Banks {
		b := &st.Banks[i]
		name := "      " + b.Slug
		if b.Portal != "" {
			name += "    " + b.Portal
		}
		status := ""
		if !b.HasKeys {
			status = "The bank's keys are missing: add the bank again"
		}
		m.rows = append(m.rows, listRow{kind: rowBank, bank: b.Slug, cells: [4]string{name, "", "", status}})
	}
	m.rows = append(m.rows, listRow{kind: rowHeading, cells: [4]string{"Applications", "", "", ""}})
	if len(st.Apps) == 0 {
		m.rows = append(m.rows, listRow{kind: rowEmpty, cells: [4]string{"      No application yet", "", "", "Add application…"}})
	}
	for i := range st.Apps {
		a := &st.Apps[i]
		text, level := appStatus(*a)
		until := a.ValidUntil
		if until == "" {
			until = "—"
		}
		m.rows = append(m.rows, listRow{kind: rowApp, app: a, level: level,
			cells: [4]string{"      " + a.Slug, until, a.KeyVersion, text}})
	}
	m.PublishRowsReset()
}
