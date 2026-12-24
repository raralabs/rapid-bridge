//go:build windows

package main

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/tailscale/walk"
	"github.com/tailscale/win"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// winDesk is Windows as the person signed in sees it.
type winDesk struct {
	winSystem
	version string
	mw      *walk.MainWindow
	dir     string
	helper  helper
	app     *App   // when this window itself has administrator rights
	opener  uint32 // the window this temporary copy took over from
}

func (s *winDesk) StopService() error {
	h, err := openService(windows.SERVICE_QUERY_STATUS | windows.SERVICE_STOP)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(h)
	var st windows.SERVICE_STATUS
	if err := windows.ControlService(h, windows.SERVICE_CONTROL_STOP, &st); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return err
	}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if err := windows.QueryServiceStatus(h, &st); err != nil {
			return err
		}
		if svc.State(st.CurrentState) == svc.Stopped {
			return nil
		}
	}
	return errors.New("it is taking too long to stop")
}

// Report never goes through a proxy: the bridge is on this PC. Its
// certificate is one Windows trusts.
func (s *winDesk) Report(inst *install) ([]byte, time.Time, error) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(inst.Address, "/")+"/api/v1/setup", nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	req.Header.Set("X-Bridge-Access-Key", inst.AccessKey)
	hc := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DisableKeepAlives: true}}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, time.Time{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, time.Time{}, fmt.Errorf("the bridge answered HTTP %d", resp.StatusCode)
	}
	var until time.Time
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		until = resp.TLS.PeerCertificates[0].NotAfter
	}
	return b, until, nil
}

func (s *winDesk) Elevated(op string, args opArgs, progress progressFunc) (opResult, error) {
	if elevated() {
		return runOp(s.app, op, args, progress)
	}
	return s.helper.do(uintptr(s.mw.Handle()), op, args, progress)
}

func (s *winDesk) HelperRunning() bool { return elevated() || s.helper.running() }
func (s *winDesk) DataDir() string     { return s.dir }

// onUI runs f on the window's thread and waits for it.
func (s *winDesk) onUI(f func()) {
	done := make(chan struct{})
	s.mw.Synchronize(func() { defer close(done); f() })
	<-done
}

func (s *winDesk) PickFolder(current string) (path string, err error) {
	s.onUI(func() {
		dlg := walk.FileDialog{Title: "Save downloads in", FilePath: current, InitialDirPath: current}
		var ok bool
		if ok, err = dlg.ShowBrowseFolder(s.mw); ok && err == nil {
			path = dlg.FilePath
		}
	})
	return path, err
}

func (s *winDesk) CopyText(text string) (err error) {
	s.onUI(func() { err = walk.Clipboard().SetText(text) })
	if err != nil {
		return fmt.Errorf("It could not be copied. Try again.\n\nTechnical detail: %v", err)
	}
	return nil
}

// OpenWeb opens the person's own browser. A window with administrator
// rights must not hand them on to it.
func (s *winDesk) OpenWeb(address string) error {
	if !webAddress(address) {
		return errors.New("not a web address")
	}
	return s.OpenFile(address)
}

func (s *winDesk) OpenFile(path string) error {
	if elevated() {
		return s.OpenAsUser(path)
	}
	return s.Open(path)
}

const (
	deskTitle  = "Rapid Bridge"
	webviewURL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703" // Microsoft's small installer
)

