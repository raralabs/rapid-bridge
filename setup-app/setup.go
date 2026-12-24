package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Installing, the first steps after it, and uninstalling: the parts of the
// window (desk.go) that change whether Rapid Bridge is on this PC at all.
//
// The installer's .exe starts this program with --install, as the person
// signed in, with the MSI next to it. Install asks Windows for permission,
// and the helper installs the MSI. After a new install the window goes on to
// the banks, an application and its keys, with the same helper.
//
// To uninstall, the window carries on from a copy of itself in a temporary
// folder, because Windows can't delete a program that is running.

// progressFunc is told how far an install or uninstall is: 0 to 100, or -1
// when that can't be said. It returns false to stop it and undo it.
type progressFunc func(pct int, action string) bool

type msiRequest struct {
	Path   string            `json:"path,omitempty"`
	SHA256 string            `json:"sha256,omitempty"` // of the MSI the window was started with
	Props  map[string]string `json:"props,omitempty"`
	Log    string            `json:"log,omitempty"` // "" for the usual place
}

// msiResult is how Windows Installer ended.
type msiResult struct {
	Code    uint32 `json:"code"`
	Problem string `json:"problem,omitempty"` // Windows Installer's own words
	Log     string `json:"log,omitempty"`
}

// Windows Installer's results the window acts on.
const (
	msiCancelled   = 1602
	msiNeedsReboot = 3010
)

func (r msiResult) ok() bool { return r.Code == 0 || r.Code == msiNeedsReboot }

// msiPropertyNames are the settings the window may give the MSI.
var msiPropertyNames = map[string]bool{"PORT": true, "PROXY_MODE": true, "PROXY_URL": true, "START_WITH_WINDOWS": true}

// The window's modes besides its usual one.
const (
	modeNew       = "new"    // nothing is installed
	modeUpdate    = "update" // an older version is
	modeSame      = "same"   // this version is
	modeNewer     = "newer"  // a newer version is
	modeGuide     = "guide"  // installed just now by the .msi's own screens (--wizard)
	modeUninstall = "uninstall"
)

// viewSetup is what the page shows of it. nil in the usual window.
type viewSetup struct {
	Mode string `json:"mode"`
	Old  string `json:"old,omitempty"` // the installed version
	New  string `json:"new,omitempty"` // this installer's
	// Start is whether Start with Windows is ticked, and Port and Proxy
	// what Connection settings has, before the person changes anything.
	Start bool   `json:"start"`
	Port  string `json:"port,omitempty"`
	Proxy string `json:"proxy,omitempty"`
	// Go, Keep and Files are the choices made on the uninstall page before
	// the window moved to its temporary copy: that one starts at once.
	Go    bool     `json:"go,omitempty"`
	Keep  bool     `json:"keep,omitempty"`
	Files []string `json:"files,omitempty"`
}

func setupMode(o options, installed, version string) *viewSetup {
	switch {
	case o.uninstall:
		return &viewSetup{Mode: modeUninstall, Go: o.choice != "", Keep: o.choice == "keep", Files: splitList(o.files)}
	case o.wizard:
		return &viewSetup{Mode: modeGuide}
	case o.install == "":
		return nil
	}
	s := &viewSetup{Old: installed, New: version, Port: "18443"}
	switch c := compareVersions(installed, version); {
	case installed == "":
		s.Mode = modeNew
	case c < 0:
		s.Mode = modeUpdate
	case c == 0:
		s.Mode = modeSame
	default:
		s.Mode = modeNewer
	}
	s.Start = o.props["START_WITH_WINDOWS"] == "1"
	if p := strings.TrimSpace(o.props["PORT"]); p != "" {
		s.Port = p
	}
	s.Proxy = strings.TrimSpace(o.props["PROXY_URL"])
	return s
}

func splitList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// useOptions gives the window its setup mode. Call it before the page asks
// for anything.
func (d *desk) useOptions(o options) {
	d.opts = o
	d.setupView = setupMode(o, d.sys.InstalledVersion(), d.version)
	if d.setupView == nil {
		return
	}
	switch d.setupView.Mode {
	case modeNew, modeUpdate:
		d.exit = msiCancelled // until it is installed
	}
}

// installProgress is what the page asks for while Windows Installer works.
type installProgress struct {
	Pct       int    `json:"pct"`
	Action    string `json:"action"`
	Stopping  bool   `json:"stopping"`  // Cancel was clicked
	Permitted bool   `json:"permitted"` // Windows has the person's permission
}

func (d *desk) onProgress(pct int, action string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prog.Permitted = true
	if pct != d.prog.Pct || action != "" {
		d.prog.Pct, d.prog.Action = pct, action
	}
	return !d.prog.Stopping
}

// working is whether Windows Installer is busy: the window stays open.
func (d *desk) working() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.installing && d.prog.Permitted
}

