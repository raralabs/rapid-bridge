package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"rapid-bridge/pkg/directory"
	"rapid-bridge/pkg/keyupload"
)

// fakePC is a PC with Rapid Bridge, its banks' portals and the directory,
// all invented. It stands in for Windows under both the window (desk) and
// the helper (App), and answers rapid-bridge.exe's commands.
type fakePC struct {
	t   testing.TB
	dir string
	now time.Time

	mu       sync.Mutex
	inst     install
	missing  bool
	service  string
	startErr error
	banks    []*fakeBank
	apps     []*fakeApp
	refuse   bool // the person answers No to Windows
	helper   bool
	asked    int // times Windows asked for permission
	elevated []string
	settings map[string]string
	copied   string
	opened   []string
	picked   string
	reports  int
	proxy    string // with its password

	// used by the tests of setup.go
	opts      options
	version   string // of the installed Rapid Bridge
	installed bool   // the window runs from the folder an uninstall removes
	app       *App   // the helper
	msi       msiResult
	msiErr    error
	msiStep   time.Duration
	atMSI     func() // called before Windows Installer reports anything
	msiGot    []msiRequest
	stopped   bool // the installer was told to stop
	homeStuck bool
	inUse     string   // a file that can't be moved
	did       []string // what an uninstall did, in order

	offline bool
	portals map[string]*bankKeyPair // what each bank's portal answers
	down    map[string]bool
	cat     fakeCatalog

	// used by the tests of clientinstall.go
	sig     signature
	sigErr  error
	exit    uint32
	ranWith []clientInstaller
	ranData string
}

type bankKeyPair struct{ rsa, ed string } // PEM

type fakeBank struct {
	code, url string
	keys      *bankKeyPair
	received  time.Time
}

type fakeApp struct {
	slug, version string
	keys          *bankKeyPair
	until         time.Time
}

type fakeCatalog struct {
	clients []directory.RapidClient
	banks   []directory.Bank
	files   map[string][]byte
}

func pemOf(pub any) string {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func newPair() *bankKeyPair {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	return &bankKeyPair{rsa: pemOf(&k.PublicKey), ed: pemOf(pub)}
}

func newFakePC(t testing.TB) *fakePC {
	p := &fakePC{t: t, dir: t.TempDir(), now: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC), service: "running", version: "1.8.0",
		inst:     install{Address: "https://127.0.0.1:18443", AccessKey: "k", Home: `C:\ProgramData\RapidBridge`, Port: "18443"},
		settings: map[string]string{}, portals: map[string]*bankKeyPair{}, down: map[string]bool{}, cat: fakeCatalog{files: map[string][]byte{}}}
	os.MkdirAll(p.docs(), 0o755)
	p.msi.Log = filepath.Join(p.dir, "msi.log")
	os.WriteFile(p.msi.Log, []byte("MSI log"), 0o600)
	return p
}

func (p *fakePC) docs() string { return filepath.Join(p.dir, "Documents") }

func (p *fakePC) desk(start startPage) *desk {
	d := newDesk(p, "1.8.0", start)
	d.now = func() time.Time { return p.now }
	d.transport = p
	d.useOptions(p.opts)
	return d
}

func (p *fakePC) addBank(code string, keys bool) {
	b := &fakeBank{code: code, url: "https://portal." + code + ".example/api/v1"}
	if keys {
		b.keys, b.received = p.portal(code), p.now
	}
	p.banks = append(p.banks, b)
}

func (p *fakePC) portal(code string) *bankKeyPair {
	if p.portals[code] == nil {
		p.portals[code] = newPair()
	}
	return p.portals[code]
}

func (p *fakePC) addApp(slug string, days int) {
	p.apps = append(p.apps, &fakeApp{slug: slug, version: "v1", keys: newPair(), until: p.now.AddDate(0, 0, days)})
}

func (p *fakePC) list(code, name string, logo bool) {
	host := "portal." + code + ".example"
	b := directory.Bank{Code: code, Name: name, Portal: host, RapidURL: "https://" + host + "/api/v1", RapidAPIURL: "https://" + host + "/connect"}
	if logo {
		b.Logo = p.logo(code)
	}
	p.cat.banks = append(p.cat.banks, b)
}