// runDesk shows the window: one page, drawn by the WebView2 that is part of
// Windows 11 and of most Windows 10 PCs.
func runDesk(opts options, version string) int {
	if _, err := walk.InitApp(); err != nil {
		return 1
	}
	if v, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); err != nil || v == "" {
		again := "Open Rapid Bridge again once it is installed."
		if opts.install != "" {
			again = "Run this installer again once it is there."
		}
		if walk.MsgBox(nil, deskTitle, "Rapid Bridge needs Microsoft Edge WebView2, which isn't on this PC.\n\nIt is a free part of Windows from Microsoft. Download it now? "+again, walk.MsgBoxYesNo|walk.MsgBoxIconInformation) == walk.DlgCmdYes {
			(&winDesk{}).OpenFile(webviewURL)
		}
		return 1
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		walk.MsgBox(nil, deskTitle, err.Error(), walk.MsgBoxIconError)
		return 1
	}
	mw, err := walk.NewMainWindow()
	if err != nil {
		walk.MsgBox(nil, deskTitle, err.Error(), walk.MsgBoxIconError)
		return 1
	}
	mw.SetTitle(deskTitle)
	if icon, err := walk.NewIconFromResourceId(1); err == nil {
		mw.SetIcon(icon)
	}
	if tb := mw.ToolBar(); tb != nil {
		win.ShowWindow(tb.Handle(), win.SW_HIDE) // walk's SetVisible does nothing before the window shows
	}
	box := walk.NewHBoxLayout() // walk needs one on the window; it leaves the empty host alone
	box.SetMargins(walk.Margins{})
	mw.SetLayout(box)
	host, err := walk.NewComposite(mw)
	if err != nil {
		walk.MsgBox(nil, deskTitle, err.Error(), walk.MsgBoxIconError)
		return 1
	}
	dpi := mw.DPI()
	work := workArea(mw.Handle())
	w, h := min(940*dpi/96, work.W), min(690*dpi/96, work.H)
	mw.SetMinMaxSize(walk.Size{Width: min(780, work.W*96/dpi), Height: min(520, work.H*96/dpi)}, walk.Size{})
	mw.SetBoundsPixels(walk.Rectangle{X: work.X + (work.W-w)/2, Y: work.Y + (work.H-h)/2, Width: w, Height: h})

	sys := &winDesk{version: version, mw: mw, dir: filepath.Join(local, "RapidBridge"), app: NewApp(winSystem{}, version), opener: uint32(opts.wait)}
	if opts.install != "" && opts.sha256 == "" {
		if opts.sha256, err = sum256(opts.install); err != nil {
			walk.MsgBox(nil, deskTitle, err.Error(), walk.MsgBoxIconError)
			return 1
		}
	}
	d := newDesk(sys, version, startPageOf(opts))
	d.useOptions(opts)
	html, token := buildPage("m=>chrome.webview.postMessage(m)", pageCSP)

	// The library ends the program after this callback for most errors, and
	// would wait forever after the others.
	closing := false
	web := edge.NewChromium()
	web.SetErrorCallback(func(err error) {
		if !closing {
			walk.MsgBox(nil, deskTitle, "Rapid Bridge's window could not be shown. The bridge itself is not affected.\n\nTechnical detail: "+err.Error(), walk.MsgBoxIconError)
		}
		os.Exit(1)
	})
	web.DataPath = filepath.Join(sys.dir, "WebView2")
	leave := func() {}
	if self, err := os.Executable(); err == nil && strings.HasPrefix(filepath.Base(filepath.Dir(self)), moveOutPrefix) {
		// The usual folder is deleted with Rapid Bridge.
		web.DataPath = filepath.Join(filepath.Dir(self), "WebView2")
		leave = func() { removeTree(web.DataPath) }
	} else if opts.install != "" {
		leave = func() {
			if installedVersion() == "" {
				sys.ForgetPerson(true) // nothing was installed, so nothing stays
			}
		}
	}
	web.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
	web.MessageCallback = func(text string, _ *edge.ICoreWebView2, _ *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		m, ok := readMessage(token, text)
		if !ok {
			return
		}
		if m.Method == "close" {
			mw.Synchronize(func() { mw.Close() })
			return
		}
		go func() {
			v, err := d.call(m.Method, m.Args)
			js := replyJS(m.ID, v, err)
			mw.Synchronize(func() {
				if !closing {
					web.Eval(js)
				}
			})
		}()
	}
	web.ProcessFailedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2ProcessFailedEventArgs) {
		mw.Synchronize(func() {
			if !closing {
				closing = true
				walk.MsgBox(mw, deskTitle, "This window stopped working. Open Rapid Bridge again. The bridge itself is not affected.", walk.MsgBoxIconWarning)
				mw.Close()
			}
		})
	}
	web.Embed(uintptr(host.Handle()))
	if st, err := web.GetSettings(); err == nil {
		st.PutAreDevToolsEnabled(false)
		st.PutIsStatusBarEnabled(false)
		st.PutAreBrowserAcceleratorKeysEnabled(false) // no reload, print or find; copy and paste stay
		st.PutAreHostObjectsAllowed(false)
		st.PutAreDefaultScriptDialogsEnabled(false)
	}
	web.PutIsGeneralAutofillEnabled(false)
	web.PutIsPasswordAutosaveEnabled(false)
	web.PutIsSwipeNavigationEnabled(false)
	web.AllowExternalDrag(false)
	if c := web.GetController().GetICoreWebView2Controller3(); c != nil {
		c.PutShouldDetectMonitorScaleChanges(true) // the library turns it off
	}
	fill := func() {
		c := mw.ClientBoundsPixels()
		host.SetBoundsPixels(walk.Rectangle{Width: c.Width, Height: c.Height})
		web.Resize()
	}
	mw.SizeChanged().Attach(fill)
	mw.BoundsChanged().Attach(func() { web.NotifyParentWindowPositionChanged() })
	mw.Activating().Attach(func() {
		mw.Synchronize(func() {
			if !closing {
				web.Focus()
			}
		})
	})
	mw.Closing().Attach(func(cancel *bool, _ walk.CloseReason) {
		// Windows Installer is busy: Cancel is there for that. walk would
		// end the program even though closing is refused.
		busy := d.working()
		mw.SetExitOnClose(!busy)
		if busy {
			*cancel = true
			return
		}
		closing = true
		web.ShuttingDown()
	})
	web.NavigateToString(html)
	mw.Show()
	fill()
	web.Show()
	walk.App().Run()
	leave()
	return d.exitCode()
}

type rect struct{ X, Y, W, H int }

// workArea is the part of the window's monitor not under the taskbar.
func workArea(hwnd win.HWND) rect {
	var mi win.MONITORINFO
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	win.GetMonitorInfo(win.MonitorFromWindow(hwnd, win.MONITOR_DEFAULTTONEAREST), &mi)
	r := mi.RcWork
	return rect{int(r.Left), int(r.Top), int(r.Right - r.Left), int(r.Bottom - r.Top)}
}
