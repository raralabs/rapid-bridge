//go:build windows

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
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
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"rapid-bridge/pkg/handoff"
)

const serviceName = "RapidBridge"

type winSystem struct{}

func newSystem() system { return winSystem{} }

func (winSystem) Install() (*install, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\RapidBridge`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil, err
	}
	defer k.Close()
	get := func(name string) string { v, _, _ := k.GetStringValue(name); return v }
	inst := &install{Address: get("Address"), AccessKey: get("AccessKey"), Proxy: get("Proxy"), Home: get("Home"), Port: get("Port"),
		StartWithWindows: get("StartWithWindows") == "1"}
	if inst.Address == "" || inst.Home == "" {
		return nil, errors.New("incomplete registry settings")
	}
	return inst, nil
}

func (winSystem) ServiceState() string {
	m, err := mgr.Connect()
	if err != nil {
		return "missing"
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return "missing"
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return "missing"
	}
	switch st.State {
	case svc.Running:
		return "running"
	case svc.StartPending:
		return "starting"
	case svc.StopPending:
		return "stopping"
	default:
		return "stopped"
	}
}

func (winSystem) StartService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Start(); err != nil {
		return err
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil {
			return err
		}
		switch st.State {
		case svc.Running:
			return nil
		case svc.Stopped:
			return errors.New("it stopped again; see the log")
		}
		time.Sleep(300 * time.Millisecond)
	}
	return errors.New("it is taking too long to start")
}

// RunBridge runs rapid-bridge.exe without a console window.
func (s winSystem) RunBridge(home string, args ...string) ([]byte, error) {
	return s.RunBridgeInput(home, "", args...)
}

// RunBridgeInput is RunBridge with input on stdin. With no input, stdin is
// empty, so a prompt gets EOF instead of waiting.
func (winSystem) RunBridgeInput(home, input string, args ...string) ([]byte, error) {
	exe, err := bridgeExe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, append([]string{"--home", home}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.Stdin = strings.NewReader(input)
	if err := cmd.Run(); err != nil {
		if stdout.Len() == 0 && stderr.Len() > 0 {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, bytes.TrimSpace(lastBytes(stderr.Bytes(), 600)))
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// bridgeExe is rapid-bridge.exe in this program's folder, as installed, or
// else the service's: the installer runs a copy of Setup from a temporary
// folder.
func bridgeExe() (string, error) {
	if self, err := os.Executable(); err == nil {
		exe := filepath.Join(filepath.Dir(self), "rapid-bridge.exe")
		if _, err := os.Stat(exe); err == nil {
			return exe, nil
		}
	}
	return serviceExe()
}

// serviceExe is the program the RapidBridge service runs.
func serviceExe() (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+serviceName, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", errors.New("Rapid Bridge is not installed on this PC")
	}
	defer k.Close()
	image, _, err := k.GetStringValue("ImagePath")
	if err != nil {
		return "", err
	}
	image = strings.TrimSpace(image)
	if strings.HasPrefix(image, `"`) {
		if end := strings.Index(image[1:], `"`); end >= 0 {
			image = image[1 : end+1]
		}
	} else if i := strings.Index(strings.ToLower(image), ".exe"); i >= 0 {
		image = image[:i+4]
	}
	return image, nil
}

func lastBytes(b []byte, n int) []byte {
	if len(b) > n {
		return b[len(b)-n:]
	}
	return b
}

func (winSystem) Open(target string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

// SaveFirstBank writes the installer's first-bank result next to the
// bridge's settings. Values, not a subkey: "installer remove" deletes the
// key, which fails on a key with subkeys.
func (winSystem) SaveFirstBank(result, message, portal, bank, app string) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\RapidBridge`, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	for name, v := range map[string]string{
		"FirstBankResult": result, "FirstBankMessage": message,
		"FirstBankPortal": portal, "FirstBankBank": bank, "FirstBankApp": app,
	} {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	return nil
}

// SaveHandoff writes the downloads for the installer as the value
// SetupHandoff of HKLM\SOFTWARE\RapidBridge: only administrators can write
// it, and the installer's part that runs as the signed-in user can read it.
func (winSystem) SaveHandoff(value string) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\RapidBridge`, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue("SetupHandoff", value)
}

// downloadFolderSDDL: administrators and SYSTEM may do anything; users may
// read and delete what is there (0x1300a9: read, execute, delete), so the
// installer, running as the person signed in, can copy the files out and
// remove them, but no one else can put a file there.
const downloadFolderSDDL = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1300a9;;;BU)"

// MakeDownloadFolder makes a new folder in ProgramData, with a random name
// no one can have made first, for downloads the installer saves later.
func (winSystem) MakeDownloadFolder() (string, error) {
	pd, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return "", err
	}
	sd, err := windows.SecurityDescriptorFromString(downloadFolderSDDL)
	if err != nil {
		return "", err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	for i := 0; i < 5; i++ {
		b := make([]byte, 12)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		dir := filepath.Join(pd, handoff.FolderPrefix+hex.EncodeToString(b))
		p, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			return "", err
		}
		// CreateDirectory fails if the name exists, link or not.
		err = windows.CreateDirectory(p, sa)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return "", err
		}
	}
	return "", errors.New("no new folder could be made for the downloads")
}

// OpenAsUser opens a file through Explorer, so the program that opens it
// runs with the desktop's normal rights, not Setup's (see ShowInFolder).
func (winSystem) OpenAsUser(path string) error {
	exe := filepath.Join(os.Getenv("SystemRoot"), "explorer.exe")
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + exe + `" "` + path + `"`}
	return cmd.Start()
}

func (winSystem) Documents() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
}

// ShowInFolder runs Explorer, not the file itself: Setup runs as an
// administrator, and a program it opened would too. Explorer hands the
// window to the desktop's own Explorer, so what the person then opens from
// it runs with their normal rights.
func (winSystem) ShowInFolder(path string) error {
	exe := filepath.Join(os.Getenv("SystemRoot"), "explorer.exe")
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + exe + `" /select,"` + path + `"`}
	return cmd.Start()
}

// Per-user settings of this window, such as "Show key versions".
const userKey = `Software\RapidBridge\Setup`

func (winSystem) UserSetting(name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, userKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(name)
	return v
}

func (winSystem) SetUserSetting(name, value string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, userKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, value)
}