func (p *fakePC) offer(slug, name, file string, offers []directory.Offer, change func(*directory.RapidClient)) {
	data := []byte("file of " + slug)
	sum := sha256.Sum256(data)
	c := directory.RapidClient{ID: slug, ClientID: slug, Name: name, Version: "1.0.0", Banks: offers, Logo: p.logo(slug), Publisher: "Rara Labs",
		Download: directory.File{URL: "https://files.example/" + slug, FileName: file, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}}
	p.cat.files["https://files.example/"+slug] = data
	if change != nil {
		change(&c)
	}
	p.cat.clients = append(p.cat.clients, c)
}

// logo draws a coloured square with a hole, different for each name.
func (p *fakePC) logo(name string) *directory.Logo {
	sum := sha256.Sum256([]byte(name))
	m := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			dx, dy := x-64, y-64
			r := dx*dx + dy*dy
			if r < 48*48 && r > int(sum[3]%30)*int(sum[3]%30) && (sum[4]%2 == 0 || dx*dy > 0) {
				m.Set(x, y, color.RGBA{sum[0] / 2, sum[1] / 2, sum[2]/2 + 60, 255})
			} else {
				m.Set(x, y, color.White)
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	s := sha256.Sum256(b.Bytes())
	u := "https://catalog.example/logos/" + name + ".png"
	p.cat.files[u] = b.Bytes()
	return &directory.Logo{URL: u, Size: int64(b.Len()), SHA256: hex.EncodeToString(s[:])}
}

func (p *fakePC) report() []byte {
	type m = map[string]any
	banks, apps := []m{}, []m{}
	for _, b := range p.banks {
		x := m{"slug": b.code, "rapid_url": b.url, "rapid_api_url": strings.TrimSuffix(b.url, "/api/v1") + "/connect", "has_keys": b.keys != nil}
		if b.keys != nil {
			x["public_keys"] = m{"rsa_public_key": b.keys.rsa, "ed25519_public_key": b.keys.ed, "received": b.received}
		}
		banks = append(banks, x)
	}
	for _, a := range p.apps {
		links := m{}
		for _, b := range p.banks {
			l, err := keyupload.Link(keyupload.Keys{PortalBase: keyupload.PortalBase(b.url), Slug: a.slug, KeyVersion: a.version, Ed25519PEM: a.keys.ed, RSAPEM: a.keys.rsa, Until: a.until})
			if err != nil {
				p.t.Fatal(err)
			}
			links[b.code] = l
		}
		apps = append(apps, m{"slug": a.slug, "key_version": a.version, "rsa_keys_valid_until": a.until, "ed25519_keys_valid_until": a.until, "upload_links": links})
	}
	out, _ := json.Marshal(m{"banks": banks, "applications": apps})
	return out
}

func (p *fakePC) Install() (*install, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.missing {
		return nil, errors.New("not installed")
	}
	i := p.inst
	return &i, nil
}
func (p *fakePC) ServiceState() string { p.mu.Lock(); defer p.mu.Unlock(); return p.service }
func (p *fakePC) StartService() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.startErr != nil {
		return p.startErr
	}
	p.service = "running"
	return nil
}
func (p *fakePC) StopService() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.service = "stopped"
	return nil
}
func (p *fakePC) Report(*install) ([]byte, time.Time, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.service != "running" {
		return nil, time.Time{}, errors.New("connection refused")
	}
	p.reports++
	return p.report(), time.Date(2036, 12, 19, 0, 0, 0, 0, time.UTC), nil
}
func (p *fakePC) HelperRunning() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.helper }
func (p *fakePC) Elevated(op string, args opArgs, progress progressFunc) (opResult, error) {
	p.mu.Lock()
	if !p.helper {
		p.asked++
		if p.refuse {
			p.mu.Unlock()
			return opResult{}, errRefused
		}
		p.helper = true
	}
	p.elevated = append(p.elevated, op)
	if p.app == nil {
		p.app = NewApp(p, "1.8.0")
		p.app.now = func() time.Time { return p.now }
	}
	p.mu.Unlock()
	return runOp(p.app, op, args, progress)
}
func (p *fakePC) InstalledVersion() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.missing {
		return ""
	}
	return p.version
}
func (p *fakePC) OpenInstalled() error { p.opened = append(p.opened, "installed"); return nil }
func (p *fakePC) MoveOut(args []string) (bool, error) {
	if p.installed {
		p.did = append(p.did, "copy "+strings.Join(args, " "))
	}
	return p.installed, nil
}
func (p *fakePC) Recycle(path string) error {
	if path == p.inUse {
		return errors.New("a program has it open")
	}
	p.did = append(p.did, "recycle "+filepath.Base(path))
	return os.Remove(path)
}
func (p *fakePC) ForgetPerson(all bool)             { p.did = append(p.did, fmt.Sprintf("forget all=%v", all)) }
func (p *fakePC) DataDir() string                   { return filepath.Join(p.dir, "AppData") }
func (p *fakePC) Documents() (string, error)        { return p.docs(), nil }
func (p *fakePC) PickFolder(string) (string, error) { return p.picked, nil }
func (p *fakePC) CopyText(s string) error           { p.copied = s; return nil }
func (p *fakePC) OpenWeb(s string) error            { p.opened = append(p.opened, "web "+s); return nil }
func (p *fakePC) OpenFile(s string) error           { p.opened = append(p.opened, "file "+s); return nil }
func (p *fakePC) ShowInFolder(s string) error       { p.opened = append(p.opened, "show "+s); return nil }
func (p *fakePC) ShowIcon() error                   { p.opened = append(p.opened, "icon"); return nil }
func (p *fakePC) UserSetting(n string) string       { p.mu.Lock(); defer p.mu.Unlock(); return p.settings[n] }
func (p *fakePC) SetUserSetting(n, v string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.settings[n] = v
	return nil
}