func (d *desk) exitCode() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.exit
}

func (d *desk) begin() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.installing {
		return errors.New("Rapid Bridge is already busy with this.")
	}
	d.installing, d.prog = true, installProgress{Pct: -1}
	return nil
}

func (d *desk) end() {
	d.mu.Lock()
	d.installing = false
	d.mu.Unlock()
}

// setupResult is how an install or uninstall ended. State is the PC
// afterwards.
type setupResult struct {
	OK        bool       `json:"ok"`
	Cancelled bool       `json:"cancelled,omitempty"`
	Reboot    bool       `json:"reboot,omitempty"`
	Problem   string     `json:"problem,omitempty"`
	Log       bool       `json:"log,omitempty"`
	State     *viewState `json:"state,omitempty"`

	// after an uninstall
	Closing bool     `json:"closing,omitempty"` // the temporary copy carries on
	Moved   int      `json:"moved,omitempty"`   // files in the Recycle Bin
	Stuck   []string `json:"stuck,omitempty"`   // files that could not be moved
	Left    string   `json:"left,omitempty"`    // the bridge's folder, when it could not be deleted
}

type installChoice struct {
	Start bool
	Port  string
	Proxy proxyFields
	UseIt bool // the proxy
}

func (d *desk) install(c installChoice) (any, error) {
	if d.setupView == nil || d.opts.install == "" || d.setupView.Mode == modeNewer {
		return nil, errors.New("There is nothing to install here.")
	}
	props := map[string]string{}
	for k, v := range d.opts.props {
		if msiPropertyNames[k] {
			props[k] = strings.TrimSpace(v)
		}
	}
	if _, given := props["PROXY_URL"]; given {
		props["PROXY_MODE"] = "direct"
		if props["PROXY_URL"] != "" {
			props["PROXY_MODE"] = "proxy"
		}
	}
	// An update, or installing again, keeps what is set. Settings can
	// change it afterwards.
	if d.setupView.Mode == modeNew {
		port, err := parsePort(c.Port)
		if err != nil {
			return nil, err
		}
		if !portFree(port) {
			return nil, fmt.Errorf("Another program on this PC uses port %d. Choose another under Connection settings, for example %s.", port, freePort())
		}
		props["PORT"], props["PROXY_MODE"], props["PROXY_URL"] = strconv.Itoa(port), "direct", ""
		if c.UseIt {
			p, err := proxyURL(c.Proxy)
			if err != nil {
				return nil, err
			}
			props["PROXY_MODE"], props["PROXY_URL"] = "proxy", p
		}
		props["START_WITH_WINDOWS"] = "0"
		if c.Start {
			props["START_WITH_WINDOWS"] = "1"
		}
	}
	if err := d.begin(); err != nil {
		return nil, err
	}
	defer d.end()
	res, err := d.sys.Elevated(opInstall, opArgs{MSI: &msiRequest{Path: d.opts.install, SHA256: d.opts.sha256, Props: props, Log: d.opts.log}}, d.onProgress)
	if errors.Is(err, errRefused) {
		return nil, err
	}
	out := setupResult{}
	var r msiResult
	if res.MSI != nil {
		r = *res.MSI
	}
	switch {
	case err != nil:
		r.Code, out.Problem = 1603, err.Error()
	case r.ok():
		out.OK, out.Reboot = true, r.Code == msiNeedsReboot
	case r.Code == msiCancelled:
		out.Cancelled = true
	default:
		if out.Problem = r.Problem; out.Problem == "" {
			out.Problem = fmt.Sprintf("Windows Installer stopped with error %d.", r.Code)
		}
	}
	out.Log = r.Log != "" && !out.OK
	d.mu.Lock()
	d.exit = int(r.Code)
	d.proxy, d.catTried = nil, time.Time{} // the way to the internet may be another now
	d.mu.Unlock()
	if out.OK {
		if inst, err := d.sys.Install(); err == nil && len(res.Report) > 0 {
			d.mu.Lock()
			d.report = nil // it may have a new certificate
			d.keepReport(inst.Home, res.Report, time.Time{})
			d.mu.Unlock()
		}
	}
	if !out.OK {
		d.iconBack()
	}
	v := d.state()
	out.State = &v
	return out, nil
}

