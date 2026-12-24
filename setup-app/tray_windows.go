//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/tailscale/walk"
	"github.com/tailscale/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
)

// tray is the icon near the clock. watch works out what it should show, on
// a thread of its own; the rest runs on walk's.
type tray struct {
	sys     *winDesk
	version string
	exe     string
	ni      *walk.NotifyIcon
	look    trayLook
	note    []string // what the last notification opens
	opened  time.Time
	icons   map[string]*walk.Icon

	wake   chan struct{}
	failed atomic.Bool            // Start in the menu failed
	busy   atomic.Pointer[string] // "starting" or "stopping", from the menu
}

const trayTick = 2 * time.Second

// runTray shows the icon until the person hides it or signs out, or an
// update or uninstall closes it.
func runTray(version string) int {
	name, _ := windows.UTF16PtrFromString(`Local\RapidBridgeIcon`)
	if _, err := windows.CreateMutex(nil, false, name); err != nil {
		return 0
	}
	if (winSystem{}).UserSetting(hideIconSetting) == "1" {
		return 0
	}
	exe, err := os.Executable()
	if err != nil {
		return 1
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return 1
	}
	stop, err := closeEvent()
	if err != nil {
		return 1
	}
	if _, err := walk.InitApp(); err != nil {
		return 1
	}
	ni, err := walk.NewNotifyIcon()
	if err != nil {
		return 1
	}
	// Windows keeps the first text for screen readers, so it must stay true when the state changes
	ni.SetToolTip("Rapid Bridge")
	defer ni.Dispose()
	t := &tray{version: version, exe: exe, ni: ni, icons: map[string]*walk.Icon{}, wake: make(chan struct{}, 1),
		sys: &winDesk{version: version, dir: filepath.Join(local, "RapidBridge"), app: NewApp(winSystem{}, version)}}
	ni.MouseUp().Attach(func(_, _ int, b walk.MouseButton) {
		if b == walk.LeftButton {
			t.open(nil)
		}
	})
	ni.MessageClicked().Attach(func() { t.open(t.note) })
	ni.ShowingContextMenu().Attach(func() bool { return t.menu() == nil })
	go func() {
		windows.WaitForSingleObject(stop, windows.INFINITE)
		leaveTray()
	}()
	go t.watch()
	return walk.App().Run()
}

func leaveTray() { walk.App().Synchronize(func() { walk.App().Exit(0) }) }

func (t *tray) watch() {
	var (
		fail    failWatch
		apps    []viewApp
		last    string    // the service's state before
		asked   time.Time // when the bridge was last asked
		seen    string    // the window's saved files, as they were
		missing int
		told    = filepath.Join(t.sys.dir, "told.json")
	)
	for {
		if t.sys.UserSetting(hideIconSetting) == "1" {
			leaveTray()
			return
		}
		service, bad := serviceEnd()
		if service != "missing" {
			missing = 0
		} else if missing++; missing > 60 {
			leaveTray() // uninstalled, by something that didn't close this
			return
		}
		now := time.Now()
		if t.failed.Swap(false) {
			fail.startFailed(now)
		}
		failed, tell := fail.see(service, bad, now)

		// The bridge is asked when it starts and every ten minutes. When a
		// window saves what it was told, that is read instead.
		var keys *trayNote
		if ask := service == "running" && last != "running" || now.Sub(asked) > 10*time.Minute; ask || t.saved() != seen {
			apps = trayApps(t.sys, t.version, time.Now, ask)
			if ask {
				asked = now
			}
			seen = t.saved()
			before := loadTold(told)
			if keys = keyNote(apps, before); keys != nil {
				saveJSON(told, before)
			}
		}
		last = service

		if b := t.busy.Load(); b != nil {
			service, failed = *b, false
		}
		look, light := lookOf(service, failed, apps), lightTaskbar()
		walk.App().Synchronize(func() {
			t.apply(look, light)
			if tell {
				t.say(failedNote)
			} else if keys != nil {
				t.say(*keys)
			}
		})
		select {
		case <-t.wake:
		case <-time.After(trayTick):
		}
	}
}