// msiRun is Windows Installer at work: ten steps, undone when it is stopped.
func (p *fakePC) msiRun(progress progressFunc, actions ...string) (msiResult, error) {
	for i := 0; i <= 10; i++ {
		if !progress(i*10, actions[i*len(actions)/11]) {
			p.stopped = true
			return msiResult{Code: msiCancelled, Log: p.msi.Log}, nil
		}
		time.Sleep(p.msiStep)
	}
	return p.msi, p.msiErr
}

func (p *fakePC) InstallMSI(r msiRequest, progress progressFunc) (msiResult, error) {
	if p.atMSI != nil {
		p.atMSI()
	}
	p.msiGot = append(p.msiGot, r)
	res, err := p.msiRun(progress, "Checking this PC", "Copying files", "Making the certificate", "Registering the service")
	if err == nil && res.ok() {
		p.mu.Lock()
		if p.missing {
			p.inst.Port, p.inst.StartWithWindows, p.inst.Proxy = r.Props["PORT"], r.Props["START_WITH_WINDOWS"] == "1", r.Props["PROXY_URL"]
			if p.service = "stopped"; p.inst.StartWithWindows {
				p.service = "running"
			}
		}
		p.missing, p.version = false, "1.8.0"
		p.mu.Unlock()
	}
	return res, err
}

func (p *fakePC) UninstallMSI(progress progressFunc) (msiResult, error) {
	if p.atMSI != nil {
		p.atMSI()
	}
	res, err := p.msiRun(progress, "Stopping Rapid Bridge and removing its files", "Removing its certificate and settings from Windows")
	if err == nil && res.ok() {
		p.mu.Lock()
		p.missing = true
		p.did = append(p.did, "uninstall")
		p.mu.Unlock()
	}
	return res, err
}

func (p *fakePC) Signature(string) (signature, error) { return p.sig, p.sigErr }

func (p *fakePC) RunClientInstaller(r clientInstaller) (uint32, error) {
	if err := checkSignature(p.sig, p.sigErr, r.Unsigned); err != nil {
		return 0, err
	}
	b, err := os.ReadFile(r.Path)
	p.ranWith, p.ranData = append(p.ranWith, r), string(b)
	return p.exit, err
}

