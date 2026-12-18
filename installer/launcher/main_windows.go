// Rapid Bridge's installer, the one file people download:
// RapidBridge-<version>-x64.exe. The MSI and a copy of Rapid Bridge Setup
// are inside it.
//
// It starts as the person signed in and asks Windows for administrator
// rights once, for a copy of itself (/elevated). That copy writes the MSI
// and Setup to a new temporary folder and runs Setup's installer window
// (--install): one window that installs Rapid Bridge with a progress bar
// and, after a new install, goes on to the programs, the bank and the keys.
// It removes what it wrote once Setup closes.
//
// Setup downloads the programs chosen into a folder only administrators can
// write to and leaves a list of them in the registry (package handoff). The
// first part, still running as the person signed in, then saves them into
// that person's Documents folder (or the folder they chose) and opens the
// ones they ticked. Setup can't do that itself: the administrator may be
// someone else (IT typing their password at the prompt).
//
// The exit code is Windows Installer's.
//
//	RapidBridge-1.2.0-x64.exe                         the installer's window
//	RapidBridge-1.2.0-x64.exe /quiet [NAME=value ...] [/log FILE]
//	RapidBridge-1.2.0-x64.exe /extract FOLDER         writes the .msi, installs nothing
//
// Uninstall and Change stay with the MSI, in Windows' Apps list.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"rapid-bridge/pkg/directory"
	"rapid-bridge/pkg/handoff"
)

// version is set at build time: -ldflags "-X main.version=1.2.0".
var version = "dev"

const (
	exitBadArgs   = 87   // ERROR_INVALID_PARAMETER
	exitCancelled = 1602 // what msiexec returns when the person cancels
	exitFailed    = 1603 // what msiexec returns for a failed install
	exitReboot    = 3010 // installed; Windows needs a restart
)

const registryKey = `SOFTWARE\RapidBridge`

func main() { os.Exit(run()) }

func run() int {
	if len(msi) == 0 || len(setupApp) == 0 {
		say("This build has no MSI or Rapid Bridge Setup inside. Build the installer with installer\\build.ps1, which builds it with -tags withmsi.", !askedQuiet(os.Args[1:]))
		return exitFailed
	}
	p, err := parseArgs(os.Args[1:])
	switch {
	case err != nil:
		say(fmt.Sprintf("%v\n\n%s", err, usage), !askedQuiet(os.Args[1:]))
		return exitBadArgs
	case p.help:
		say(usage, true)
		return 0
	case p.extract != "":
		return extract(p.extract)
	case p.quiet:
		return runMSI(p)
	case p.elevated != "":
		return runSetup(p, p.elevated, p.documents)
	case isElevated():
		// Already an administrator as the person signed in: Setup saves
		// the programs itself.
		return runSetup(p, "", "")
	}

	nonce, err := newNonce()
	if err != nil {
		return failed(p, err)
	}
	docs, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err != nil {
		return failed(p, fmt.Errorf("your Documents folder was not found: %w", err))
	}
	code, err := runElevated(append([]string{"/elevated", nonce, "/documents", docs}, os.Args[1:]...))
	if err != nil {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return exitCancelled // "No" at Windows' prompt
		}
		return failed(p, err)
	}
	if code == 0 || code == exitReboot {
		deliver(nonce)
	}
	return code
}

// runSetup runs the copy of Rapid Bridge Setup inside the installer, which
// installs the MSI next to it, and returns its exit code. nonce and docs
// are empty when Setup saves the programs itself.
func runSetup(p plan, nonce, docs string) int {
	dir, err := os.MkdirTemp("", "RapidBridgeInstaller-")
	if err != nil {
		return failed(p, err)
	}
	msiPath := filepath.Join(dir, msiName())
	exe := filepath.Join(dir, "RapidBridgeSetup.exe")
	defer cleanUp(dir, msiPath, exe)
	if err := os.WriteFile(msiPath, msi, 0o600); err != nil {
		return failed(p, err)
	}
	if err := os.WriteFile(exe, setupApp, 0o700); err != nil {
		return failed(p, err)
	}
	cmd := exec.Command(exe, setupArgs(p, msiPath, nonce, docs)...)
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		return failed(p, err)
	}
	return 0
}

// runMSI installs with no screens: msiexec /qn.
func runMSI(p plan) int {
	dir, err := os.MkdirTemp("", "RapidBridgeInstaller-")
	if err != nil {
		return failed(p, err)
	}
	path := filepath.Join(dir, msiName())
	defer cleanUp(dir, path)
	if err := os.WriteFile(path, msi, 0o600); err != nil {
		return failed(p, err)
	}

	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "msiexec.exe")
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: msiexecLine(exe, path, p)}
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		return failed(p, err)
	}
	return 0
}

func msiName() string { return "RapidBridge-" + version + "-x64.msi" }

