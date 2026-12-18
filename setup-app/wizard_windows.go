//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tailscale/walk"

	"rapid-bridge/pkg/directory"
	"rapid-bridge/pkg/handoff"
)

// wizard is the first-run flow (--wizard), opened after a new install:
//
//  1. What will use Rapid Bridge? The programs in the Rapid directory, and
//     "Another program" for one that isn't listed.
//  2. Add a bank, which may be skipped.
//  3. Keys for each chosen program: a listed program's client ID is its
//     application slug, so nothing is typed; Another program asks for its
//     slug on the usual Add an application page.
//  4. Upload keys, once per program, unless there is no bank.
//  5. What happens next, with the chosen programs downloaded and checked.
//     Without --handoff, Setup saves them in the folder chosen on the first
//     page. With --handoff they wait in a folder only administrators can
//     write to, and once Setup closes the installer, running as the person
//     signed in, saves them there and opens the ones ticked (package
//     handoff).
type wizard struct {
	loaded, loading bool
	list            []directory.RapidClient // the directory's Rapid clients
	view            wizProgramsView
	picked          map[string]bool // ids of the ticked Rapid clients
	another         bool
	chosen          []directory.RapidClient // ticked and supported, in list order

	bank  *Bank    // added in the wizard; nil when skipped
	keys  []*Keys  // one per program, chosen ones first
	apps  []string // applications added as Another program
	upIdx int      // the upload page showing

	done        wizDoneView
	downloading bool
	folder      string         // with --handoff: where the downloads wait
	files       []handoff.File // with --handoff: the downloads, by done row
	handed      bool           // the handoff is written
}

func (w *window) wizHandlers() {
	on := w.s.on
	on["wiz.next"] = w.wizNext
	on["wiz.cancel"] = func() { w.mw.Close() }
	on["done.finish"] = func() {
		if w.wiz != nil && w.wiz.downloading {
			return
		}
		w.mw.Close() // the Closing handler hands over or opens the files
	}
	on["wiz.browse"] = func() {
		if w.chooseSaveDir() && w.wiz != nil {
			w.wiz.view.SaveTo = w.saveDir
			w.relayout()
		}
	}
	// wiz.pick.N and wiz.info.N are set when the list arrives.
	cancel := on["bank.cancel"]
	on["bank.cancel"] = func() {
		if w.wiz != nil {
			w.mw.Close()
			return
		}
		cancel()
	}
}

func (w *window) startWizard() {
	w.wiz = &wizard{picked: map[string]bool{}}
	if w.inst != nil {
		w.wiz.view.Installed = fmt.Sprintf("Rapid Bridge %s is installed.", w.app.version)
	}
	w.wizShowPrograms()
}

// ---------- 1. programs ----------

func (w *window) wizShowPrograms() {
	z := w.wiz
	w.render(func() pageSpec { return wizProgramsPageSpec(z.view) })
	w.wizSetChecks()
	if z.loaded || z.loading {
		return
	}
	if !w.app.DirectoryOffered() {
		z.loaded = true
		w.wizListLoaded(nil, nil)
		return
	}
	z.loading = true
	z.view.Msg, z.view.MsgColor = "Getting the list of programs…", colorGrey
	w.relayout()
	go func() {
		list, err := w.app.RapidClients()
		w.mw.Synchronize(func() {
			z.loading, z.loaded = false, true
			w.wizListLoaded(list, err)
		})
	}()
}

// wizListLoaded fills in the programs. The installer's APP is ticked when
// it is a listed program's client ID, and is otherwise the slug filled in
// for Another program.
func (w *window) wizListLoaded(list []directory.RapidClient, err error) {
	z := w.wiz
	list = byPublisher(list)
	z.list = list
	z.view = wizProgramsView{Installed: z.view.Installed, SaveTo: w.saveDir}
	for i, rc := range list {
		z.view.Rows = append(z.view.Rows, wizProgramRow{clientInfo: clientInfoOf(rc), Unsupported: !rc.Supported()})
		w.s.on[fmt.Sprintf("wiz.pick.%d", i)] = func() {
			z.picked[rc.ID] = w.s.checked(fmt.Sprintf("wiz.pick.%d", i))
			z.view.Rows[i].Picked = z.picked[rc.ID]
			w.relayout()
		}
		w.s.on[fmt.Sprintf("wiz.info.%d", i)] = func() {
			if err := w.openInfo(rc.InfoURL); err != nil {
				z.view.Msg, z.view.MsgColor = err.Error(), colorBad
				w.relayout()
			}
		}
	}
	switch {
	case err != nil:
		z.view.Msg, z.view.MsgColor = firstParagraph(err.Error())+" You can still set up a program yourself below.", colorBad
		z.another = true
	case len(list) == 0:
		z.another = true
	}
	if app := strings.TrimSpace(w.opts.app); app != "" {
		listed := false
		for i, rc := range list {
			if rc.Supported() && (strings.EqualFold(rc.ClientID, app) || rc.ID == app) {
				z.picked[rc.ID], listed = true, true
				z.view.Rows[i].Picked = true
			}
		}
		if !listed {
			z.another, w.pendingSlug = true, app
		}
	}
	if w.page != nil && w.page().Heading == "What will use Rapid Bridge?" {
		w.relayout()
		w.wizSetChecks()
	}
}

