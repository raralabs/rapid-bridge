package main

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"rapid-bridge/pkg/directory"
	"rapid-bridge/pkg/keyupload"
)

// deskSystem is what the window needs from Windows, without administrator
// rights.
type deskSystem interface {
	Install() (*install, error)
	ServiceState() string
	StartService() error
	StopService() error
	// Report is GET /api/v1/setup from the running bridge, and the expiry
	// of the certificate it answered with.
	Report(*install) ([]byte, time.Time, error)
	// Elevated does an op in the helper, asking Windows for permission the
	// first time. errRefused means the person said no.
	// progress may be nil.
	Elevated(op string, args opArgs, progress progressFunc) (opResult, error)
	// HelperRunning is whether Elevated works without asking.
	HelperRunning() bool
	// DataDir is the window's own folder in the person's AppData.
	DataDir() string
	Documents() (string, error)
	PickFolder(current string) (string, error) // "" when cancelled
	CopyText(string) error
	OpenWeb(address string) error
	OpenFile(path string) error
	Signature(path string) (signature, error)
	ShowInFolder(path string) error
	UserSetting(name string) string
	SetUserSetting(name, value string) error
	ShowIcon() error

	// InstalledVersion is "" when Rapid Bridge isn't installed.
	InstalledVersion() string
	OpenInstalled() error
	// MoveOut starts a temporary copy of this program with these arguments
	// when this one runs from the folder about to be removed. false means
	// it already runs from somewhere else.
	MoveOut(args []string) (bool, error)
	Recycle(path string) error
	// ForgetPerson deletes what the window kept for this person; all also
	// deletes their settings.
	ForgetPerson(all bool)
}

var errRefused = errors.New("Windows asked for permission and the answer was No. Nothing was changed.")

// desk is what the window does. The page (ui/) calls it by name; see call.
type desk struct {
	sys     deskSystem
	version string
	now     func() time.Time
	start   startPage

	mu       sync.Mutex
	report   *savedReport
	live     bool // report is the setup now, not a copy from before
	cat      *catalog
	catState string // "", ok, stale or none; "" while first loading
	catTried time.Time
	pending  *pendingInstaller // downloaded, waiting for the person's yes (clientinstall.go)
	proxy    *url.URL          // with its password, once the helper has given it

	// used by setup.go
	opts       options
	setupView  *viewSetup
	installing bool
	prog       installProgress
	exit       int

	// transport stands in for the internet in tests.
	transport http.RoundTripper
}

// startPage is where the window opens, from the command line. Then says to
// close the window when the person is done, back to the program that
// opened it.
type startPage struct {
	Route  string `json:"route"`
	App    string `json:"app,omitempty"`
	Bank   string `json:"bank,omitempty"`
	Portal string `json:"portal,omitempty"`
	Return bool   `json:"return,omitempty"`
	Start  bool   `json:"start,omitempty"`
}

func startPageOf(o options) startPage {
	switch {
	case o.upload != "":
		return startPage{Route: "upload", App: o.upload, Return: true}
	case o.renew != "":
		return startPage{Route: "renew", App: o.renew, Return: true}
	case o.addBank:
		return startPage{Route: "banksAdd", App: o.app, Bank: o.bank, Portal: o.portal, Return: true}
	case o.uninstall:
		return startPage{Route: "uninstall", Return: true}
	case o.install != "":
		return startPage{Route: "install", App: o.app, Bank: o.bank, Portal: o.portal}
	case o.wizard:
		return startPage{Route: "banksAdd", App: o.app, Bank: o.bank, Portal: o.portal}
	case o.settings:
		return startPage{Route: "settings"}
	}
	return startPage{Route: "home", Start: o.start}
}

// savedReport is the setup and when it was read. The bridge can only be
// asked while it runs, so the last answer is kept for when it is stopped.
// It holds public keys only.
type savedReport struct {
	Home      string          `json:"home"`
	Read      time.Time       `json:"read"`
	CertUntil time.Time       `json:"cert_until"`
	Setup     json.RawMessage `json:"setup"`
}

func newDesk(sys deskSystem, version string, start startPage) *desk {
	d := &desk{sys: sys, version: version, now: time.Now, start: start}
	if b, err := os.ReadFile(d.reportFile()); err == nil {
		var r savedReport
		if json.Unmarshal(b, &r) == nil && len(r.Setup) > 0 {
			d.report = &r
		}
	}
	d.cat = loadCatalog(sys.DataDir())
	return d
}

