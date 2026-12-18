//go:build windows

package main

import (
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The installer's window installs the MSI through msi.dll, with Windows
// Installer's own screens off, and shows its progress (msiprogress.go).

// upgradeCode is Package.wxs's UpgradeCode: every version of Rapid Bridge
// has it.
const upgradeCode = "{6A4B1E2D-3F0C-4A57-9B8E-2C1D7E5F9A30}"

var (
	msiDLL               = windows.NewLazySystemDLL("msi.dll")
	msiSetInternalUI     = msiDLL.NewProc("MsiSetInternalUI")
	msiSetExternalUIW    = msiDLL.NewProc("MsiSetExternalUIW")
	msiInstallProductW   = msiDLL.NewProc("MsiInstallProductW")
	msiEnableLogW        = msiDLL.NewProc("MsiEnableLogW")
	msiEnumRelatedProdsW = msiDLL.NewProc("MsiEnumRelatedProductsW")
	msiGetProductInfoW   = msiDLL.NewProc("MsiGetProductInfoW")
)

const (
	installUILevelNone = 2

	// INSTALLLOGMODE_* for the messages the window follows.
	logFatalExit    = 1 << 0
	logError        = 1 << 1
	logWarning      = 1 << 2
	logFilesInUse   = 1 << 5
	logActionStart  = 1 << 8
	logActionData   = 1 << 9
	logProgress     = 1 << 10
	logRMFilesInUse = 1 << 25

	// For the log file: everything msiexec's /l*v writes.
	logVerbose = 0x1 | 0x2 | 0x4 | 0x8 | 0x10 | 0x40 | 0x80 | 0x100 | 0x200 | 0x400 | 0x800 | 0x1000
	logFlush   = 2 // INSTALLLOGATTRIBUTES_FLUSHEACHLINE

	idOK, idCancel, idIgnore = 1, 2, 5
)

// installedVersion is the version of Rapid Bridge installed on this PC, or
// "" when there is none.
func installedVersion() string {
	code, _ := windows.UTF16PtrFromString(upgradeCode)
	best := ""
	for i := 0; ; i++ {
		buf := make([]uint16, 39)
		r, _, _ := msiEnumRelatedProdsW.Call(uintptr(unsafe.Pointer(code)), 0, uintptr(i), uintptr(unsafe.Pointer(&buf[0])))
		if r != 0 {
			return best
		}
		if v := productVersion(&buf[0]); best == "" || compareVersions(v, best) > 0 {
			best = v
		}
	}
}

func productVersion(product *uint16) string {
	prop, _ := windows.UTF16PtrFromString("VersionString")
	buf := make([]uint16, 64)
	n := uint32(len(buf))
	if r, _, _ := msiGetProductInfoW.Call(uintptr(unsafe.Pointer(product)), uintptr(unsafe.Pointer(prop)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r != 0 {
		return "0"
	}
	return windows.UTF16ToString(buf[:n])
}

// msiRun is one install. update is called on the installing thread with
// the state after each change worth showing; Cancel asks Windows Installer
// to stop and roll back.
type msiRun struct {
	update    func(percent int, action string)
	cancelled atomic.Bool

	mu        sync.Mutex
	lastError string
}

func (r *msiRun) Cancel() { r.cancelled.Store(true) }

// LastError is the last error Windows Installer reported, if any.
func (r *msiRun) LastError() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastError
}

var (
	callbackOnce sync.Once
	callback     uintptr
	current      atomic.Pointer[msiRun]
	state        msiProgressState
)

// handler is the external UI handler. Windows Installer calls it on the
// thread that called MsiInstallProduct.
func handler(_ uintptr, msgType uintptr, msg *uint16) uintptr {
	r := current.Load()
	if r == nil {
		return 0
	}
	kind := uint32(msgType) & 0xFF000000
	text := ""
	if msg != nil {
		text = windows.UTF16PtrToString(msg)
	}
	switch kind {
	case msiFatalExit, msiError:
		if t := strings.TrimSpace(text); t != "" {
			r.mu.Lock()
			r.lastError = t
			r.mu.Unlock()
		}
		return 0
	case msiFilesInUse:
		return idIgnore // replaced when Windows restarts
	case msiRMFilesInUse:
		return idOK // let Restart Manager close them
	}
	if r.cancelled.Load() && (kind == msiProgress || kind == msiActionStart || kind == msiActionData) {
		return idCancel
	}
	if state.message(kind, text) && r.update != nil {
		r.update(state.percent(), state.action)
	}
	if kind == msiProgress || kind == msiActionStart || kind == msiActionData {
		return idOK
	}
	return 0
}

// Install installs the MSI at path with the given properties and returns
// Windows Installer's result: 0, 3010 (restart needed), 1602 (cancelled)
// or an error code. It writes a verbose log to logPath. One install at a
// time.
func (r *msiRun) Install(path, properties, logPath string) uint32 {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	callbackOnce.Do(func() { callback = windows.NewCallback(handler) })
	state = msiProgressState{}
	current.Store(r)
	defer current.Store(nil)

	msiSetInternalUI.Call(installUILevelNone, 0)
	filter := uintptr(logFatalExit | logError | logWarning | logFilesInUse | logActionStart | logActionData | logProgress | logRMFilesInUse)
	msiSetExternalUIW.Call(callback, filter, 0)
	defer msiSetExternalUIW.Call(0, 0, 0)
	if logPath != "" {
		lp, err := windows.UTF16PtrFromString(logPath)
		if err == nil {
			msiEnableLogW.Call(logVerbose, uintptr(unsafe.Pointer(lp)), logFlush)
			defer msiEnableLogW.Call(0, 0, 0)
		}
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return uint32(windows.ERROR_INVALID_PARAMETER)
	}
	cmd, err := windows.UTF16PtrFromString(properties)
	if err != nil {
		return uint32(windows.ERROR_INVALID_PARAMETER)
	}
	code, _, _ := msiInstallProductW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(cmd)))
	return uint32(code)
}