// uninstall removes Rapid Bridge. files are the applications whose
// downloaded files go to the Recycle Bin.
func (d *desk) uninstall(keep bool, files []string) (any, error) {
	if _, err := d.sys.Install(); err != nil && d.sys.InstalledVersion() == "" {
		return nil, errors.New("Rapid Bridge is not installed on this PC.")
	}
	choice := "all"
	if keep {
		choice = "keep"
	}
	args := []string{"--uninstall", "--choice", choice}
	var clean []string
	for _, s := range files {
		if validSlug(s) {
			clean = append(clean, s)
		}
	}
	if len(clean) > 0 {
		args = append(args, "--files", strings.Join(clean, ","))
	}
	moved, err := d.sys.MoveOut(args)
	if err != nil {
		return nil, fmt.Errorf("Rapid Bridge could not be uninstalled from here.\n\nTechnical detail: %v", err)
	}
	if moved {
		return setupResult{Closing: true}, nil
	}

	// The names of the files come from the catalog, which goes too.
	var paths []string
	for _, slug := range clean {
		d.mu.Lock()
		c := d.cat.client(slug)
		d.mu.Unlock()
		if c == nil {
			continue
		}
		if p := newestCopy(c.Download.FileName, d.folder(), d.documents()); p != "" {
			paths = append(paths, p)
		}
	}
	if err := d.begin(); err != nil {
		return nil, err
	}
	defer d.end()
	res, err := d.sys.Elevated(opUninstall, opArgs{Keep: keep}, d.onProgress)
	if err != nil {
		d.iconBack()
		return nil, err
	}
	var r msiResult
	if res.MSI != nil {
		r = *res.MSI
	}
	out := setupResult{OK: r.ok(), Reboot: r.Code == msiNeedsReboot, Problem: r.Problem, Log: r.Log != "" && !r.ok()}
	d.mu.Lock()
	d.exit = int(r.Code)
	d.mu.Unlock()
	if !out.OK {
		d.iconBack()
		if out.Problem == "" {
			out.Problem = fmt.Sprintf("Windows Installer stopped with error %d.", r.Code)
		}
		return out, nil
	}
	out.Problem, out.Left = "", res.Text
	for _, p := range paths {
		if err := d.sys.Recycle(p); err != nil {
			out.Stuck = append(out.Stuck, p)
		} else {
			out.Moved++
		}
	}
	d.mu.Lock()
	d.report = nil
	d.mu.Unlock()
	d.sys.ForgetPerson(!keep)
	return out, nil
}

// iconBack shows this person's icon near the clock again. The MSI closes it
// first thing, and brings it back only once it has begun to change files. An
// icon that is there, or hidden, stays so.
func (d *desk) iconBack() {
	if d.sys.InstalledVersion() != "" {
		d.sys.ShowIcon() // else it comes back at the next sign-in
	}
}

// openSetupLog shows Windows Installer's log. It may be in the
// administrator's own temporary folder, so Notepad gets a copy.
func (d *desk) openSetupLog() error {
	res, err := d.sys.Elevated(opSetupLog, opArgs{}, nil)
	if err != nil {
		return err
	}
	path := filepath.Join(os.TempDir(), "RapidBridge-install-log.txt")
	if err := saveFile(path, []byte(res.Text)); err != nil {
		return err
	}
	return d.sys.OpenFile(path)
}

func (a *App) installMSI(in opArgs, progress progressFunc) (opResult, error) {
	var out opResult
	if in.MSI == nil {
		return out, errors.New("nothing to install")
	}
	for k := range in.MSI.Props {
		if !msiPropertyNames[k] {
			return out, fmt.Errorf("unknown setting %s", k)
		}
	}
	progress(-1, "") // it has begun: the window stays open from here on
	r, err := a.sys.InstallMSI(*in.MSI, progress)
	a.setupLog = r.Log
	out.MSI = &r
	if err != nil || !r.ok() {
		return out, err
	}
	// Rapid Bridge is installed even if its setup can't be read yet.
	if inst, err := a.sys.Install(); err == nil {
		if raw, err := a.sys.RunBridge(inst.Home, "status", "--json"); err == nil {
			out.Report = lastJSON(raw)
		}
	}
	return out, nil
}

// uninstallMSI does opUninstall. Text is the bridge's folder when it should
// have been deleted and is still there.
func (a *App) uninstallMSI(in opArgs, progress progressFunc) (opResult, error) {
	var out opResult
	home := ""
	if inst, err := a.sys.Install(); err == nil {
		home = inst.Home // the settings that say so are removed
	}
	progress(-1, "")
	r, err := a.sys.UninstallMSI(progress)
	a.setupLog = r.Log
	out.MSI = &r
	if err != nil || !r.ok() {
		return out, err
	}
	// Only now: a failed uninstall leaves the keys as they were.
	if !in.Keep && home != "" {
		if err := a.sys.DeleteHome(home); err != nil {
			out.Text = home
		}
	}
	a.sys.DeleteSelfLater()
	return out, nil
}

// readLog is a text file as UTF-8: Windows Installer writes UTF-16.
func readLog(path string, max int64) (string, error) {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	if len(b) > 2 && b[0] == 0xff && b[1] == 0xfe {
		b = b[2:]
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		b = []byte(string(utf16.Decode(u)))
	}
	if int64(len(b)) > max {
		b = b[int64(len(b))-max:]
	}
	return strings.ToValidUTF8(string(b), "?"), nil
}