func (w *window) wizSetChecks() {
	z := w.wiz
	for i, rc := range z.list {
		if rc.Supported() {
			w.s.setChecked(fmt.Sprintf("wiz.pick.%d", i), z.picked[rc.ID])
		}
	}
	w.s.setChecked("wiz.another", z.another)
}

func (w *window) wizNext() {
	z := w.wiz
	if z.loading {
		return
	}
	z.chosen = nil
	for i, rc := range z.list {
		if !rc.Supported() {
			continue
		}
		z.picked[rc.ID] = w.s.checked(fmt.Sprintf("wiz.pick.%d", i))
		if z.picked[rc.ID] {
			z.chosen = append(z.chosen, rc)
		}
	}
	z.another = w.s.checked("wiz.another")
	// Nothing ticked is fine: the bank comes next, and programs can be
	// added later from Setup.
	if z.view.MsgColor == colorBad && z.list != nil {
		z.view.Msg = ""
	}
	w.wizShowBank()
}

// ---------- 2. bank ----------

func (w *window) wizShowBank() {
	portal, code := w.opts.portal, w.opts.bank
	if b := w.wiz.bank; b != nil {
		portal, code = b.Portal, b.Slug
	}
	w.showBank(portal, code, "", w.pendingSlug)
}

// wizLeaveBank is Back on Add a bank.
func (w *window) wizLeaveBank() { w.wizShowPrograms() }

// wizAfterBank follows Add a bank: b is the bank added, or nil for Skip.
// It makes the keys of the chosen programs, then asks for Another
// program's slug or goes on to the uploads.
func (w *window) wizAfterBank(b *Bank) {
	z := w.wiz
	if z == nil {
		return
	}
	z.bank = b
	var keys []*Keys
	var st Status
	w.run(func(t string, c colorKind) { w.bankMsg, w.bankMsgColor = t, c }, "Making the keys…", func() error {
		for _, rc := range z.chosen {
			k, err := w.app.KeysFor(rc.ClientID)
			if err != nil {
				return fmt.Errorf("The keys for %s could not be made. %w", rc.Name, err)
			}
			keys = append(keys, k)
		}
		st = w.app.Status()
		return nil
	}, func(err error) {
		if err != nil {
			w.bankMsg, w.bankMsgColor = err.Error(), colorBad
			return
		}
		z.keys, z.apps = keys, nil
		w.st = st
		if z.another {
			w.showApp()
			return
		}
		w.wizUploads()
	})
}

// ---------- 4. uploads ----------

func (w *window) wizUploads() {
	z := w.wiz
	z.upIdx = 0
	if len(z.keys) == 0 || len(w.st.Banks) == 0 {
		w.wizDone()
		return
	}
	if z.bank != nil {
		w.upBank = z.bank.Slug
	}
	w.wizShowUpload()
}

func (w *window) wizShowUpload() {
	z := w.wiz
	step := ""
	if len(z.keys) > 1 {
		step = fmt.Sprintf("Program %d of %d", z.upIdx+1, len(z.keys))
	}
	w.showUpload(z.keys[z.upIdx], step)
}

func (w *window) wizNextUpload() {
	z := w.wiz
	z.upIdx++
	if z.upIdx < len(z.keys) {
		w.wizShowUpload()
		return
	}
	w.wizDone()
}

// ---------- 5. done ----------

func (w *window) wizDone() {
	z := w.wiz
	z.done = wizDoneView{Bank: w.wizBankSentence(), Apps: z.apps, Reboot: w.inst != nil && w.inst.view.Reboot}
	for _, rc := range z.chosen {
		z.done.Rows = append(z.done.Rows, wizDoneRow{Name: rc.Name, Instructions: rc.Instructions, StateColor: colorText})
	}
	w.render(func() pageSpec { return wizDonePageSpec(z.done) })
	w.wizDownload()
}