// saved changes when a window saves the setup or the catalog.
func (t *tray) saved() (s string) {
	for _, n := range []string{"setup.json", "catalog.json"} {
		if fi, err := os.Stat(filepath.Join(t.sys.dir, n)); err == nil {
			s += fmt.Sprint(fi.ModTime().UnixNano(), " ")
		}
	}
	return s
}

func (t *tray) apply(l trayLook, light bool) {
	t.look = l
	dpi := t.ni.DPI()
	px := 16 * dpi / 96
	key := fmt.Sprint(l.Icon, light, dpi)
	if t.icons[key] == nil {
		ic, err := walk.NewIconFromImageForDPI(drawIcon(l.Icon, light, px), dpi)
		if err != nil {
			return
		}
		t.icons[key] = ic
	}
	t.ni.SetIcon(t.icons[key])
	t.ni.SetToolTip(l.Tip)
	t.ni.SetVisible(true)
}

func (t *tray) say(n trayNote) {
	t.note = n.Args
	t.ni.ShowWarning(n.Title, n.Text)
}

// menu fills the menu each time it opens.
func (t *tray) menu() error {
	list := t.ni.ContextMenu().Actions()
	if err := list.Clear(); err != nil {
		return err
	}
	add := func(text string, do func()) *walk.Action {
		a := walk.NewAction()
		a.SetText(strings.ReplaceAll(text, "&", "&&"))
		if do == nil {
			a.SetEnabled(false)
		} else {
			a.Triggered().Attach(do)
		}
		list.Add(a)
		return a
	}
	l := t.look
	add(l.Head, nil)
	if len(l.Todo) > 0 {
		add(l.Todo[0].Menu, func() { t.open(l.Todo[0].Args) })
	}
	list.Add(walk.NewSeparatorAction())
	add("Open Rapid Bridge", func() { t.open(nil) }).SetDefault(true)
	if l.Power != "" {
		add(l.Power, func() { t.power(l.Power == "Start") })
	}
	list.Add(walk.NewSeparatorAction())
	hide := "Hide this icon"
	if l.Icon == iconRunning || l.Icon == iconWarn {
		hide += " (Rapid Bridge keeps running)"
	}
	add(hide, func() {
		t.sys.SetUserSetting(hideIconSetting, "1")
		walk.App().Exit(0)
	})
	return nil
}

func (t *tray) power(start bool) {
	word, do := "stopping", t.sys.StopService
	if start {
		word, do = "starting", t.sys.StartService
	}
	if !t.busy.CompareAndSwap(nil, &word) {
		return
	}
	t.poke()
	go func() {
		err := do()
		if err != nil && start {
			t.failed.Store(true)
		}
		t.busy.Store(nil)
		t.poke()
		if err != nil && !start {
			walk.App().Synchronize(func() {
				t.say(trayNote{Title: "Rapid Bridge did not stop", Text: "Click to open Rapid Bridge and try again."})
			})
		}
	}()
}

func (t *tray) poke() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// open shows the window that is open already, or opens one. With args it
// always opens one, on that page.
func (t *tray) open(args []string) {
	if time.Since(t.opened) < 2*time.Second {
		return // a double click
	}
	t.opened = time.Now()
	if args == nil {
		if h := windowsOf(t.exe); len(h) > 0 {
			w := win.HWND(h[0])
			if win.IsIconic(w) {
				win.ShowWindow(w, win.SW_RESTORE)
			}
			win.SetForegroundWindow(w)
			return
		}
	}
	cmd := exec.Command(t.exe, args...)
	cmd.Dir = filepath.Dir(t.exe)
	if err := cmd.Start(); err != nil {
		walk.MsgBox(nil, deskTitle, "Rapid Bridge's window could not be opened.\n\nTechnical detail: "+err.Error(), walk.MsgBoxIconError)
		return
	}
	windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow").Call(uintptr(cmd.Process.Pid))
	go cmd.Wait()
}

