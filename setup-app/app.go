package main

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rapid-bridge/pkg/handoff"
)

// install is what the installer published in HKLM\SOFTWARE\RapidBridge.
type install struct {
	Address   string
	AccessKey string
	Proxy     string // without its password
	Home      string
	Port      string
	// StartWithWindows: the service starts with Windows, not only when a
	// program or a person starts it.
	StartWithWindows bool
}

// system is what Setup needs from Windows: the install, the service and
// the bridge.
type system interface {
	Install() (*install, error)
	ServiceState() string
	StartService() error
	// RunBridge runs rapid-bridge.exe with --home and returns its stdout.
	RunBridge(home string, args ...string) ([]byte, error)
	// RunBridgeInput is RunBridge with input on stdin.
	RunBridgeInput(home, input string, args ...string) ([]byte, error)
	Open(target string) error
	// SaveFirstBank records the installer's first-bank result where the
	// installer's last page reads it.
	SaveFirstBank(result, message, portal, bank, app string) error
	UserSetting(name string) string
	SetUserSetting(name, value string) error
	// Documents is the signed-in user's Documents folder.
	Documents() (string, error)
	// ShowInFolder opens Explorer on the folder holding path, with the
	// file selected.
	ShowInFolder(path string) error
	// SaveHandoff records, for the installer, the downloads to save once
	// Setup closes (see App.Handoff).
	SaveHandoff(value string) error
	// MakeDownloadFolder makes a new folder for those downloads, which
	// only administrators can write to.
	MakeDownloadFolder() (string, error)
	// OpenAsUser opens a file with the desktop's normal rights.
	OpenAsUser(path string) error
}

// App holds what the window does, without any window code.
type App struct {
	sys     system
	version string
	now     func() time.Time
}

func NewApp(sys system, version string) *App {
	return &App{sys: sys, version: version, now: time.Now}
}

// Status reads the bridge's state and setup for the main window. The setup
// is read from the data folder, so it shows and changes while the service is
// stopped: the service reads the same files on every request.
func (a *App) Status() Status {
	st := Status{Banks: []Bank{}, Apps: []Application{}}
	st.Bridge.Version = a.version
	inst, err := a.sys.Install()
	if err != nil {
		st.Bridge.State = "missing"
		st.Problem = "Rapid Bridge is not installed on this PC. Run the Rapid Bridge installer first."
		return st
	}
	st.Bridge.Installed = true
	st.Bridge.Address, st.Bridge.Proxy, st.Bridge.Home, st.Bridge.Port = inst.Address, inst.Proxy, inst.Home, inst.Port
	st.Bridge.StartWithWindows = inst.StartWithWindows
	st.Bridge.State = a.sys.ServiceState()
	if st.Bridge.State != "running" {
		st.Bridge.LastError = lastLogError(filepath.Join(inst.Home, "logs", "bridge.log"))
	}
	report, err := a.readSetup(inst.Home)
	if err != nil {
		st.Problem = "The setup on this PC could not be read.\n\nTechnical detail: " + err.Error()
		return st
	}
	st.Banks, st.Apps = buildStatus(report, a.now())
	return st
}

// readSetup runs "rapid-bridge status --json", which prints what
// GET /api/v1/setup returns without needing the service.
func (a *App) readSetup(home string) (*setupReport, error) {
	out, err := a.sys.RunBridge(home, "status", "--json")
	if err != nil {
		return nil, errors.New(bridgeError(out, err))
	}
	var r setupReport
	if err := json.Unmarshal(lastJSON(out), &r); err != nil {
		return nil, fmt.Errorf("the bridge's answer could not be read: %w", err)
	}
	return &r, nil
}

func (st *Status) bank(slug string) *Bank {
	for i := range st.Banks {
		if strings.EqualFold(st.Banks[i].Slug, slug) {
			return &st.Banks[i]
		}
	}
	return nil
}

func (st *Status) app(slug string) *Application {
	for i := range st.Apps {
		if st.Apps[i].Slug == slug {
			return &st.Apps[i]
		}
	}
	return nil
}