// wizDownload downloads and checks the chosen programs one after another:
// into the chosen folder, or with --handoff into a folder of their own for
// the installer.
func (w *window) wizDownload() {
	z := w.wiz
	if len(z.chosen) == 0 {
		return
	}
	handing := w.opts.handoff != ""
	z.files = make([]handoff.File, len(z.chosen))
	for i := range z.done.Rows {
		z.done.Rows[i].State, z.done.Rows[i].StateColor = "Waiting to download…", colorGrey
		w.s.on[fmt.Sprintf("done.show.%d", i)] = func() {
			if err := w.app.sys.ShowInFolder(z.done.Rows[i].Saved); err != nil {
				z.done.Rows[i].State, z.done.Rows[i].StateColor = err.Error(), colorBad
				w.relayout()
			}
		}
	}
	z.downloading = true
	w.s.enable("done.finish", false)
	w.relayout()
	saveTo := w.saveDir
	go func() {
		dir := saveTo
		var folderErr error
		if handing {
			dir, folderErr = w.app.sys.MakeDownloadFolder()
		}
		for i, rc := range z.chosen {
			var path string
			err := folderErr
			if err == nil {
				w.mw.Synchronize(func() {
					z.done.Rows[i].State, z.done.Rows[i].StateColor = "Downloading and checking it…", colorGrey
					w.relayout()
				})
				path, err = w.app.DownloadTo(rc, dir)
			}
			w.mw.Synchronize(func() {
				r := &z.done.Rows[i]
				switch {
				case err != nil:
					r.State, r.StateColor = firstParagraph(err.Error())+" Try again later from Rapid clients… in Rapid Bridge Setup.", colorBad
				case handing:
					z.folder = dir
					z.files[i] = handoff.File{Name: rc.Name, FileName: filepath.Base(path), Size: rc.Download.Size, SHA256: rc.Download.SHA256}
					r.Ready = true
					r.State, r.StateColor = "Downloaded and checked. It is saved as "+directory.FreeName(saveTo, filepath.Base(path))+" when you click Finish.", colorOK
				default:
					r.Ready, r.Saved = true, path
					r.State, r.StateColor = "Downloaded, checked and saved as "+path+".", colorOK
				}
				w.relayout()
				if r.Ready {
					w.s.setChecked(fmt.Sprintf("done.open.%d", i), true)
				}
			})
		}
		w.mw.Synchronize(func() {
			z.downloading = false
			w.s.enable("done.finish", true)
		})
	}()
}

// wizHandOver runs as the window closes: with --handoff it leaves the
// downloads for the installer, and otherwise opens the ones ticked.
func (w *window) wizHandOver() {
	z := w.wiz
	if z == nil || z.handed || len(z.done.Rows) == 0 || z.downloading {
		return
	}
	z.handed = true
	if w.opts.handoff == "" {
		for i, r := range z.done.Rows {
			if r.Ready && r.Saved != "" && w.s.checked(fmt.Sprintf("done.open.%d", i)) {
				w.app.sys.OpenAsUser(r.Saved)
			}
		}
		return
	}
	h := &handoff.Handoff{Nonce: w.opts.handoff, Folder: z.folder}
	if w.saveDir != w.opts.documents {
		h.SaveTo = w.saveDir
	}
	for i, r := range z.done.Rows {
		if !r.Ready {
			continue
		}
		f := z.files[i]
		f.Open = w.s.checked(fmt.Sprintf("done.open.%d", i))
		h.Files = append(h.Files, f)
	}
	if len(h.Files) == 0 {
		return
	}
	if err := w.app.Handoff(h); err != nil {
		walk.MsgBox(w.mw, "Rapid Bridge Setup", "The downloads could not be passed on to be saved: "+err.Error()+"\n\nDownload them again from Start > Rapid Bridge Setup > Rapid clients….", walk.MsgBoxIconError)
	}
}

// openInfo opens a Rapid client's page in the browser, through Explorer so
// the browser doesn't run with Setup's administrator rights.
func (w *window) openInfo(u string) error {
	if !infoURLOK(u) {
		return fmt.Errorf("The page about this program can't be opened.")
	}
	if err := w.app.sys.OpenAsUser(u); err != nil {
		return fmt.Errorf("The browser could not be opened. %v", err)
	}
	return nil
}

// chooseSaveDir asks for the folder downloads go into.
func (w *window) chooseSaveDir() bool {
	dlg := walk.FileDialog{Title: "Save downloads in", FilePath: w.saveDir, InitialDirPath: w.saveDir}
	ok, err := dlg.ShowBrowseFolder(w.mw)
	if err != nil || !ok || dlg.FilePath == "" {
		return false
	}
	w.saveDir = dlg.FilePath
	if w.opts.handoff == "" {
		w.app.sys.SetUserSetting(saveDirSetting, w.saveDir)
	}
	return true
}

func (w *window) wizBankSentence() string {
	z := w.wiz
	if b := z.bank; b != nil {
		return fmt.Sprintf("Rapid Bridge can reach %s at %s. Programs work there once their keys are uploaded.", b.Slug, b.Portal)
	}
	if len(w.st.Banks) > 0 {
		names := make([]string, len(w.st.Banks))
		for i, b := range w.st.Banks {
			names[i] = b.Slug
		}
		return "No bank was added now. Rapid Bridge already reaches " + strings.Join(names, ", ") + "."
	}
	return "No bank yet. When you have its Rapid portal address and bank code, add it in Rapid Bridge Setup, then upload each program's keys there."
}
