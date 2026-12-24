//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The window's side of the helper, and the helper itself (see ops.go).
//
// They talk over a named pipe with a random name that takes one connection.
// The window checks that the process at the other end is the one it started,
// and the helper checks that the pipe belongs to this same program.

const pipePrefix = `\\.\pipe\RapidBridgeSetup-`

type helper struct {
	mu   sync.Mutex // one request at a time
	pipe *pipe
	dec  *json.Decoder

	state sync.Mutex
	up    bool
}

func (h *helper) running() bool {
	h.state.Lock()
	defer h.state.Unlock()
	return h.up
}

func (h *helper) setUp(on bool) {
	h.state.Lock()
	h.up = on
	h.state.Unlock()
}

// do has the helper do one op, starting it if needed: Windows then asks the
// person for permission, in front of owner.
func (h *helper) do(owner uintptr, op string, args opArgs, progress progressFunc) (opResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pipe == nil {
		p, err := startHelper(func(args []string) (windows.Handle, error) { return startElevated(owner, args) })
		if err != nil {
			return opResult{}, err
		}
		h.pipe, h.dec = p, json.NewDecoder(p)
		h.setUp(true)
	}
	r, err := askHelper(json.NewEncoder(h.pipe), h.dec, helperRequest{Op: op, Args: args}, progress)
	if err != nil {
		h.pipe.Close()
		h.pipe, h.dec = nil, nil
		h.setUp(false)
		return opResult{}, fmt.Errorf("The part of Rapid Bridge that makes changes stopped. Try again.\n\nTechnical detail: %v", err)
	}
	if r.Error != "" {
		return opResult{}, errors.New(r.Error)
	}
	return r.Result, nil
}

// startHelper starts the helper with launch and waits until it has
// connected.
func startHelper(launch func(args []string) (windows.Handle, error)) (*pipe, error) {
	p, name, err := newPipe()
	if err != nil {
		return nil, err
	}
	proc, err := launch([]string{"--helper", name})
	if err != nil {
		p.Close()
		return nil, err
	}
	defer windows.CloseHandle(proc)

	connected := make(chan error, 1)
	go func() {
		err := windows.ConnectNamedPipe(p.h, nil)
		if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			err = nil
		}
		connected <- err
	}()
	ended := make(chan struct{})
	go func() {
		windows.WaitForSingleObject(proc, windows.INFINITE)
		close(ended)
	}()
	select {
	case err = <-connected:
	case <-ended:
		// It ended without connecting. Connecting here ends the wait above.
		if c, cerr := dialPipe(name); cerr == nil {
			c.Close()
		}
		<-connected
		err = errors.New("the helper ended at once")
	}
	if err == nil {
		var client uint32
		var want uint32
		if want, err = windows.GetProcessId(proc); err == nil {
			if err = windows.GetNamedPipeClientProcessId(p.h, &client); err == nil && client != want {
				err = errors.New("another program answered")
			}
		}
	}
	if err != nil {
		p.Close()
		return nil, fmt.Errorf("The part of Rapid Bridge that makes changes could not start.\n\nTechnical detail: %v", err)
	}
	return p, nil
}

// runHelper is this program started with --helper: it does what the window
// asks until the window closes.
func runHelper(name, version string) error {
	if !strings.HasPrefix(name, pipePrefix) {
		return errors.New("not a Rapid Bridge Setup pipe")
	}
	p, err := dialPipe(name)
	if err != nil {
		return err
	}
	defer p.Close()
	var server uint32
	if err := windows.GetNamedPipeServerProcessId(p.h, &server); err != nil {
		return err
	}
	theirs, err := processPath(server)
	if err != nil {
		return err
	}
	ours, err := processPath(windows.GetCurrentProcessId())
	if err != nil {
		return err
	}
	if !strings.EqualFold(theirs, ours) {
		return errors.New("the pipe belongs to another program")
	}
	if err := serveHelper(NewApp(newSystem(), version), p); !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func processPath(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// pipe is one end of a named pipe, read and written in turns.
type pipe struct{ h windows.Handle }

// newPipe makes the pipe. Only this person and administrators can open it:
// the helper may run as another account, whose password was typed.
func newPipe() (*pipe, string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, "", err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + user.User.Sid.String() + ")(A;;GA;;;BA)")
	if err != nil {
		return nil, "", err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	name := pipePrefix + randomHex()
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, "", err
	}
	h, err := windows.CreateNamedPipe(n, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 64<<10, 64<<10, 0, sa)
	if err != nil {
		return nil, "", err
	}
	return &pipe{h}, name, nil
}

// dialPipe opens the other end. The pipe's owner may see who connects but
// not act as them.
func dialPipe(name string) (*pipe, error) {
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(n, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return nil, err
	}
	return &pipe{h}, nil
}

func (p *pipe) Read(b []byte) (int, error) {
	var n uint32
	err := windows.ReadFile(p.h, b, &n, nil)
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || (err == nil && n == 0 && len(b) > 0) {
		return 0, io.EOF
	}
	return int(n), err
}

func (p *pipe) Write(b []byte) (int, error) {
	done := 0
	for done < len(b) {
		var n uint32
		if err := windows.WriteFile(p.h, b[done:], &n, nil); err != nil {
			return done, err
		}
		done += int(n)
	}
	return done, nil
}

func (p *pipe) Close() error { return windows.CloseHandle(p.h) }

func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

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

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// startElevated starts this program again with administrator rights, which
// Windows asks the person for. errRefused if they say no.
func startElevated(owner uintptr, args []string) (windows.Handle, error) {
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
	// The shell wants COM on the thread that calls it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE) == nil {
		defer windows.CoUninitialize()
	}
	const noCloseProcess, noAsync = 0x40, 0x100
	info := shellExecuteInfo{fMask: noCloseProcess | noAsync, hwnd: owner, lpVerb: verb, lpFile: file, lpParameters: params, nShow: windows.SW_SHOWNORMAL}
	info.cbSize = uint32(unsafe.Sizeof(info))
	if r, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return 0, errRefused
		}
		return 0, err
	}
	return info.hProcess, nil
}
