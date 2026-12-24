// Rapid Bridge's installer, the one file people download:
// RapidBridge-<version>-x64.exe. The MSI and a copy of Rapid Bridge Setup
// are inside it.
//
// It writes the MSI and Setup to a new temporary folder and runs Setup's
// installer window (--install) as the person signed in. That window asks
// Windows for administrator rights when Install is clicked, checks the MSI's
// SHA-256 again with those rights, installs it, and goes on to the banks, an
// application and its keys. What was written here is removed once it closes.
//
// The exit code is Windows Installer's.
//
//	RapidBridge-1.2.0-x64.exe                         the installer's window
//	RapidBridge-1.2.0-x64.exe /quiet [NAME=value ...] [/log FILE]
//	RapidBridge-1.2.0-x64.exe /extract FOLDER         writes the .msi, installs nothing
//
// Uninstall is in Rapid Bridge itself, and in Windows' Installed apps.
package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

// version is set at build time: -ldflags "-X main.version=1.2.0".
var version = "dev"

const (
	exitBadArgs = 87   // ERROR_INVALID_PARAMETER
	exitFailed  = 1603 // what msiexec returns for a failed install
)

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
	}
	return runSetup(p)
}

// runSetup runs the copy of Rapid Bridge Setup inside the installer, which
// installs the MSI next to it, and returns its exit code.
func runSetup(p plan) int {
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
	cmd := exec.Command(exe, setupArgs(p, msiPath, fmt.Sprintf("%x", sha256.Sum256(msi)))...)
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