func (d *desk) reportFile() string { return filepath.Join(d.sys.DataDir(), "setup.json") }

type viewState struct {
	Version   string `json:"version"`
	Installed bool   `json:"installed"`
	Service   string `json:"service"` // running, stopped, starting, stopping, missing
	Port      string `json:"port"`
	Address   string `json:"address"`
	Proxy     string `json:"proxy"` // without its password
	StartWin  bool   `json:"startWin"`
	Icon      bool   `json:"icon"` // near the clock, for this person
	Home      string `json:"home"`
	CertUntil string `json:"certUntil"`
	// Known is whether there is a setup to show at all. Asof is set when it
	// is a copy from an earlier day: the bridge is stopped.
	Known   bool       `json:"known"`
	Asof    string     `json:"asof"`
	Banks   []viewBank `json:"banks"`
	Apps    []viewApp  `json:"apps"`
	Catalog viewCat    `json:"catalog"`
	Folder  string     `json:"folder"` // downloads go here
	Start   startPage  `json:"start"`
	Setup   *viewSetup `json:"setup,omitempty"`
}

type viewBank struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Portal   string `json:"portal"` // https://host
	Logo     string `json:"logo,omitempty"`
	HasKeys  bool   `json:"hasKeys"`
	Received string `json:"received,omitempty"`
	FP       string `json:"fp,omitempty"`
	RSA      string `json:"rsa,omitempty"` // base64, without the PEM lines
	Ed25519  string `json:"ed25519,omitempty"`
}

type viewApp struct {
	Slug  string `json:"slug"`
	Name  string `json:"name"`
	Logo  string `json:"logo,omitempty"`
	Until string `json:"until"` // "" when not known
	Days  int    `json:"days"`
	FP    string `json:"fp"`
	// Links are the banks that have an upload link; CopyLink and OpenLink
	// take the bank, never an address.
	Links []string `json:"links"`
	// Offers are the banks that offer it; null when the catalog doesn't say.
	Offers []offer `json:"offers"`
	File   string  `json:"file,omitempty"`  // the name it is saved as
	Found  string  `json:"found,omitempty"` // where a copy is
	How    string  `json:"how,omitempty"`
	// Installer: it is set up by an installer, not a file to save. Ran is
	// the version whose installer last ran to the end from here.
	Installer bool   `json:"installer,omitempty"`
	Version   string `json:"version,omitempty"`
	Ran       string `json:"ran,omitempty"`
}

type viewCat struct {
	State   string       `json:"state"` // loading, ok, stale, none, off
	Read    string       `json:"read,omitempty"`
	Clients []viewClient `json:"clients"`
	Banks   []viewBank   `json:"banks"`
}

type viewClient struct {
	Slug      string  `json:"slug"`
	Name      string  `json:"name"`
	Logo      string  `json:"logo,omitempty"`
	About     string  `json:"about"`
	Needs     string  `json:"needs"`
	Publisher string  `json:"publisher"`
	File      string  `json:"file"`
	Size      string  `json:"size"`
	Info      bool    `json:"info"` // it has a web page
	Usable    bool    `json:"usable"`
	Installer bool    `json:"installer,omitempty"`
	Offers    []offer `json:"offers"`
}

func (d *desk) state() viewState {
	v := viewState{Version: d.version, Banks: []viewBank{}, Apps: []viewApp{}, Start: d.start, Folder: d.folder(), Setup: d.setupView,
		Icon: d.sys.UserSetting(hideIconSetting) != "1"}
	inst, err := d.sys.Install()
	if err != nil {
		v.Service = "missing"
		v.Catalog = d.viewCatalog()
		return v
	}
	v.Installed = true
	v.Port, v.Address, v.Proxy, v.StartWin, v.Home = inst.Port, inst.Address, inst.Proxy, inst.StartWithWindows, inst.Home
	v.Service = d.sys.ServiceState()
	d.readReport(inst, v.Service)

	d.mu.Lock()
	defer d.mu.Unlock()
	v.Catalog = d.viewCatalogLocked()
	r := d.report
	if r == nil || r.Home != inst.Home {
		return v
	}
	var setup setupReport
	if json.Unmarshal(r.Setup, &setup) != nil {
		return v
	}
	v.Known = true
	if day := r.Read.In(d.now().Location()).Format(dayText); !d.live && day != d.now().Format(dayText) {
		v.Asof = day
	}
	if !r.CertUntil.IsZero() {
		v.CertUntil = r.CertUntil.In(d.now().Location()).Format(dayText)
	}
	v.Banks, v.Apps = d.viewSetup(&setup)
	for i := range v.Apps {
		if a := &v.Apps[i]; a.File != "" {
			a.Found = newestCopy(a.File, v.Folder, d.documents())
		}
	}
	return v
}

