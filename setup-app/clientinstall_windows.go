//go:build windows

package main

import (
	"debug/pe"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (winSystem) Signature(path string) (signature, error) { return fileSignature(path) }

// RunClientInstaller works on a copy in a folder only administrators can
// write to, and waits until the installer has ended.
func (winSystem) RunClientInstaller(q clientInstaller) (uint32, error) {
	dir, err := makeAdminFolder("RapidBridge-client-", "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return 0, err
	}
	path := filepath.Join(dir, filepath.Base(q.Path))
	defer func() {
		// A virus scanner may still have it open for a moment.
		for i := 0; i < 20; i++ {
			if err := os.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		os.Remove(dir)
	}()
	if err := copyChecked(q.Path, path, q.SHA256); err != nil {
		return 0, err
	}
	sig, err := fileSignature(path)
	if err := checkSignature(sig, err, q.Unsigned); err != nil {
		return 0, err
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(path)
	if strings.EqualFold(filepath.Ext(path), ".msi") {
		cmd = exec.Command(filepath.Join(sys, "msiexec.exe"), "/i", path)
	}
	cmd.Dir = sys
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return uint32(exit.ExitCode()), nil
	}
	if err != nil {
		return 0, fmt.Errorf("The installer could not be started.\n\nTechnical detail: %v", err)
	}
	return 0, nil
}

var (
	wintrustDLL       = windows.NewLazySystemDLL("wintrust.dll")
	provDataFromState = wintrustDLL.NewProc("WTHelperProvDataFromStateData")
	provSigner        = wintrustDLL.NewProc("WTHelperGetProvSignerFromChain")
	provCert          = wintrustDLL.NewProc("WTHelperGetProvCertFromChain")
)

// fileSignature asks Windows whether it trusts the file's Authenticode
// signature, and reads who signed from the chain it checked. An error means
// there is a signature and Windows doesn't trust it, or it couldn't tell.
func fileSignature(path string) (signature, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return signature{}, err
	}
	file := windows.WinTrustFileInfo{FilePath: name}
	file.Size = uint32(unsafe.Sizeof(file))
	data := windows.WinTrustData{
		UIChoice: windows.WTD_UI_NONE, RevocationChecks: windows.WTD_REVOKE_WHOLECHAIN, UnionChoice: windows.WTD_CHOICE_FILE,
		StateAction: windows.WTD_STATEACTION_VERIFY, FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
	}
	data.Size = uint32(unsafe.Sizeof(data))
	none := windows.InvalidHWND
	verr := windows.WinVerifyTrustEx(none, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	defer func() {
		data.StateAction = windows.WTD_STATEACTION_CLOSE
		windows.WinVerifyTrustEx(none, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	}()
	if verr != nil {
		// "No signature" is also Windows' answer for some it can't read, so
		// the file itself must have none.
		if errors.Is(verr, windows.Errno(windows.TRUST_E_NOSIGNATURE)) && noSignatureIn(path) {
			return signature{}, nil
		}
		return signature{Signed: true}, verr
	}
	bad := errors.New("the signer's certificate could not be read")
	pd, _, _ := provDataFromState.Call(uintptr(data.StateData))
	if pd == 0 {
		return signature{Signed: true}, bad
	}
	sgnr, _, _ := provSigner.Call(pd, 0, 0, 0)
	if sgnr == 0 {
		return signature{Signed: true}, bad
	}
	pc, _, _ := provCert.Call(sgnr, 0)
	if pc == 0 {
		return signature{Signed: true}, bad
	}
	// CRYPT_PROVIDER_CERT: DWORD cbStruct, then PCCERT_CONTEXT pCert.
	cert := *(**windows.CertContext)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&pc)), unsafe.Sizeof(uintptr(0))))
	oid := []byte("2.5.4.10\x00") // the organisation
	buf := make([]uint16, 256)
	n := windows.CertGetNameString(cert, windows.CERT_NAME_ATTR_TYPE, 0, unsafe.Pointer(&oid[0]), &buf[0], uint32(len(buf)))
	if n <= 1 {
		return signature{Signed: true}, bad
	}
	return signature{Signed: true, Signer: windows.UTF16ToString(buf[:n])}, nil
}

// noSignatureIn is whether an .exe's certificate table is empty. Any other
// file counts as signed, so an unsigned .msi is never let through.
func noSignatureIn(path string) bool {
	f, err := pe.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var dirs []pe.DataDirectory
	switch h := f.OptionalHeader.(type) {
	case *pe.OptionalHeader32:
		dirs = h.DataDirectory[:]
	case *pe.OptionalHeader64:
		dirs = h.DataDirectory[:]
	}
	return len(dirs) > pe.IMAGE_DIRECTORY_ENTRY_SECURITY && dirs[pe.IMAGE_DIRECTORY_ENTRY_SECURITY] == pe.DataDirectory{}
}
