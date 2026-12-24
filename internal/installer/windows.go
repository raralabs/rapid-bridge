//go:build windows

package installer

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"rapid-bridge/pkg/config"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// RegistryKey is where the installer publishes the bridge's address and
// access key for programs on this machine. Every local user can read it, so
// every local user can call the bridge; the data folder with the keys is for
// administrators and the service only.
const RegistryKey = `SOFTWARE\RapidBridge`

// Options for Configure.
type Options struct {
	Home        string // the data folder, e.g. C:\ProgramData\RapidBridge
	ServiceName string // the Windows service, which runs as NT SERVICE\<name>
	Port        int
	Proxy       string // empty: connect to the bank directly
	// StartWithWindows: nil keeps the current choice (off on a new install).
	StartWithWindows *bool
	Out              io.Writer
}

// The service's permissions: SYSTEM and administrators as Windows sets them,
// and signed-in users (INTERACTIVE) may also start and stop it, so a program
// such as a spreadsheet can start the bridge without administrator rights.
// They still can't change or delete it, or read its data folder.
const serviceSDDL = "D:(A;;CCLCSWRPWPDTLOCRRC;;;SY)(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;BA)(A;;CCLCSWRPWPLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)"

// Configure creates or updates the data folder, certificate, access key and
// settings, trusts the certificate, publishes the address and access key in
// the registry, sets how the service starts and who may start it, and
// restarts the service if it is running.
func Configure(o Options) error {
	if err := secureHome(o.Home, o.ServiceName); err != nil {
		return fmt.Errorf("securing %s: %w", o.Home, err)
	}
	if err := os.Chdir(o.Home); err != nil {
		return err
	}
	res, err := configureMachineHome(machineSettings{Port: o.Port, Proxy: o.Proxy}, time.Now())
	if err != nil {
		return err
	}
	// Files written above inherit the folder's permissions; reset once more
	// in case an existing file had its own.
	if err := secureHome(o.Home, o.ServiceName); err != nil {
		return fmt.Errorf("securing %s: %w", o.Home, err)
	}
	fmt.Fprintln(o.Out, "Settings written to", filepath.Join(o.Home, ".env"))

	if err := certutil("-f", "-addstore", "Root", res.CertFile); err != nil {
		return fmt.Errorf("trusting the certificate: %w", err)
	}
	fmt.Fprintln(o.Out, "Certificate trusted:", res.Thumbprint)
	if res.OldThumbprint != "" && res.OldThumbprint != res.Thumbprint {
		_ = certutil("-delstore", "Root", res.OldThumbprint)
		fmt.Fprintln(o.Out, "Old certificate removed:", res.OldThumbprint)
	}

	start := StartsWithWindows()
	if o.StartWithWindows != nil {
		start = *o.StartWithWindows
	}

	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, RegistryKey, registry.ALL_ACCESS|registry.WOW64_64KEY)
	if err != nil {
		return fmt.Errorf("registry: %w", err)
	}
	defer k.Close()
	for name, value := range map[string]string{
		"StartWithWindows": boolSetting(start),
		"Port":             fmt.Sprint(res.Port),
		"Address":          res.Address,
		"AccessKey":        res.AccessKey,
		"CertThumbprint":   res.Thumbprint,
		"Home":             o.Home,
		"Proxy":            res.ProxyDisplay,
	} {
		if err := k.SetStringValue(name, value); err != nil {
			return fmt.Errorf("registry %s: %w", name, err)
		}
	}
	fmt.Fprintln(o.Out, `Registry updated: HKLM\`+RegistryKey)

	if found, err := configureService(o.ServiceName, start); err != nil {
		return err
	} else if found {
		fmt.Fprintln(o.Out, startupText(start))
	}

	// On Change and Repair the service is already running with the old
	// settings. On a new install it doesn't exist yet.
	restarted, err := restartServiceIfRunning(o.ServiceName, o.Home)
	if err != nil {
		return err
	}
	if restarted {
		fmt.Fprintln(o.Out, "Service restarted")
	}
	return nil
}

// SetStartup sets whether the service starts with Windows, without touching
// the other settings or restarting it.
func SetStartup(serviceName string, withWindows bool, out io.Writer) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, RegistryKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return fmt.Errorf("Rapid Bridge is not set up on this PC (registry: %w)", err)
	}
	defer k.Close()
	found, err := configureService(serviceName, withWindows)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("the %s service is not installed", serviceName)
	}
	if err := k.SetStringValue("StartWithWindows", boolSetting(withWindows)); err != nil {
		return fmt.Errorf("registry StartWithWindows: %w", err)
	}
	fmt.Fprintln(out, startupText(withWindows))
	return nil
}

// StartsWithWindows is the saved choice; false when there is none.
func StartsWithWindows() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, RegistryKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("StartWithWindows")
	return v == "1"
}

// "1" or "": the installer's START_WITH_WINDOWS property reads this value,
// and an empty property is an unticked box.
func boolSetting(on bool) string {
	if on {
		return "1"
	}
	return ""
}

func startupText(on bool) string {
	if on {
		return "The service starts with Windows"
	}
	return "The service starts only when a program or a person starts it"
}

// configureService sets the start type and the permissions above. found is
// false when the service doesn't exist, e.g. "installer configure" run by
// hand before the installer.
func configureService(name string, withWindows bool) (found bool, err error) {
	m, err := mgr.Connect()
	if err != nil {
		return false, err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return false, nil
	}
	defer s.Close()
	startType := uint32(windows.SERVICE_DEMAND_START)
	if withWindows {
		startType = windows.SERVICE_AUTO_START
	}
	// Only the start type changes; the account, path and the rest stay.
	nc := uint32(windows.SERVICE_NO_CHANGE)
	if err := windows.ChangeServiceConfig(s.Handle, nc, startType, nc, nil, nil, nil, nil, nil, nil, nil); err != nil {
		return true, fmt.Errorf("setting how %s starts: %w", name, err)
	}
	sd, err := windows.SecurityDescriptorFromString(serviceSDDL)
	if err != nil {
		return true, err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return true, err
	}
	if err := windows.SetSecurityInfo(s.Handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		return true, fmt.Errorf("setting who may start %s: %w", name, err)
	}
	return true, nil
}

// Verify checks that the bridge in home answers over HTTPS with a
// certificate Windows trusts. The installer starts the service for this
// check; afterwards Verify stops it again, so it runs only when someone
// starts it, unless it starts with Windows or keepRunning is set: it was
// running before an upgrade, Change or Repair.
func Verify(home, serviceName string, keepRunning bool, out io.Writer) error {
	if err := verify(home, out); err != nil {
		return err
	}
	if keepRunning || StartsWithWindows() {
		return nil
	}
	if err := stopService(serviceName, home); err != nil {
		return err
	}
	fmt.Fprintln(out, "Stopped", serviceName, "until it is started")
	return nil
}

func verify(home string, out io.Writer) error {
	if err := os.Chdir(home); err != nil {
		return err
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	port, err := portFromAddress(cfg.ServerPort)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// The default TLS settings verify the certificate through Windows' root
	// store, as other programs on the machine do.
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	address := fmt.Sprintf("https://127.0.0.1:%d", port)
	if err := verifyBridge(ctx, client, address, cfg.AccessKey); err != nil {
		return err
	}
	fmt.Fprintln(out, "The bridge answers at", address)
	return nil
}

// Remove takes the certificate out of Windows' trusted roots and deletes the
// registry settings. The data folder stays: its keys are registered at the
// bank.
func Remove(out io.Writer) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, RegistryKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		fmt.Fprintln(out, "Nothing to remove")
		return nil
	}
	if err != nil {
		return err
	}
	thumb, _, _ := k.GetStringValue("CertThumbprint")
	k.Close()
	if thumb != "" {
		if err := certutil("-delstore", "Root", thumb); err != nil {
			fmt.Fprintln(out, "Certificate", thumb, "was not in the root store")
		} else {
			fmt.Fprintln(out, "Certificate removed:", thumb)
		}
	}
	// DeleteKey uses the default view; a 64-bit process's default view is
	// the 64-bit one, as used above.
	if err := registry.DeleteKey(registry.LOCAL_MACHINE, RegistryKey); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	fmt.Fprintln(out, `Registry settings removed: HKLM\`+RegistryKey)
	return nil
}

func certutil(args ...string) error {
	out, err := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "certutil.exe"), args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("certutil %v: %w: %s", args, err, out)
	}
	return nil
}

// serviceSID is the SID of NT SERVICE\<name>, the virtual account the service
// runs as. Windows derives it from the name alone, so it is known before the
// service exists: S-1-5-80 followed by the SHA-1 of the upper-case name in
// UTF-16LE, as five little-endian numbers.
func serviceSID(name string) string {
	u := utf16.Encode([]rune(strings.ToUpper(name)))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	sum := sha1.Sum(b)
	sid := "S-1-5-80"
	for i := 0; i < 5; i++ {
		sid += fmt.Sprintf("-%d", binary.LittleEndian.Uint32(sum[4*i:]))
	}
	return sid
}

// secureHome creates the data folder and limits it to SYSTEM and
// administrators, who may change everything, and the service account, which
// may read everything and write only the log folder. If someone else created
// the folder or files in it before the install (ProgramData lets every user
// do that), their ownership and permissions are reset. Links are refused,
// because following one could change the permissions of files elsewhere.
func secureHome(home, serviceName string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	if fi, err := os.Lstat(home); err != nil {
		return err
	} else if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is a link or not a folder; remove it and run the installer again", home)
	}
	for _, p := range []string{"SeTakeOwnershipPrivilege", "SeRestorePrivilege"} {
		_ = enablePrivilege(p)
	}

	svcSID := serviceSID(serviceName)
	// Owner Administrators; not inherited from ProgramData, whose default
	// lets every user create files. The service gets read and execute
	// (0x1200a9): without "traverse" it can't make the folder its current
	// directory (--home) and exits before it reports to Windows.
	rootSD, err := windows.SecurityDescriptorFromString("O:BAD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;" + svcSID + ")")
	if err != nil {
		return err
	}
	owner, _, err := rootSD.Owner()
	if err != nil {
		return err
	}
	rootDACL, _, err := rootSD.DACL()
	if err != nil {
		return err
	}
	// An empty DACL that is not protected: the entry keeps only what it
	// inherits from the folder.
	childSD, err := windows.SecurityDescriptorFromString("D:")
	if err != nil {
		return err
	}
	childDACL, _, err := childSD.DACL()
	if err != nil {
		return err
	}
	// The log folder adds "modify" for the service on top of what it
	// inherits.
	logSD, err := windows.SecurityDescriptorFromString("D:(A;OICI;0x1301bf;;;" + svcSID + ")")
	if err != nil {
		return err
	}
	logDACL, _, err := logSD.DACL()
	if err != nil {
		return err
	}
	logDir := filepath.Join(home, filepath.Dir(machineLogFile))
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}

	return filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if path != home {
			if d != nil && d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
				return fmt.Errorf("%s is a link; remove it and run the installer again", path)
			}
		}
		// Owner first: as owner, Administrators may then rewrite the DACL
		// even if someone else's entries deny it.
		if serr := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, owner, nil, nil, nil); serr != nil {
			return fmt.Errorf("%s: owner: %w", path, serr)
		}
		var serr error
		switch {
		case path == home:
			serr = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
				windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, rootDACL, nil)
		case path == logDir:
			serr = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
				windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, logDACL, nil)
		default:
			serr = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
				windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, childDACL, nil)
		}
		if serr != nil {
			return fmt.Errorf("%s: permissions: %w", path, serr)
		}
		// Report a walk error only now: after the reset above, the folder
		// can usually be read.
		return err
	})
}

func enablePrivilege(name string) error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid); err != nil {
		return err
	}
	tp := windows.Tokenprivileges{PrivilegeCount: 1}
	tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
	return windows.AdjustTokenPrivileges(token, false, &tp, 0, nil, nil)
}

func restartServiceIfRunning(name, home string) (bool, error) {
	m, err := mgr.Connect()
	if err != nil {
		return false, err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return false, nil // not installed yet
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil || st.State != svc.Running {
		return false, err
	}
	if _, err := s.Control(svc.Stop); err != nil {
		return false, fmt.Errorf("stopping %s: %w", name, err)
	}
	if err := waitService(s, svc.Stopped, 30*time.Second, home); err != nil {
		return false, err
	}
	if err := s.Start(); err != nil {
		return false, fmt.Errorf("starting %s: %w", name, err)
	}
	return true, waitService(s, svc.Running, 30*time.Second, home)
}

// stopService stops the service if it is running and waits until it has.
func stopService(name, home string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return fmt.Errorf("opening %s: %w", name, err)
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil || st.State == svc.Stopped {
		return err
	}
	if st.State != svc.StopPending {
		if _, err := s.Control(svc.Stop); err != nil {
			return fmt.Errorf("stopping %s: %w", name, err)
		}
	}
	return waitService(s, svc.Stopped, 30*time.Second, home)
}

func waitService(s *mgr.Service, want svc.State, timeout time.Duration, home string) error {
	deadline := time.Now().Add(timeout)
	for {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == want {
			return nil
		}
		if want == svc.Running && st.State == svc.Stopped {
			return fmt.Errorf("the service stopped while starting; see %s", filepath.Join(home, machineLogFile))
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the service did not reach state %d in %s", want, timeout)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