// readReport asks the bridge for its setup, or the helper while the bridge
// is stopped, if the helper is there. Otherwise the last copy stays.
func (d *desk) readReport(inst *install, service string) {
	var raw []byte
	var until time.Time
	var err error = errors.New("not running")
	if service == "running" {
		raw, until, err = d.sys.Report(inst)
	}
	if err != nil && d.sys.HelperRunning() {
		var res opResult
		if res, err = d.sys.Elevated(opStatus, opArgs{}, nil); err == nil {
			raw = res.Report
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil || !json.Valid(raw) {
		d.live = false
		return
	}
	d.keepReport(inst.Home, raw, until)
}

// keepReport saves the setup. d.mu is held.
func (d *desk) keepReport(home string, raw []byte, certUntil time.Time) {
	if certUntil.IsZero() && d.report != nil && d.report.Home == home {
		certUntil = d.report.CertUntil
	}
	d.report = &savedReport{Home: home, Read: d.now(), CertUntil: certUntil, Setup: raw}
	d.live = true
	saveJSON(d.reportFile(), d.report)
}

func (d *desk) viewSetup(r *setupReport) ([]viewBank, []viewApp) {
	now := d.now()
	banks, apps := []viewBank{}, []viewApp{}
	for _, b := range r.Banks {
		v := viewBank{Code: b.Slug, Name: b.Slug, Portal: portalBase(b.RapidURL), HasKeys: b.HasKeys}
		if c := d.cat.bank(b.Slug); c != nil {
			v.Name = c.Name
			if c.Logo != nil {
				v.Logo = c.Logo.SHA256
			}
		}
		if k := b.PublicKeys; k != nil {
			v.Received = k.Received.In(now.Location()).Format(dayText)
			v.FP, _ = keyupload.BankFingerprint(k.Ed25519, k.RSA)
			v.RSA, v.Ed25519 = pemBody(k.RSA), pemBody(k.Ed25519)
		}
		banks = append(banks, v)
	}
	_, list := buildStatus(r, now)
	for _, a := range list {
		v := viewApp{Slug: a.Slug, Name: a.Slug, Days: a.DaysLeft, Links: []string{}}
		if !a.Until.IsZero() {
			v.Until = a.Until.In(now.Location()).Format(dayText)
			if !a.Until.After(now) {
				v.Days = -1 // today, but already over
			}
		}
		for _, x := range r.Applications {
			if x.Slug != a.Slug {
				continue
			}
			for code, link := range x.UploadLinks {
				v.Links = append(v.Links, code)
				if v.FP == "" {
					if k, err := keysOfLink(link); err == nil {
						v.FP, _ = keyupload.Fingerprint(k)
					}
				}
			}
			sort.Strings(v.Links)
		}
		if c := d.cat.client(a.Slug); c != nil {
			v.Name, v.How = c.Name, c.Instructions
			v.Offers = offersOn(c.Banks, now)
			switch c.Kind {
			case directory.KindFile:
				v.File = c.Download.FileName
			case directory.KindInstaller:
				v.Installer, v.Version, v.Ran = true, c.Version, d.sys.UserSetting(ranSetting(c.ClientID))
			}
			if c.Logo != nil {
				v.Logo = c.Logo.SHA256
			}
		}
		apps = append(apps, v)
	}
	return banks, apps
}

func (d *desk) viewCatalog() viewCat {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.viewCatalogLocked()
}

func (d *desk) viewCatalogLocked() viewCat {
	v := viewCat{State: d.catState, Clients: []viewClient{}, Banks: []viewBank{}}
	switch {
	case directoryURL == "":
		v.State = "off"
	case v.State == "" && d.cat != nil:
		v.State = "ok" // the saved copy, until the new one is here
	case v.State == "":
		v.State = "loading"
	}
	if d.cat == nil {
		return v
	}
	v.Read = d.cat.Read.In(d.now().Location()).Format(dayText)
	for _, b := range d.cat.Banks {
		x := viewBank{Code: b.Code, Name: b.Name, Portal: "https://" + b.Portal}
		if b.Logo != nil {
			x.Logo = b.Logo.SHA256
		}
		v.Banks = append(v.Banks, x)
	}
	for _, c := range d.cat.Clients {
		x := viewClient{Slug: c.ClientID, Name: c.Name, About: c.Summary, Needs: c.Requirements, Publisher: c.Publisher,
			File: c.Download.FileName, Size: sizeText(c.Download.Size), Info: infoURLOK(c.InfoURL), Usable: c.Supported(), Installer: c.Kind == directory.KindInstaller, Offers: offersOn(c.Banks, d.now())}
		if c.Logo != nil {
			x.Logo = c.Logo.SHA256
		}
		v.Clients = append(v.Clients, x)
	}
	return v
}

func pemBody(s string) string {
	b, _ := pem.Decode([]byte(s))
	if b == nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(b.Bytes)
}

// keysOfLink reads the public keys back out of an upload link, which is
// how the bridge gives them to programs without administrator rights.
func keysOfLink(link string) (keyupload.Keys, error) {
	var k keyupload.Keys
	u, err := url.Parse(link)
	if err != nil {
		return k, err
	}
	q := u.Query()
	toPEM := func(name string) string {
		der, derr := base64.RawURLEncoding.DecodeString(q.Get(name))
		if derr != nil || len(der) == 0 {
			err = errors.New("the upload link has no keys")
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	}
	k = keyupload.Keys{PortalBase: u.Scheme + "://" + u.Host, Slug: q.Get("app"), KeyVersion: q.Get("v"), Ed25519PEM: toPEM("ed"), RSAPEM: toPEM("rsa")}
	if err != nil {
		return k, err
	}
	k.Until, err = time.Parse(time.DateOnly, q.Get("until"))
	return k, err
}

func (d *desk) documents() string {
	p, _ := d.sys.Documents()
	return p
}

func (d *desk) folder() string {
	if p := d.sys.UserSetting(saveDirSetting); p != "" {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			return p
		}
	}
	return d.documents()
}

// newestCopy finds where a downloaded file is: the newest of "name",
// "name (2)" and so on in these folders. "" if there is none. Where a file
// was saved isn't recorded.
func newestCopy(name string, dirs ...string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	best, when := "", time.Time{}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for i := 1; i < 30; i++ {
			p := filepath.Join(dir, name)
			if i > 1 {
				p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
			}
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.ModTime().After(when) {
				best, when = p, fi.ModTime()
			}
		}
	}
	return best
}

// client goes through the bridge's proxy. The proxy's password is in the
// bridge's own folder, so without permission a proxy that wants one fails.
func (d *desk) client(timeout time.Duration) *http.Client {
	if d.transport != nil {
		return &http.Client{Timeout: timeout, Transport: d.transport}
	}
	proxy := http.ProxyFromEnvironment
	d.mu.Lock()
	p := d.proxy
	d.mu.Unlock()
	if p == nil {
		if inst, err := d.sys.Install(); err == nil && inst.Proxy != "" {
			s := inst.Proxy
			if !strings.Contains(s, "://") {
				s = "http://" + s
			}
			p, _ = url.Parse(s)
		}
	}
	if p != nil {
		proxy = http.ProxyURL(p)
	}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: proxy, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}}
}