// extract writes the .msi into folder, for Group Policy.
func extract(folder string) int {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		say(err.Error(), false)
		return exitFailed
	}
	path := filepath.Join(folder, msiName())
	if err := os.WriteFile(path, msi, 0o644); err != nil {
		say(err.Error(), false)
		return exitFailed
	}
	say("Wrote "+path, false)
	return 0
}

// cleanUp removes the files the installer wrote and the folder it made,
// and nothing else. Windows Installer may still have the MSI open for a
// moment.
func cleanUp(dir string, files ...string) {
	for _, path := range files {
		for i := 0; i < 20; i++ {
			err := os.Remove(path)
			if err == nil || errors.Is(err, os.ErrNotExist) {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	os.Remove(dir) // only if empty
}

func failed(p plan, err error) int {
	say("Rapid Bridge could not be installed: "+err.Error(), !p.quiet)
	return exitFailed
}

// say prints to the console the installer was started from, if any, and
// otherwise shows a message box when box is true. Nothing that may run
// unattended shows one: it would wait for a click no one makes.
func say(text string, box bool) {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	const attachParent = ^uintptr(0) // ATTACH_PARENT_PROCESS
	if r, _, _ := kernel32.NewProc("AttachConsole").Call(attachParent); r != 0 {
		name := "CONOUT$"
		if f, err := os.OpenFile(name, os.O_WRONLY, 0); err == nil {
			fmt.Fprintln(f)
			fmt.Fprintln(f, text)
			f.Close()
			return
		}
	}
	if !box {
		return
	}
	t, _ := syscall.UTF16PtrFromString(text)
	title, _ := syscall.UTF16PtrFromString("Rapid Bridge installer")
	const mbIconInformation = 0x40
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(title)), mbIconInformation)
}

func isElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

// runElevated runs this program again with administrator rights (Windows
// asks), waits for it and returns its exit code.
func runElevated(args []string) (int, error) {
	self, err := os.Executable()
	if err != nil {
		return 0, err
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = syscall.EscapeArg(a)
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(self)
	if err != nil {
		return 0, err
	}
	params, err := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	if err != nil {
		return 0, err
	}
	const seeMaskNoCloseProcess, seeMaskNoAsync = 0x40, 0x100
	info := shellExecuteInfo{fMask: seeMaskNoCloseProcess | seeMaskNoAsync, lpVerb: verb, lpFile: file, lpParameters: params, nShow: windows.SW_SHOWNORMAL}
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, callErr := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return 0, callErr
	}
	defer windows.CloseHandle(info.hProcess)
	if _, err := windows.WaitForSingleObject(info.hProcess, windows.INFINITE); err != nil {
		return 0, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.hProcess, &code); err != nil {
		return 0, err
	}
	return int(code), nil
}

// deliver saves the programs Setup downloaded and checked into the folder
// the person chose (their Documents folder unless they changed it), checking
// them again on the way, and opens the ones they ticked. It runs as the
// person signed in, so the files are theirs and open with their rights.
func deliver(nonce string) {
	var value string
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, registryKey, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		value, _, _ = k.GetStringValue("SetupHandoff")
		k.Close()
	}
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return
	}
	h, err := handoff.Read(value, nonce, programData)
	if err != nil {
		if !errors.Is(err, handoff.ErrNone) {
			say(err.Error(), true)
		}
		return
	}
	if len(h.Files) == 0 {
		return
	}
	docs, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err != nil {
		say("Your Documents folder was not found: "+err.Error(), true)
		return
	}
	var problems []string
	for _, f := range h.Files {
		path, err := saveFile(h, f, h.SaveTo, docs)
		if err != nil && path == "" {
			problems = append(problems, failedText(f, err))
			continue
		}
		if err != nil {
			problems = append(problems, movedText(f, h.SaveTo, path, err))
		}
		if f.Open {
			open(path)
		}
	}
	os.Remove(h.Folder) // only if empty
	if len(problems) > 0 {
		say(strings.Join(problems, "\n\n"), true)
	}
}

// saveFile copies one file from Setup's folder into saveTo, or Documents
// when saveTo is "", and removes it from Setup's folder. When saveTo can't
// be written it saves into Documents and returns that path with the error.
func saveFile(h *handoff.Handoff, f handoff.File, saveTo, docs string) (string, error) {
	src := h.Path(f)
	save := func(dir string) (string, error) {
		in, err := os.Open(src)
		if err != nil {
			return "", err
		}
		defer in.Close()
		return directory.Save(in, directory.File{FileName: f.FileName, Size: f.Size, SHA256: f.SHA256}, dir)
	}
	if saveTo == "" {
		saveTo = docs
	}
	path, err := save(saveTo)
	if err == nil {
		os.Remove(src)
		return path, nil
	}
	if strings.EqualFold(filepath.Clean(saveTo), filepath.Clean(docs)) {
		return "", err
	}
	path, docsErr := save(docs)
	if docsErr != nil {
		return "", err
	}
	os.Remove(src)
	return path, err
}

func open(path string) {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	if err := windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		say(fmt.Sprintf("%s could not be opened: %v", path, err), true)
	}
}
