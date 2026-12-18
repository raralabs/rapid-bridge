//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tailscale/walk"
)

// installer is the installer's window (--install): the .exe runs this copy
// of Setup from inside it, with the MSI next to it. Setup installs the MSI
// itself, with Windows Installer's screens off, so the person sees one
// window from the first page to the last:
//
//	Install (or Update) → Installing → What will use Rapid Bridge? → bank →
//	keys → uploads → downloads → Rapid Bridge is set up
//
// After an update, or when this version or a newer one is installed, there
// is no wizard. Setup exits with Windows Installer's result.
type installer struct {
	view    installView
	run     *msiRun
	running bool
	code    uint32

	start bool
	// Settings for the MSI. port "" and proxyMode "" keep what it has: on
	// an update, what is set now.
	port, proxyMode, proxy string
	// shown in Advanced: the settings now, or as changed there
	portShown, proxyShown string
}

func (w *window) installHandlers() {
	on := w.s.on
	on["inst.close"] = func() { w.mw.Close() }
	on["inst.cancel"] = func() {
		w.exitCode = exitCancelled
		w.mw.Close()
	}
	on["inst.open"] = func() {
		w.inst = nil
		w.showMain()
		w.refresh()
	}
	on["inst.advanced"] = w.openInstallAdvanced
	on["inst.go"] = w.runInstall
	on["inst.stop"] = func() {
		in := w.inst
		if in == nil || !in.running || in.view.Stopped {
			return
		}
		in.run.Cancel()
		in.view.Stopped = true
		w.s.enable("inst.stop", false)
		w.relayout()
	}
	on["inst.openLog"] = func() {
		if w.inst != nil {
			w.app.sys.Open(w.inst.view.Log)
		}
	}
	// No closing the window while Windows Installer is busy: Cancel is
	// there for that.
	w.mw.Closing().Attach(func(canceled *bool, _ walk.CloseReason) {
		if w.inst != nil && w.inst.running {
			*canceled = true
			return
		}
		w.wizHandOver()
	})
}

func (w *window) startInstall() {
	in := &installer{}
	w.inst = in
	w.exitCode = exitCancelled
	in.view.New, in.view.Old = w.app.version, installedVersion()
	switch c := compareVersions(in.view.Old, in.view.New); {
	case in.view.Old == "":
		in.view.Mode = installNew
	case c < 0:
		in.view.Mode = installUpdate
	case c == 0:
		in.view.Mode = installSame
	default:
		in.view.Mode = installNewer
	}
	in.view.Log = w.opts.log
	if in.view.Log == "" {
		in.view.Log = filepath.Join(os.TempDir(), "RapidBridge-"+w.app.version+"-install.log")
	}
	if in.view.Mode == installSame || in.view.Mode == installNewer {
		w.exitCode = 0
	}

	// What is set now, then what the installer's command line asks for.
	in.portShown = "18443"
	if inst, err := w.app.sys.Install(); err == nil {
		in.start = inst.StartWithWindows
		in.proxyShown = inst.Proxy
		if inst.Port != "" {
			in.portShown = inst.Port
		}
	}
	if v, ok := w.opts.props["START_WITH_WINDOWS"]; ok {
		in.start = v == "1"
	}
	if v, ok := w.opts.props["PORT"]; ok && strings.TrimSpace(v) != "" {
		in.port, in.portShown = strings.TrimSpace(v), strings.TrimSpace(v)
	}
	if v, ok := w.opts.props["PROXY_URL"]; ok {
		in.proxy, in.proxyShown = strings.TrimSpace(v), strings.TrimSpace(v)
		in.proxyMode = "direct"
		if in.proxy != "" {
			in.proxyMode = "proxy"
		}
	}
	w.render(func() pageSpec { return installWelcomePageSpec(in.view) })
	w.s.setChecked("inst.start", in.start)
}