func (p *fakePC) DeleteHome(home string) error {
	if p.homeStuck {
		return errors.New("in use")
	}
	p.did = append(p.did, "delete "+home)
	p.banks, p.apps = nil, nil
	return nil
}
func (p *fakePC) DeleteSelfLater() { p.did = append(p.did, "delete the copy later") }

func (p *fakePC) SaveFirstBank(_, _, _, _, _ string) error { return nil }
func (p *fakePC) RunBridge(h string, a ...string) ([]byte, error) {
	return p.RunBridgeInput(h, "", a...)
}

func (p *fakePC) RunBridgeInput(_, input string, args ...string) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	opt := func(name string) string {
		for i, a := range args {
			if a == name && i+1 < len(args) {
				return args[i+1]
			}
			if strings.HasPrefix(a, name+"=") {
				return a[len(name)+1:]
			}
		}
		return ""
	}
	fail := func(format string, a ...any) ([]byte, error) {
		b, _ := json.Marshal(map[string]string{"error": fmt.Sprintf(format, a...)})
		return b, errors.New("exit status 1")
	}
	switch args[0] + " " + args[1] {
	case "status --json":
		return append([]byte("a log line first\n"), p.report()...), nil
	case "init bank":
		code := opt("--slug")
		if p.down[code] || p.offline {
			return fail("dial tcp: lookup portal.%s.example: no such host", code)
		}
		for _, b := range p.banks {
			if b.code == code {
				b.keys, b.received = p.portal(code), p.now
				return []byte("{}"), nil
			}
		}
		p.banks = append(p.banks, &fakeBank{code: code, url: opt("--rapidUrl"), keys: p.portal(code), received: p.now})
		return []byte("{}"), nil
	case "init app":
		days, _ := strconv.Atoi(opt("--valid-days"))
		a := &fakeApp{slug: opt("--slug"), version: "v" + randomHex()[:6], keys: newPair(), until: p.now.AddDate(0, 0, days)}
		found := false
		for i := range p.apps {
			if p.apps[i].slug == a.slug {
				p.apps[i], found = a, true
			}
		}
		if !found {
			p.apps = append(p.apps, a)
		}
		return json.Marshal(map[string]any{"key_version": a.version, "rsa_keys_valid_until": a.until, "ed25519_keys_valid_until": a.until, "rsa_public_key": a.keys.rsa, "ed25519_public_key": a.keys.ed})
	case "installer configure":
		p.inst.Port, p.proxy = opt("--port"), strings.TrimSpace(input)
		p.inst.Address = "https://127.0.0.1:" + p.inst.Port
		p.inst.Proxy = p.proxy
		return []byte("{}"), nil
	case "installer startup":
		p.inst.StartWithWindows = opt("--start-with-windows") == "true"
		return []byte("{}"), nil
	}
	return fail("unknown command %v", args)
}

func (p *fakePC) RoundTrip(r *http.Request) (*http.Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offline {
		return nil, errors.New("dial tcp: no such host")
	}
	answer := func(status int, b []byte) (*http.Response, error) {
		return &http.Response{StatusCode: status, Status: strconv.Itoa(status), Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b)), Request: r}, nil
	}
	u := r.URL.String()
	if b, ok := p.cat.files[u]; ok {
		return answer(200, b)
	}
	switch {
	case u == directoryURL+"/api/v1/rapid-clients":
		b, _ := json.Marshal(map[string]any{"rapid_clients": p.cat.clients})
		return answer(200, b)
	case u == directoryURL+"/api/v1/banks":
		b, _ := json.Marshal(map[string]any{"banks": p.cat.banks})
		return answer(200, b)
	case strings.HasSuffix(u, "/api/v1/public-key"):
		code := strings.TrimSuffix(strings.TrimPrefix(r.URL.Host, "portal."), ".example")
		if p.down[code] {
			return nil, errors.New("connection refused")
		}
		k := p.portal(code)
		body := func(s string) string {
			b, _ := pem.Decode([]byte(s))
			return base64.StdEncoding.EncodeToString(b.Bytes)
		}
		b, _ := json.Marshal(map[string]any{"data": map[string]string{"rsaPublicKey": body(k.rsa), "ed25519PublicKey": body(k.ed)}})
		return answer(200, b)
	}
	return answer(404, nil)
}
