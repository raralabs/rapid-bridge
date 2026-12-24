//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/tailscale/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// InstallMSI installs from a copy in a folder only administrators can write
// to, and checks that copy: the MSI the window was given is in the person's
// own temporary folder, where their other programs could change it.
func (winSystem) InstallMSI(q msiRequest, progress progressFunc) (msiResult, error) {
	r := msiResult{Log: q.Log}
	if r.Log == "" {
		r.Log = filepath.Join(os.TempDir(), "RapidBridge-install.log")
	}
	dir, err := makeAdminFolder("RapidBridge-install-", "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return msiResult{}, err
	}
	path := filepath.Join(dir, filepath.Base(q.Path))
	defer func() {
		// Windows Installer may still have it open for a moment.
		for i := 0; i < 20; i++ {
			if err := os.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		os.Remove(dir)
	}()
	if err := copyChecked(q.Path, path, q.SHA256); err != nil {
		return msiResult{}, err
	}
	props := map[string]string{"REBOOT": "ReallySuppress"} // the window says so instead
	for k, v := range q.Props {
		props[k] = v
	}
	if packageInstalled(path) {
		// Windows Installer does nothing for a package it already has,
		// unless asked to put every file and setting back. v: from this
		// MSI, since the one it was installed from is gone.
		props["REINSTALL"], props["REINSTALLMODE"] = "ALL", "vamus"
	}
	closeOthers()
	home, had := "", true
	if pd, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0); err == nil {
		home = filepath.Join(pd, "RapidBridge")
		_, err := os.Lstat(home)
		had = !errors.Is(err, os.ErrNotExist)
	}
	run := &msiRun{poll: progress}
	r.Code = run.Install(path, msiCommandLine(props), r.Log)
	if !r.ok() && !had && len(installedProducts()) == 0 {
		// Windows Installer leaves the bridge's folder, for the banks and
		// keys in it. This one was made just now and has none.
		removeTree(home)
	}
	if !r.ok() && r.Code != msiCancelled {
		r.Problem = run.LastError()
	}
	return r, nil
}

// closeOthers asks the installed Rapid Bridge's open windows to close: their
// program is about to be replaced or removed. Restart Manager can't, since a
// window's helper has no window of its own. One that is busy stays open, and
// Windows Installer then works around it: it may be making keys. The icon near
// the clock has no visible window; the MSI closes it (closeIcons).
func closeOthers() {
	dir, err := installFolder()
	if err != nil {
		return
	}
	exe := filepath.Join(dir, "RapidBridgeSetup.exe")
	found := 0
	for i := 0; i < 10; i++ {
		open := windowsOf(exe)
		if found = len(open); found == 0 {
			break
		}
		for _, h := range open {
			win.PostMessage(win.HWND(h), win.WM_CLOSE, 0, 0)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if found == 0 {
		time.Sleep(300 * time.Millisecond) // their helpers end a moment later
	}
}

var (
	winListMu sync.Mutex
	winList   []windows.HWND
	// Windows never gives a callback's memory back, so there is only one.
	addWindow = windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		winList = append(winList, h)
		return 1
	})
)

// windowsOf are the visible windows, on this desktop, of other processes
// that run this program.
func windowsOf(exe string) []windows.HWND {
	winListMu.Lock()
	defer winListMu.Unlock()
	winList = nil
	windows.EnumWindows(addWindow, nil)
	var out []windows.HWND
	for _, h := range winList {
		var pid uint32
		windows.GetWindowThreadProcessId(h, &pid)
		if !windows.IsWindowVisible(h) || pid == uint32(os.Getpid()) {
			continue
		}
		if path, err := processPath(pid); err == nil && strings.EqualFold(path, exe) {
			out = append(out, h)
		}
	}
	return out
}

// copyChecked copies a file and compares the copy's SHA-256.
func copyChecked(from, to, sum string) error {
	in, err := os.Open(from)
	if err != nil {
		return fmt.Errorf("The installer's file could not be read.\n\nTechnical detail: %v", err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), sum) {
		return errors.New("The installer's file was changed after it was opened, so it was not installed. Download the installer again.")
	}
	return nil
}

func (winSystem) UninstallMSI(progress progressFunc) (msiResult, error) {
	r := msiResult{Log: filepath.Join(os.TempDir(), "RapidBridge-uninstall.log")}
	products := installedProducts()
	if len(products) == 0 {
		return msiResult{}, errors.New("Rapid Bridge is not installed on this PC.")
	}
	closeOthers()
	reboot := false
	for _, p := range products {
		// It goes on when the window is gone: half of it is no use.
		run := &msiRun{poll: func(pct int, action string) bool {
			if progress != nil {
				progress(pct, action)
			}
			return true
		}}
		r.Code = run.Uninstall(p, r.Log)
		if !r.ok() {
			r.Problem = run.LastError()
			return r, nil
		}
		reboot = reboot || r.Code == msiNeedsReboot
	}
	if reboot {
		r.Code = msiNeedsReboot
	}
	return r, nil
}