// ready reports whether the setup can be changed: Rapid Bridge is installed
// and its setup could be read. The service need not run; the changes are
// made by rapid-bridge.exe and the service picks them up on its next request.
func (st *Status) ready() error {
	if st.Problem != "" {
		return errors.New(st.Problem)
	}
	return nil
}

// errAlreadyAdded is returned by AddBank when the bank is already there.
var errAlreadyAdded = errors.New("already added")

// AddBank registers a bank and fetches its public keys. apiURL and
// connectURL are empty unless Advanced on the Add bank page was used.
func (a *App) AddBank(portal, code, apiURL, connectURL string) (*Bank, error) {
	code = strings.TrimSpace(code)
	if !validSlug(code) {
		return nil, errors.New("The bank code can contain only letters, digits, dots, dashes and underscores.")
	}
	rapidURL, rapidAPIURL, err := portalURLs(portal)
	if apiURL != "" || connectURL != "" {
		if rapidURL, err = checkURL(apiURL, "The portal API address"); err != nil {
			return nil, err
		}
		if rapidAPIURL, err = checkURL(connectURL, "The Rapid API address"); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	st := a.Status()
	if err := st.ready(); err != nil {
		return nil, err
	}
	if b := st.bank(code); b != nil {
		return b, fmt.Errorf("%s is already added: %w", b.Slug, errAlreadyAdded)
	}
	out, err := a.sys.RunBridge(st.Bridge.Home, "init", "bank", "--slug", code, "--rapidUrl", rapidURL, "--rapidAPIUrl", rapidAPIURL, "--fetch", "--overwrite", "--json")
	if err != nil {
		detail := bridgeError(out, err)
		return nil, fmt.Errorf("%s\n\nTechnical detail: %s", friendlyFetchError(detail, portalHost(rapidURL)), detail)
	}
	return &Bank{Slug: code, Portal: portalHost(rapidURL), PortalBase: portalBase(rapidURL), RapidURL: rapidURL, RapidAPIURL: rapidAPIURL, HasKeys: true}, nil
}

// errAppExists is returned by AddApplication when the application already
// has keys on this PC.
var errAppExists = errors.New("application exists")

// AddApplication makes keys for an application. They are uploaded to each
// bank afterwards.
func (a *App) AddApplication(slug string, days int) (*Keys, error) {
	slug = strings.TrimSpace(slug)
	if !validSlug(slug) {
		return nil, errors.New("The application slug can contain only letters, digits, dots, dashes and underscores. Copy it from the application's page in the portal.")
	}
	st := a.Status()
	if err := st.ready(); err != nil {
		return nil, err
	}
	if st.app(slug) != nil {
		return nil, fmt.Errorf("This application already has keys on this PC. Use Renew keys to make new ones: %w", errAppExists)
	}
	return a.makeKeys(st.Bridge.Home, slug, days, false)
}

// RenewKeys makes a new key version. The old one keeps working until the
// new one is uploaded.
func (a *App) RenewKeys(slug string, days int) (*Keys, error) {
	st := a.Status()
	if err := st.ready(); err != nil {
		return nil, err
	}
	if st.app(slug) == nil {
		return nil, errors.New("This application has no keys on this PC.")
	}
	return a.makeKeys(st.Bridge.Home, slug, days, true)
}

// KeysFor makes keys for a program from the directory, whose client ID is
// its application slug, or returns the ones it already has: the wizard may
// be run again, or gone back through.
func (a *App) KeysFor(clientID string) (*Keys, error) {
	k, err := a.AddApplication(clientID, defaultKeyDays)
	if errors.Is(err, errAppExists) {
		return a.ShowKeys(clientID)
	}
	return k, err
}

// Handoff records the downloads for the installer, which saves them into
// the Documents folder of the person signed in (see package handoff).
func (a *App) Handoff(h *handoff.Handoff) error {
	v, err := h.Encode()
	if err != nil {
		return err
	}
	return a.sys.SaveHandoff(v)
}

func (a *App) makeKeys(home string, slug string, days int, renew bool) (*Keys, error) {
	if days < 1 || days > 365 {
		return nil, errors.New("Keys can be valid for 1 to 365 days.")
	}
	args := []string{"init", "app", "--slug", slug, "--generate", "--valid-days", strconv.Itoa(days), "--json"}
	if renew {
		args = append(args, "--new-keys")
	}
	out, err := a.sys.RunBridge(home, args...)
	if err != nil {
		return nil, fmt.Errorf("The keys could not be made.\n\nTechnical detail: %s", bridgeError(out, err))
	}
	var r struct {
		KeyVersion            string    `json:"key_version"`
		RSAKeysValidUntil     time.Time `json:"rsa_keys_valid_until"`
		Ed25519KeysValidUntil time.Time `json:"ed25519_keys_valid_until"`
		RSAPublicKey          string    `json:"rsa_public_key"`
		Ed25519PublicKey      string    `json:"ed25519_public_key"`
	}
	if err := json.Unmarshal(lastJSON(out), &r); err != nil {
		return nil, fmt.Errorf("The bridge's answer could not be read: %w", err)
	}
	until := r.RSAKeysValidUntil
	if r.Ed25519KeysValidUntil.Before(until) {
		until = r.Ed25519KeysValidUntil
	}
	k := &Keys{
		Slug: slug, KeyVersion: r.KeyVersion,
		Ed25519: strings.TrimSpace(r.Ed25519PublicKey), RSA: strings.TrimSpace(r.RSAPublicKey),
		ValidUntil: until.In(a.now().Location()).Format(time.DateOnly), Until: until,
	}
	return k, nil
}

// setBank chooses the bank the keys are uploaded to; nil for none.
func (k *Keys) setBank(b *Bank) {
	if b == nil {
		k.Bank, k.Portal, k.PortalBase = "", "", ""
		return
	}
	k.Bank, k.Portal, k.PortalBase = b.Slug, b.Portal, b.PortalBase
}

// ShowKeys returns the newest public keys of an application again.
func (a *App) ShowKeys(slug string) (*Keys, error) {
	st := a.Status()
	if err := st.ready(); err != nil {
		return nil, err
	}
	found := st.app(slug)
	if found == nil || !validSlug(slug) || !validSlug(found.KeyVersion) {
		return nil, errors.New("This application has no keys on this PC.")
	}
	dir := filepath.Join(st.Bridge.Home, "_rapid_bridge_data", "application", slug, found.KeyVersion)
	ed, err := os.ReadFile(filepath.Join(dir, "ed25519_public_key.pem"))
	if err != nil {
		return nil, fmt.Errorf("The public keys could not be read: %w", err)
	}
	rsa, err := os.ReadFile(filepath.Join(dir, "rsa_public_key.pem"))
	if err != nil {
		return nil, fmt.Errorf("The public keys could not be read: %w", err)
	}
	k := &Keys{
		Slug: slug, KeyVersion: found.KeyVersion,
		Ed25519: strings.TrimSpace(string(ed)), RSA: strings.TrimSpace(string(rsa)),
		ValidUntil: found.ValidUntil, Until: found.Until,
	}
	return k, nil
}

func keysFileName(k Keys) string {
	s := k.Slug
	if len(s) > 8 {
		s = s[:8]
	}
	return strings.Join(strings.Fields(fmt.Sprintf("Rapid keys %s %s", k.Bank, s)), " ") + ".txt"
}

func (a *App) StartService() error {
	if err := a.sys.StartService(); err != nil {
		return fmt.Errorf("The service did not start: %v", err)
	}
	return nil
}

func (a *App) OpenLog() error {
	inst, err := a.sys.Install()
	if err != nil {
		return err
	}
	return a.sys.Open(filepath.Join(inst.Home, "logs", "bridge.log"))
}

func (a *App) OpenDataFolder() error {
	inst, err := a.sys.Install()
	if err != nil {
		return err
	}
	return a.sys.Open(inst.Home)
}

// CertificateExpiry is the expiry date of the bridge's HTTPS certificate.
func (a *App) CertificateExpiry(home string) string {
	b, err := os.ReadFile(filepath.Join(home, "certs", "bridge.crt"))
	if err != nil {
		return "not found"
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return "unreadable"
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "unreadable"
	}
	return c.NotAfter.In(a.now().Location()).Format(time.DateOnly)
}

// Configure changes the port and proxy, as the installer's Advanced window
// does: the bridge rewrites its settings and restarts the service. proxy is
// "" for a direct connection.
func (a *App) Configure(port int, proxy string) error {
	inst, err := a.sys.Install()
	if err != nil {
		return err
	}
	if strconv.Itoa(port) != inst.Port && !portFree(port) {
		return fmt.Errorf("Another program is using port %d, or Windows has reserved it. Choose another, for example 18443.", port)
	}
	// The proxy may hold a password: stdin keeps it off the command line.
	out, err := a.sys.RunBridgeInput(inst.Home, proxy+"\n", "installer", "configure", "--port", strconv.Itoa(port), "--proxy-stdin")
	if err != nil {
		return fmt.Errorf("The settings could not be changed.\n\nTechnical detail: %s", strings.TrimSpace(firstLine(bridgeError(out, err))))
	}
	return nil
}

// SetStartWithWindows sets whether the service starts with Windows. It
// doesn't start or stop it now.
func (a *App) SetStartWithWindows(on bool) error {
	inst, err := a.sys.Install()
	if err != nil {
		return err
	}
	out, err := a.sys.RunBridge(inst.Home, "installer", "startup", "--start-with-windows="+strconv.FormatBool(on))
	if err != nil {
		return fmt.Errorf("How Rapid Bridge starts could not be changed.\n\nTechnical detail: %s", strings.TrimSpace(firstLine(bridgeError(out, err))))
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// portFree reports whether nothing listens on 127.0.0.1:port.
func portFree(port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// FirstBank is the installer's optional step, run without a window after the
// service has started: add the bank and the application with one year of
// keys. An already added bank or application counts as done. The result
// goes where the installer's last page reads it.
func (a *App) FirstBank(portal, bank, app string) error {
	err := a.firstBank(portal, bank, app)
	result, message := "ok", ""
	if err != nil {
		result, message = "error", firstParagraph(err.Error())
	}
	if serr := a.sys.SaveFirstBank(result, message, portal, bank, app); serr != nil && err == nil {
		err = serr
	}
	return err
}

func (a *App) firstBank(portal, bank, app string) error {
	if _, err := a.AddBank(portal, bank, "", ""); err != nil && !errors.Is(err, errAlreadyAdded) {
		return err
	}
	if _, err := a.AddApplication(app, defaultKeyDays); err != nil && !errors.Is(err, errAppExists) {
		return err
	}
	return nil
}

// firstParagraph drops "Technical detail: ..." from a message.
func firstParagraph(s string) string {
	if i := strings.Index(s, "\n\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// lastLogError returns the reason from the last error line of the
// bridge's log, e.g. "cannot listen on 127.0.0.1:18443 (...)". It is empty
// when the bridge last stopped normally: the service doesn't start with
// Windows unless asked to, so being stopped is not a fault.
func lastLogError(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > 64<<10 {
		f.Seek(fi.Size()-64<<10, io.SeekStart)
	}
	data, _ := io.ReadAll(f)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		if strings.Contains(l, "Server stopping") {
			return ""
		}
		if !strings.Contains(l, "\tFATAL\t") && !strings.Contains(l, "\tERROR\t") {
			continue
		}
		if j := strings.Index(l, `{"error": "`); j >= 0 {
			msg := l[j+len(`{"error": "`):]
			if k := strings.LastIndex(msg, `"}`); k >= 0 {
				msg = msg[:k]
			}
			return strings.ReplaceAll(msg, `\"`, `"`)
		}
		return strings.TrimSpace(l)
	}
	return ""
}