// needProxyPassword asks the helper for the proxy with its password, if the
// proxy has a user name. ask is whether Windows may ask for permission.
func (d *desk) needProxyPassword(ask bool) error {
	d.mu.Lock()
	have := d.proxy != nil
	d.mu.Unlock()
	inst, err := d.sys.Install()
	if have || err != nil || splitProxy(inst.Proxy).User == "" || (!ask && !d.sys.HelperRunning()) {
		return nil
	}
	res, err := d.sys.Elevated(opProxy, opArgs{}, nil)
	if err != nil {
		return err
	}
	if u, err := url.Parse(res.Text); err == nil && u.Host != "" {
		d.mu.Lock()
		d.proxy = u
		d.mu.Unlock()
	}
	return nil
}

// catalogEvery is how old the lists may be when a page that uses them
// opens. The directory says nothing about changes, so it is asked again.
const catalogEvery = time.Minute

func (d *desk) refreshCatalog(asked bool) {
	if directoryURL == "" {
		return
	}
	d.mu.Lock()
	if !asked && d.now().Sub(d.catTried) < catalogEvery {
		d.mu.Unlock()
		return
	}
	d.catTried = d.now()
	d.mu.Unlock()

	if err := d.needProxyPassword(asked); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dc := directoryClient(d.client(20*time.Second), d.version)
	cat, err := readCatalog(ctx, dc, d.now())
	if err != nil {
		d.mu.Lock()
		d.catState = "none"
		if d.cat != nil {
			d.catState = "stale"
		}
		d.mu.Unlock()
		return
	}
	saveJSON(filepath.Join(d.sys.DataDir(), "catalog.json"), cat)
	d.mu.Lock()
	d.cat, d.catState = cat, "ok"
	d.mu.Unlock()
}

