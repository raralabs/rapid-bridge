package main

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ended(t *testing.T, d *desk, name, args string) setupResult {
	t.Helper()
	return do(t, d, name, args).(setupResult)
}

func TestSetupMode(t *testing.T) {
	msi := options{install: "x.msi", props: map[string]string{"PORT": " 18500 ", "START_WITH_WINDOWS": "1"}}
	for _, c := range []struct{ installed, want string }{{"", modeNew}, {"1.7.0", modeUpdate}, {"1.8.0", modeSame}, {"1.10.0", modeNewer}} {
		if s := setupMode(msi, c.installed, "1.8.0"); s.Mode != c.want || s.Port != "18500" || !s.Start {
			t.Errorf("%q: %+v, want %s", c.installed, s, c.want)
		}
	}
	if s := setupMode(options{}, "1.8.0", "1.8.0"); s != nil {
		t.Errorf("the usual window has a setup mode: %+v", s)
	}
	if s := setupMode(options{uninstall: true}, "1.8.0", "1.8.0"); s.Go {
		t.Error("an uninstall starts without asking")
	}
	if s := setupMode(options{uninstall: true, choice: "keep", files: "a, b,"}, "1.8.0", "1.8.0"); !s.Go || !s.Keep || len(s.Files) != 2 {
		t.Errorf("the choices are lost: %+v", s)
	}
}

func TestInstallNew(t *testing.T) {
	p, d := sample(t, "install")
	port := p.opts.props["PORT"]
	if d.exitCode() != msiCancelled {
		t.Errorf("closing now would report %d", d.exitCode())
	}
	r := ended(t, d, "install", `{"on":true,"port":"`+port+`","proxy":{"on":true,"host":"proxy.example","port":"8080","user":"me","password":"p w"}}`)
	if !r.OK || !r.State.Installed || !r.State.Known || r.State.Service != "running" || d.exitCode() != 0 {
		t.Fatalf("result = %+v, exit %d", r, d.exitCode())
	}
	got := p.msiGot[0]
	want := map[string]string{"PORT": port, "PROXY_MODE": "proxy", "PROXY_URL": "http://me:p%20w@proxy.example:8080", "START_WITH_WINDOWS": "1"}
	for k, v := range want {
		if got.Props[k] != v {
			t.Errorf("%s = %q, want %q", k, got.Props[k], v)
		}
	}
	if got.SHA256 != "ab12" || len(got.Props) != len(want) {
		t.Errorf("request = %+v", got)
	}
	// The same helper adds the banks: Windows asked once.
	do(t, d, "addBank", `{"code":"jadewater"}`)
	if p.asked != 1 {
		t.Errorf("Windows asked %d times", p.asked)
	}
}

func TestInstallRefused(t *testing.T) {
	p, d := sample(t, "installno")
	args := json.RawMessage(`{"port":"` + p.opts.props["PORT"] + `"}`)
	if _, err := d.call("install", args); err != errRefused || d.exitCode() != msiCancelled {
		t.Fatalf("error = %v, exit %d", err, d.exitCode())
	}
	p.refuse = false
	if r := ended(t, d, "install", string(args)); !r.OK {
		t.Errorf("trying again = %+v", r)
	}
}