// serviceEnd is the service's state, and whether it last ended with an
// error rather than by being stopped.
func serviceEnd() (state string, bad bool) {
	state = (winSystem{}).ServiceState()
	if state != "stopped" {
		return state, false
	}
	h, err := openService(windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return state, false
	}
	defer windows.CloseServiceHandle(h)
	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(h, &st); err != nil || svc.State(st.CurrentState) != svc.Stopped {
		return state, false
	}
	return state, st.Win32ExitCode != 0 && windows.Errno(st.Win32ExitCode) != windows.ERROR_SERVICE_NEVER_STARTED
}

// lightTaskbar is the person's choice in Windows' colour settings.
func lightTaskbar() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("SystemUsesLightTheme")
	return err == nil && v == 1
}

// Each icon waits for an event named after its process, which
// administrators and the person themselves may set. It has no window that
// Windows could close, and may be in another person's session.
func closeEventName(pid uint32) *uint16 {
	n, _ := windows.UTF16PtrFromString(fmt.Sprintf(`Global\RapidBridgeIcon-%d`, pid))
	return n
}

func closeEvent() (windows.Handle, error) {
	sd, err := windows.SecurityDescriptorFromString("D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;OW)")
	if err != nil {
		return 0, err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return windows.CreateEvent(sa, 1, 0, closeEventName(windows.GetCurrentProcessId()))
}

// closeIcons closes the icons of everyone signed in that run from this
// program's own file, so that it can be replaced or removed.
func closeIcons() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	var wg sync.WaitGroup
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		pid := e.ProcessID
		if pid == windows.GetCurrentProcessId() || !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), filepath.Base(exe)) {
			continue
		}
		if path, err := processPath(pid); err != nil || !strings.EqualFold(path, exe) {
			continue
		}
		ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, closeEventName(pid))
		if err != nil {
			continue // a window, or another person's icon and this isn't an administrator
		}
		h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
		windows.SetEvent(ev)
		windows.CloseHandle(ev)
		if err != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer windows.CloseHandle(h)
			if r, _ := windows.WaitForSingleObject(h, 5000); r != windows.WAIT_OBJECT_0 {
				windows.TerminateProcess(h, 1) // it has nothing to lose
				windows.WaitForSingleObject(h, 2000)
			}
		}()
	}
	wg.Wait()
	return nil
}

// showIcons starts the icon for everyone signed in. Only Windows itself
// (SYSTEM) may start programs as other people; the MSI runs this as SYSTEM.
func showIcons() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var list *windows.WTS_SESSION_INFO
	var n uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &list, &n); err != nil {
		return err
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(list)))
	var errs []error
	for _, s := range unsafe.Slice(list, n) {
		if s.SessionID == 0 || s.State != windows.WTSActive && s.State != windows.WTSDisconnected {
			continue
		}
		var tok windows.Token
		if err := windows.WTSQueryUserToken(s.SessionID, &tok); err != nil {
			if !errors.Is(err, windows.ERROR_NO_TOKEN) { // nobody is signed in there
				errs = append(errs, err)
			}
			continue
		}
		if err := startAs(tok, exe, "--tray"); err != nil {
			errs = append(errs, err)
		}
		tok.Close()
	}
	return errors.Join(errs...)
}

func startAs(tok windows.Token, exe, arg string) error {
	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, tok, false); err != nil {
		return err
	}
	defer windows.DestroyEnvironmentBlock(env)
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	line, _ := windows.UTF16PtrFromString(`"` + exe + `" ` + arg)
	dir, _ := windows.UTF16PtrFromString(filepath.Dir(exe))
	desktop, _ := windows.UTF16PtrFromString(`winsta0\default`)
	si := windows.StartupInfo{Desktop: desktop}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcessAsUser(tok, app, line, nil, nil, false, windows.CREATE_UNICODE_ENVIRONMENT, env, dir, &si, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}

func (s *winDesk) ShowIcon() error {
	if elevated() && !desktopElevated() {
		return errors.New("this window has administrator rights and the icon must not")
	}
	dir, err := installFolder()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(dir, "RapidBridgeSetup.exe"), "--tray")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// desktopElevated is whether everything this person runs has administrator
// rights, as for Windows' built-in Administrator.
func desktopElevated() bool {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(windows.GetShellWindow(), &pid); err != nil {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var tok windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok) != nil {
		return false
	}
	defer tok.Close()
	return tok.IsElevated()
}