// logos are the pictures the page asks for, by SHA-256.
func (d *desk) logos(want []string) map[string]string {
	d.mu.Lock()
	cat := d.cat
	d.mu.Unlock()
	out := map[string]string{}
	if cat == nil {
		return out
	}
	ask := map[string]bool{}
	for _, s := range want {
		ask[s] = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dc := directoryClient(d.client(20*time.Second), d.version)
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for _, l := range cat.logos() {
		if !ask[l.SHA256] {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			s := logoData(ctx, d.sys.DataDir(), l, dc)
			d.mu.Lock()
			out[l.SHA256] = s
			d.mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// call does what the page asks. Every name here is reachable from the
// page, so each one checks what it is given and none takes an address to
// open.
func (d *desk) call(name string, raw json.RawMessage) (any, error) {
	var in struct {
		Code   string   `json:"code"`
		Slug   string   `json:"slug"`
		Portal string   `json:"portal"`
		FP     string   `json:"fp"`
		What   string   `json:"what"`
		Days   int      `json:"days"`
		On     bool     `json:"on"`
		Port   string   `json:"port"`
		List   []string `json:"list"`
		Keep   bool     `json:"keep"`
		Proxy  struct {
			On       bool   `json:"on"`
			Host     string `json:"host"`
			Port     string `json:"port"`
			User     string `json:"user"`
			Password string `json:"password"`
		} `json:"proxy"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
	}
	switch name {
	case "state":
		return d.state(), nil
	case "service":
		return d.sys.ServiceState(), nil
	case "catalog": // On: the person asked
		d.refreshCatalog(in.On)
		return d.state(), nil
	case "logos":
		return d.logos(in.List), nil
	case "start":
		return d.startService()
	case "stop":
		if err := d.sys.StopService(); err != nil {
			return nil, fmt.Errorf("Rapid Bridge did not stop.\n\nTechnical detail: %v", err)
		}
		return d.state(), nil
	case "addBank":
		return d.addBank(in.Code, in.Portal)
	case "getBankKeys", "useBankKeys":
		return d.change(opBankKeys, opArgs{Code: in.Code, Expect: in.FP})
	case "checkBankKeys":
		return d.checkBankKeys(in.Code)
	case "addApp":
		if !validSlug(strings.TrimSpace(in.Slug)) {
			return nil, errors.New("The application slug can contain only letters, digits, dots, dashes and underscores. Copy it from the application's page in the portal.")
		}
		return d.change(opAddApp, opArgs{Slug: strings.TrimSpace(in.Slug)})
	case "renew":
		return d.change(opRenew, opArgs{Slug: in.Slug, Days: in.Days})
	case "download":
		return d.download(in.Slug)
	case "installClient": // On: the person agreed to run it unsigned
		return d.installClient(in.Slug, in.On)
	case "dropInstaller":
		d.dropPending()
		return nil, nil
	case "showFile":
		return nil, d.showFile(in.Slug)
	case "folder":
		p, err := d.sys.PickFolder(d.folder())
		if err != nil {
			return nil, err
		}
		if p != "" {
			if err := d.sys.SetUserSetting(saveDirSetting, p); err != nil {
				return nil, err
			}
		}
		return d.state(), nil
	case "copyLink", "openLink":
		link, err := d.uploadLink(in.Slug, in.Code)
		if err != nil {
			return nil, err
		}
		if name == "copyLink" {
			return nil, d.sys.CopyText(link)
		}
		return nil, d.sys.OpenWeb(link)
	case "copyFingerprint":
		return nil, d.copyFingerprint(in.Slug)
	case "saveKeys":
		return d.saveKeys(in.Slug)
	case "copyBankKeys": // What: rsa, ed25519 or both
		return nil, d.copyBankKeys(in.Code, in.What)
	case "info":
		d.mu.Lock()
		c := d.cat.client(in.Slug)
		d.mu.Unlock()
		if c == nil || !infoURLOK(c.InfoURL) {
			return nil, errors.New("There is no page about it.")
		}
		return nil, d.sys.OpenWeb(c.InfoURL)
	case "startWin":
		return d.change(opStartup, opArgs{On: in.On})
	case "icon": // the icon closes itself once the setting says hidden
		hide := "1"
		if in.On {
			hide = "0"
		}
		if err := d.sys.SetUserSetting(hideIconSetting, hide); err != nil {
			return nil, err
		}
		if in.On {
			if err := d.sys.ShowIcon(); err != nil {
				return nil, fmt.Errorf("The icon could not be shown now. It appears the next time you sign in to Windows.\n\nTechnical detail: %v", err)
			}
		}
		return d.state(), nil
	case "configure":
		port, err := parsePort(in.Port)
		if err != nil {
			return nil, err
		}
		proxy := ""
		if p := in.Proxy; p.On {
			if proxy, err = proxyURL(proxyFields{Host: p.Host, Port: p.Port, User: p.User, Password: p.Password}); err != nil {
				return nil, err
			}
		}
		if inst, err := d.sys.Install(); err == nil && strconv.Itoa(port) != inst.Port && !portFree(port) {
			return nil, fmt.Errorf("Another program is using port %d, or Windows has reserved it. Choose another, for example 18443.", port)
		}
		v, err := d.change(opConfigure, opArgs{Port: port, Proxy: proxy})
		if err == nil {
			d.mu.Lock()
			d.proxy = nil
			d.mu.Unlock()
		}
		return v, err
	case "usePort":
		return d.usePort()
	case "log":
		return nil, d.openLog()
	case "install":
		p := in.Proxy
		return d.install(installChoice{Start: in.On, Port: in.Port, UseIt: p.On, Proxy: proxyFields{Host: p.Host, Port: p.Port, User: p.User, Password: p.Password}})
	case "progress":
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.prog, nil
	case "cancelInstall":
		d.mu.Lock()
		d.prog.Stopping = true
		d.mu.Unlock()
		return nil, nil
	case "uninstall":
		return d.uninstall(in.Keep, in.List)
	case "setupLog":
		return nil, d.openSetupLog()
	case "openApp":
		return nil, d.sys.OpenInstalled()
	}
	return nil, fmt.Errorf("unknown request %q", name)
}

// change does an op in the helper and returns the state afterwards.
func (d *desk) change(op string, args opArgs) (any, error) {
	res, err := d.sys.Elevated(op, args, nil)
	if err != nil {
		return nil, err
	}
	if inst, err := d.sys.Install(); err == nil && len(res.Report) > 0 {
		d.mu.Lock()
		d.keepReport(inst.Home, res.Report, time.Time{})
		d.mu.Unlock()
	}
	return d.state(), nil
}

// startFailure is why the bridge didn't start: "port" when another program
// has its port.
type startFailure struct {
	Failed string `json:"failed"`
	Detail string `json:"detail,omitempty"`
	Free   string `json:"free,omitempty"` // a port that could be used instead
}

func (d *desk) startService() (any, error) {
	inst, err := d.sys.Install()
	if err != nil {
		return nil, errors.New("Rapid Bridge is not installed on this PC.")
	}
	if d.sys.ServiceState() == "running" {
		return d.state(), nil
	}
	if err := d.sys.StartService(); err != nil {
		f := startFailure{Failed: "other", Detail: err.Error()}
		if port, perr := strconv.Atoi(inst.Port); perr == nil && !portFree(port) {
			f.Failed, f.Free = "port", freePort()
		}
		return f, nil
	}
	// The service is running a moment before it answers.
	for i := 0; i < 20; i++ {
		if _, _, err := d.sys.Report(inst); err == nil {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	return d.state(), nil
}

// usePort moves the bridge to a free port, keeping its proxy, and starts it.
func (d *desk) usePort() (any, error) {
	inst, err := d.sys.Install()
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(freePort())
	if err != nil {
		return nil, errors.New("No free port was found. Enter one in Settings.")
	}
	// A saved proxy comes without its password; the bridge keeps that.
	if _, err := d.change(opConfigure, opArgs{Port: port, Proxy: inst.Proxy}); err != nil {
		return nil, err
	}
	return d.startService()
}

// freePort is a port near the usual one that nothing uses.
func freePort() string {
	for p := 18444; p < 18544; p++ {
		if portFree(p) {
			return strconv.Itoa(p)
		}
	}
	return ""
}

// addBank adds a bank from the catalog, by its code alone, or one the
// person typed.
func (d *desk) addBank(code, portal string) (any, error) {
	code = strings.TrimSpace(code)
	args := opArgs{Code: code, Portal: portal}
	if strings.TrimSpace(portal) == "" {
		d.mu.Lock()
		b := d.cat.bank(code)
		d.mu.Unlock()
		if b == nil {
			return nil, errors.New("This bank is no longer in the list.")
		}
		args = opArgs{Code: b.Code, APIURL: b.RapidURL, ConnectURL: b.RapidAPIURL}
	} else if !validSlug(code) {
		return nil, errors.New("The bank code can contain only letters, digits, dots, dashes and underscores.")
	} else if _, _, err := portalURLs(portal); err != nil {
		return nil, err
	}
	return d.change(opAddBank, args)
}

func (d *desk) setup() (*setupReport, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.report == nil {
		return nil, errors.New("Start Rapid Bridge first.")
	}
	var r setupReport
	if err := json.Unmarshal(d.report.Setup, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

type keyCheck struct {
	Same bool   `json:"same"`
	FP   string `json:"fp"` // of the keys the bank has now
}

// checkBankKeys gets the keys the bank uses now and compares. It changes
// nothing.
func (d *desk) checkBankKeys(code string) (any, error) {
	r, err := d.setup()
	if err != nil {
		return nil, err
	}
	for _, b := range r.Banks {
		if b.Slug != code {
			continue
		}
		if err := d.needProxyPassword(true); err != nil {
			return nil, err
		}
		ed, rsa, err := fetchBankKeys(d.client(30*time.Second), b.RapidURL)
		if err != nil {
			return nil, fmt.Errorf("%s\n\nTechnical detail: %v", friendlyFetchError(err.Error(), portalHost(b.RapidURL)), err)
		}
		fp, err := keyupload.BankFingerprint(ed, rsa)
		if err != nil {
			return nil, err
		}
		have := ""
		if b.PublicKeys != nil {
			have, _ = keyupload.BankFingerprint(b.PublicKeys.Ed25519, b.PublicKeys.RSA)
		}
		return keyCheck{Same: fp == have, FP: fp}, nil
	}
	return nil, errors.New("This bank isn't in Rapid Bridge.")
}

// fetchBankKeys reads a bank's public keys from its portal, as the bridge
// does (internal/service FetchBankPublicKeys), as PEM.
func fetchBankKeys(hc *http.Client, rapidURL string) (ed, rsa string, err error) {
	resp, err := hc.Get(strings.TrimRight(rapidURL, "/") + "/public-key")
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("answered HTTP %d", resp.StatusCode)
	}
	var out struct {
		Data struct {
			RSA string `json:"rsaPublicKey"`
			Ed  string `json:"ed25519PublicKey"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return "", "", err
	}
	toPEM := func(s string) string {
		der, derr := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		if derr != nil || len(der) == 0 {
			err = errors.New("answered without public keys")
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	}
	ed, rsa = toPEM(out.Data.Ed), toPEM(out.Data.RSA)
	return ed, rsa, err
}

// uploadLink is an application's upload link at a bank; code "" is any bank.
func (d *desk) uploadLink(slug, code string) (string, error) {
	r, err := d.setup()
	if err != nil {
		return "", err
	}
	for _, a := range r.Applications {
		if a.Slug != slug {
			continue
		}
		for c, l := range a.UploadLinks {
			if (code == "" || c == code) && webAddress(l) {
				return l, nil
			}
		}
	}
	return "", errors.New("There is no upload link for this bank.")
}

func webAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && !strings.ContainsAny(s, "\"\r\n\t ")
}

func (d *desk) copyBankKeys(code, what string) error {
	r, err := d.setup()
	if err != nil {
		return err
	}
	for _, b := range r.Banks {
		if b.Slug != code || b.PublicKeys == nil {
			continue
		}
		rsa, ed := strings.TrimSpace(b.PublicKeys.RSA), strings.TrimSpace(b.PublicKeys.Ed25519)
		switch what {
		case "rsa":
			return d.sys.CopyText(rsa)
		case "ed25519":
			return d.sys.CopyText(ed)
		}
		fp, err := keyupload.BankFingerprint(ed, rsa)
		if err != nil {
			return err
		}
		return d.sys.CopyText("Fingerprint\r\n" + fp + "\r\n\r\nRSA public key\r\n" + rsa + "\r\n\r\nEd25519 public key\r\n" + ed + "\r\n")
	}
	return errors.New("Rapid Bridge doesn't have this bank's keys.")
}

// copyFingerprint puts the fingerprint of an application's keys on the
// clipboard.
func (d *desk) copyFingerprint(slug string) error {
	link, err := d.uploadLink(slug, "")
	if err != nil {
		return err
	}
	k, err := keysOfLink(link)
	if err != nil {
		return err
	}
	fp, err := keyupload.Fingerprint(k)
	if err != nil {
		return err
	}
	return d.sys.CopyText(fp)
}

// saveKeys writes an application's public keys as a text file, for a bank
// where they are typed in by hand.
func (d *desk) saveKeys(slug string) (any, error) {
	link, err := d.uploadLink(slug, "")
	if err != nil {
		return nil, err
	}
	k, err := keysOfLink(link)
	if err != nil {
		return nil, err
	}
	fp, err := keyupload.Fingerprint(k)
	if err != nil {
		return nil, err
	}
	text := "Rapid public keys for application " + slug + "\n\nIn the bank's portal, open the business, then Applications, then the application, then Keys, then Upload Keys.\n\n" +
		"Fingerprint\n" + fp + "\n\nKey version\n" + k.KeyVersion + "\n\nEd25519 public key\n" + strings.TrimSpace(k.Ed25519PEM) +
		"\n\nRSA public key\n" + strings.TrimSpace(k.RSAPEM) + "\n\nValid until\n" + keyupload.Day(k) + "\n"
	path := directory.FreeName(d.folder(), "Rapid public keys "+slug+".txt")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("The file could not be saved in %s.\n\nTechnical detail: %v", d.folder(), err)
	}
	_, err = f.WriteString(strings.ReplaceAll(text, "\n", "\r\n"))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return path, err
}

func (d *desk) download(slug string) (any, error) {
	d.mu.Lock()
	c := d.cat.client(slug)
	d.mu.Unlock()
	if c == nil {
		return nil, errors.New("This application has no file to download.")
	}
	if c.Kind != directory.KindFile {
		return nil, errors.New("This application isn't a file to save.")
	}
	if err := d.needProxyPassword(true); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if _, err := directory.Download(ctx, d.client(10*time.Minute), *c, d.folder()); err != nil {
		return nil, fmt.Errorf("%s could not be downloaded.\n\nTechnical detail: %v", c.Name, err)
	}
	return d.state(), nil
}

func (d *desk) showFile(slug string) error {
	d.mu.Lock()
	c := d.cat.client(slug)
	d.mu.Unlock()
	if c != nil {
		if p := newestCopy(c.Download.FileName, d.folder(), d.documents()); p != "" {
			return d.sys.ShowInFolder(p)
		}
	}
	return errors.New("The file isn't there any more. Download it again.")
}

// openLog shows the end of the bridge's log. The log itself is in the
// bridge's folder, so Notepad gets a copy.
func (d *desk) openLog() error {
	res, err := d.sys.Elevated(opLog, opArgs{}, nil)
	if err != nil {
		return err
	}
	path := filepath.Join(d.sys.DataDir(), "bridge-log.txt")
	if err := saveFile(path, []byte(res.Text)); err != nil {
		return err
	}
	return d.sys.OpenFile(path)
}