func (w *window) openInstallAdvanced() {
	in := w.inst
	pf := splitProxy(in.proxyShown)
	hint := ""
	if pf.User != "" && in.proxyMode == "" {
		hint = passwordHint(pf.User)
	}
	d, err := w.newDialog(installAdvancedSpec(hint, "", colorText))
	if err != nil {
		walk.MsgBox(w.mw, "Advanced", err.Error(), walk.MsgBoxIconError)
		return
	}
	s := d.s
	s.setText("adv.host", pf.Host)
	s.setText("adv.port", pf.Port)
	s.setText("adv.user", pf.User)
	s.setText("adv.password", pf.Password)
	s.setText("adv.bridgePort", in.portShown)
	s.setChecked("adv.auth", pf.User != "")
	s.setChecked("adv.proxy", in.proxyShown != "")
	s.setChecked("adv.direct", in.proxyShown == "")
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
	s.on["adv.cancel"] = func() { d.dlg.Cancel() }
	s.on["adv.ok"] = func() {
		bad := func(err error) { d.relayout(installAdvancedSpec(hint, err.Error(), colorBad)) }
		port, err := parsePort(s.text("adv.bridgePort"))
		if err != nil {
			bad(err)
			return
		}
		mode, proxy := "direct", ""
		if s.checked("adv.proxy") {
			f := proxyFields{Host: s.text("adv.host"), Port: s.text("adv.port")}
			if s.checked("adv.auth") {
				f.User, f.Password = s.text("adv.user"), s.text("adv.password")
			}
			if proxy, err = proxyURL(f); err != nil {
				bad(err)
				return
			}
			mode = "proxy"
		}
		if p := strconv.Itoa(port); p != in.portShown {
			in.port, in.portShown = p, p
		}
		// Unchanged and with no new password: the MSI keeps the proxy it
		// has, password included.
		keep := in.proxyMode == "" && s.text("adv.password") == "" &&
			((mode == "direct" && in.proxyShown == "") || (mode == "proxy" && proxySame(proxy, in.proxyShown)))
		if !keep {
			in.proxyMode, in.proxy, in.proxyShown = mode, proxy, proxy
		}
		d.dlg.Accept()
	}
	d.dlg.Run()
}

// msiProperties are the MSI's settings for this install.
func (in *installer) msiProperties() map[string]string {
	props := map[string]string{
		"REBOOT":             "ReallySuppress", // Setup says so instead
		"START_WITH_WINDOWS": "0",
	}
	if in.start {
		props["START_WITH_WINDOWS"] = "1"
	}
	if in.port != "" {
		props["PORT"] = in.port
	}
	switch in.proxyMode {
	case "direct":
		props["PROXY_MODE"] = "direct"
	case "proxy":
		props["PROXY_MODE"], props["PROXY_URL"] = "proxy", in.proxy
	}
	return props
}

func (w *window) runInstall() {
	in := w.inst
	if in == nil || in.running {
		return
	}
	in.start = w.s.checked("inst.start")
	if in.view.Mode == installNew || in.port != "" {
		port, _ := strconv.Atoi(in.portShown)
		if port > 0 && !portFree(port) {
			in.view.Msg, in.view.MsgColor = fmt.Sprintf("Another program on this PC uses port %d. Choose another port under Advanced….", port), colorBad
			w.relayout()
			return
		}
	}
	in.running, in.view.Msg = true, ""
	w.render(func() pageSpec { return installingPageSpec(in.view) })
	w.s.setProgress("inst.progress", -1)

	lastPct, lastAction := -2, ""
	in.run = &msiRun{update: func(pct int, action string) {
		if pct == lastPct && action == lastAction {
			return
		}
		lastPct, lastAction = pct, action
		w.mw.Synchronize(func() {
			w.s.setProgress("inst.progress", pct)
			if action != in.view.Action {
				in.view.Action = action
				w.relayout()
			}
		})
	}}
	props := msiCommandLine(in.msiProperties())
	go func() {
		code := in.run.Install(w.opts.install, props, in.view.Log)
		w.mw.Synchronize(func() { w.installDone(code) })
	}()
}

func (w *window) installDone(code uint32) {
	in := w.inst
	in.running, in.code = false, code
	w.exitCode = int(code)
	in.view.Reboot = code == exitReboot
	if code == 0 || code == exitReboot {
		if in.view.Mode == installNew {
			w.startWizard()
			return
		}
	} else if code != exitCancelled {
		in.view.Problem = in.run.LastError()
	}
	w.render(func() pageSpec { return installEndPageSpec(in.view, code) })
}