// DeleteHome deletes C:\ProgramData\RapidBridge and nothing else: home comes
// from the registry.
func (winSystem) DeleteHome(home string) error {
	pd, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return err
	}
	want := filepath.Join(pd, "RapidBridge")
	if !strings.EqualFold(filepath.Clean(home), want) {
		return fmt.Errorf("%s is not the usual folder", home)
	}
	return removeTree(want)
}

// removeTree deletes a folder. It never follows a link out of it. The
// programs that used it may need a moment to let go of their files.
func removeTree(dir string) error {
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return fmt.Errorf("%s is a link or not a folder", dir)
	}
	for i := 0; ; i++ {
		if err = os.RemoveAll(dir); err == nil || i == 24 {
			return err
		}
		time.Sleep(250 * time.Millisecond)
	}
}

const moveOutPrefix = "RapidBridge-uninstall-"

// DeleteSelfLater has Windows delete the temporary copy this runs from when
// it next starts. A running program can't be deleted.
func (winSystem) DeleteSelfLater() {
	self, err := os.Executable()
	if err != nil || !strings.HasPrefix(filepath.Base(filepath.Dir(self)), moveOutPrefix) {
		return
	}
	for _, p := range []string{self, filepath.Dir(self)} {
		if n, err := windows.UTF16PtrFromString(p); err == nil {
			windows.MoveFileEx(n, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
		}
	}
}

func (s *winDesk) InstalledVersion() string { return installedVersion() }

func installFolder() (string, error) {
	exe, err := serviceExe()
	if err != nil {
		return "", err
	}
	return filepath.Dir(exe), nil
}

func (s *winDesk) OpenInstalled() error {
	dir, err := installFolder()
	if err != nil {
		return err
	}
	return s.OpenFile(filepath.Join(dir, "RapidBridgeSetup.exe"))
}

func (s *winDesk) MoveOut(args []string) (bool, error) {
	self, err := os.Executable()
	if err != nil {
		return false, err
	}
	dir, err := installFolder()
	if err != nil || !strings.EqualFold(filepath.Clean(filepath.Dir(self)), filepath.Clean(dir)) {
		s.waitForOpener()
		return false, nil
	}
	tmp, err := os.MkdirTemp("", moveOutPrefix)
	if err != nil {
		return false, err
	}
	b, err := os.ReadFile(self)
	if err != nil {
		return false, err
	}
	copied := filepath.Join(tmp, filepath.Base(self))
	if err := os.WriteFile(copied, b, 0o700); err != nil {
		return false, err
	}
	cmd := exec.Command(copied, append(args, "--wait", strconv.Itoa(os.Getpid()))...)
	cmd.Dir = tmp
	if err := cmd.Start(); err != nil {
		return false, err
	}
	// This window closes once the other one is there.
	if h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid)); err == nil {
		windows.NewLazySystemDLL("user32.dll").NewProc("WaitForInputIdle").Call(uintptr(h), 8000)
		windows.CloseHandle(h)
	}
	return true, nil
}

// waitForOpener waits until the installed window that started this copy has
// closed: its .exe is about to be removed.
func (s *winDesk) waitForOpener() {
	if s.opener == 0 {
		return
	}
	if h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, s.opener); err == nil {
		windows.WaitForSingleObject(h, 15000)
		windows.CloseHandle(h)
	}
	s.opener = 0
}

type shFileOp struct {
	hwnd     uintptr
	wFunc    uint32
	from, to *uint16
	flags    uint16
	aborted  int32
	mappings uintptr
	title    *uint16
}

func (s *winDesk) Recycle(path string) error {
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // a list of one
	const del, silent, noConfirm, allowUndo, noErrorUI = 3, 0x4, 0x10, 0x40, 0x400
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	op := shFileOp{wFunc: del, from: &from[0], flags: silent | noConfirm | allowUndo | noErrorUI}
	r, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW").Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 || op.aborted != 0 {
		return fmt.Errorf("error %#x", r)
	}
	if _, err := os.Stat(path); err == nil {
		return errors.New("it is still there")
	}
	return nil
}

func (s *winDesk) ForgetPerson(all bool) {
	if filepath.Base(s.dir) == "RapidBridge" {
		removeTree(s.dir)
	}
	if !all {
		return
	}
	registry.DeleteKey(registry.CURRENT_USER, userKey)
	registry.DeleteKey(registry.CURRENT_USER, filepath.Dir(userKey)) // fails when something else is in it
}

func sum256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