func TestInstallBadChoices(t *testing.T) {
	p, d := sample(t, "install")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, taken, _ := net.SplitHostPort(l.Addr().String())
	for _, bad := range []string{`{"port":"80"}`, `{"port":"` + taken + `"}`, `{"port":"18533","proxy":{"on":true}}`} {
		if _, err := d.call("install", json.RawMessage(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if p.asked != 0 {
		t.Error("Windows was asked before the choices were checked")
	}
	_, d = sample(t, "newer")
	if _, err := d.call("install", nil); err == nil {
		t.Error("an older version would be installed over a newer one")
	}
}

func TestInstallFails(t *testing.T) {
	p, d := sample(t, "installfail")
	r := ended(t, d, "install", `{"port":"`+p.opts.props["PORT"]+`"}`)
	if r.OK || r.Problem != p.msi.Problem || !r.Log || d.exitCode() != 1603 {
		t.Fatalf("result = %+v, exit %d", r, d.exitCode())
	}
	do(t, d, "setupLog", "")
	if len(p.opened) != 1 || !strings.HasPrefix(p.opened[0], "file ") {
		t.Errorf("opened = %q", p.opened)
	}
	// The helper went away, or the file isn't the one that was started with.
	p.msi, p.msiErr = msiResult{}, errors.New("The installer's file was changed.")
	if r = ended(t, d, "install", `{"port":"`+p.opts.props["PORT"]+`"}`); r.OK || r.Problem != p.msiErr.Error() || r.Log {
		t.Errorf("result = %+v", r)
	}
}

func TestUpdateKeepsTheSettings(t *testing.T) {
	p, d := sample(t, "updatereboot")
	r := ended(t, d, "install", `{"on":false,"port":"1"}`)
	if !r.OK || !r.Reboot || d.exitCode() != msiNeedsReboot || len(r.State.Banks) != 2 {
		t.Fatalf("result = %+v", r)
	}
	if len(p.msiGot[0].Props) != 0 {
		t.Errorf("an update sets %v", p.msiGot[0].Props)
	}
}

func TestInstallCancel(t *testing.T) {
	p, d := sample(t, "install")
	p.msiStep = 20 * time.Millisecond
	done := make(chan setupResult, 1)
	go func() {
		v, _ := d.call("install", json.RawMessage(`{"port":"`+p.opts.props["PORT"]+`"}`))
		r, _ := v.(setupResult)
		done <- r
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !d.working() {
		if time.Now().After(deadline) {
			t.Fatal("the install never started")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := d.call("install", json.RawMessage(`{"port":"18533"}`)); err == nil {
		t.Error("two installs at once")
	}
	do(t, d, "cancelInstall", "")
	if n := do(t, d, "progress", "").(installProgress); !n.Stopping || !n.Permitted {
		t.Errorf("progress = %+v", n)
	}
	if r := <-done; !r.Cancelled || r.OK || r.State.Installed || !p.stopped || d.exitCode() != msiCancelled || d.working() {
		t.Errorf("result = %+v, exit %d", r, d.exitCode())
	}
}

// Closing the window must be refused before the copying and checking begins,
// not only once Windows Installer reports something.
func TestStaysOpenFromTheStart(t *testing.T) {
	for scene, method := range map[string]string{"update": "install", "uninstallfail": "uninstall"} {
		p, d := sample(t, scene)
		d.useOptions(p.opts)
		asked, open := false, false
		p.atMSI = func() { asked, open = true, d.working() }
		do(t, d, method, `{}`)
		if !asked || !open || d.working() {
			t.Errorf("%s: asked %v, stays open %v, after it %v", method, asked, open, d.working())
		}
	}
}

func TestUninstall(t *testing.T) {
	const home = `C:\ProgramData\RapidBridge`
	for name, c := range map[string]struct {
		args string
		want string
	}{
		"everything": {`{"list":["` + treasury + `","../x"]}`, "uninstall|delete " + home + "|delete the copy later|recycle Rapid Treasury.xlsm|forget all=true"},
		"keep keys":  {`{"keep":true}`, "uninstall|delete the copy later|forget all=false"},
	} {
		p, d := sample(t, "uninstall")
		r := ended(t, d, "uninstall", c.args)
		if got := strings.Join(p.did, "|"); !r.OK || got != c.want {
			t.Errorf("%s: %+v\n got %s\nwant %s", name, r, got, c.want)
		}
		_, err := os.Stat(filepath.Join(p.docs(), "Rapid Treasury.xlsm"))
		if gone := os.IsNotExist(err); gone != strings.Contains(c.want, "recycle") {
			t.Errorf("%s: downloaded file gone = %v", name, gone)
		}
	}
}

func TestUninstallThatFails(t *testing.T) {
	p, d := sample(t, "uninstallfail")
	if r := ended(t, d, "uninstall", `{"list":["`+treasury+`"]}`); r.OK || r.Problem != p.msi.Problem || len(p.did) != 0 || len(p.banks) != 2 {
		t.Errorf("a failed uninstall deleted something: %+v, did %q", r, p.did)
	}
	p, d = sample(t, "uninstall")
	p.refuse = true
	if _, err := d.call("uninstall", nil); err != errRefused || len(p.did) != 0 {
		t.Errorf("error = %v, did %q", err, p.did)
	}
	p, d = sample(t, "uninstallleft")
	if r := ended(t, d, "uninstall", `{"list":["`+treasury+`"]}`); !r.OK || r.Left != p.inst.Home || len(r.Stuck) != 1 || r.Moved != 0 {
		t.Errorf("what was left behind isn't told: %+v", r)
	}
}

func TestUninstallMovesOutFirst(t *testing.T) {
	p, d := sample(t, "settings")
	r := ended(t, d, "uninstall", `{"keep":true,"list":["`+treasury+`","a b"]}`)
	if want := "copy --uninstall --choice keep --files " + treasury; !r.Closing || p.asked != 0 || strings.Join(p.did, "|") != want {
		t.Fatalf("result = %+v, did %q", r, p.did)
	}
	// The copy understands what it is started with.
	o, err := parseArgs(append(strings.Fields(strings.TrimPrefix(p.did[0], "copy ")), "--wait", "12"))
	if s := setupMode(o, "1.8.0", "1.8.0"); err != nil || !s.Go || !s.Keep || len(s.Files) != 1 || o.wait != 12 {
		t.Errorf("options = %+v, %v", o, err)
	}
}

func TestHelperProgress(t *testing.T) {
	p, _ := sample(t, "install")
	a, b := net.Pipe()
	go serveHelper(NewApp(p, "1.8.0"), b)
	enc, dec := json.NewEncoder(a), json.NewDecoder(a)
	q := helperRequest{Op: opInstall, Args: opArgs{MSI: &msiRequest{Path: "x.msi"}}}
	seen := 0
	r, err := askHelper(enc, dec, q, func(pct int, _ string) bool { seen++; return pct < 50 })
	if err != nil || r.Result.MSI == nil || r.Result.MSI.Code != msiCancelled || seen != 7 { // once as it begins, then six steps
		t.Fatalf("reply = %+v, %v, after %d", r, err, seen)
	}
	// The pipe still works afterwards, and settings it doesn't know are refused.
	q.Args.MSI.Props = map[string]string{"TARGETDIR": "x"}
	if r, err = askHelper(enc, dec, q, nil); err != nil || !strings.Contains(r.Error, "TARGETDIR") {
		t.Errorf("reply = %+v, %v", r, err)
	}
}

func TestHelperUndoesWithoutItsWindow(t *testing.T) {
	p, _ := sample(t, "install")
	a, b := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- serveHelper(NewApp(p, "1.8.0"), b) }()
	json.NewEncoder(a).Encode(helperRequest{Op: opInstall, Args: opArgs{MSI: &msiRequest{}}})
	var r helperReply
	json.NewDecoder(a).Decode(&r)
	a.Close()
	if <-done == nil || !p.stopped || !p.missing {
		t.Error("the install went on without its window")
	}
}

func TestReadLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	os.WriteFile(path, []byte{0xff, 0xfe, 'M', 0, 'S', 0, 'I', 0, 0x05, 0x09}, 0o600)
	if s, err := readLog(path, 100); err != nil || s != "MSI\u0905" {
		t.Errorf("log = %q, %v", s, err)
	}
}
