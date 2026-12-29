package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rapid-bridge/pkg/directory"
	"rapid-bridge/pkg/keyupload"
)

func sample(t *testing.T, name string) (*fakePC, *desk) {
	t.Helper()
	old := directoryURL
	t.Cleanup(func() { directoryURL = old })
	p := newFakePC(t)
	p.sampleCatalog()
	d := p.desk(previews[name](p))
	d.refreshCatalog(false)
	return p, d
}

func do(t *testing.T, d *desk, name, args string) any {
	t.Helper()
	v, err := d.call(name, json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

func appOf(v viewState, slug string) viewApp {
	for _, a := range v.Apps {
		if a.Slug == slug {
			return a
		}
	}
	return viewApp{}
}

func TestDeskShowsTheSetupWithoutAsking(t *testing.T) {
	p, d := sample(t, "busy")
	v := d.state()
	if !v.Known || len(v.Banks) != 4 || len(v.Apps) != 2 || v.Asof != "" || v.CertUntil != "19 Dec 2036" {
		t.Fatalf("state = %+v", v)
	}
	a := appOf(v, tally)
	want, _ := keyupload.Fingerprint(keyupload.Keys{Slug: tally, KeyVersion: "v1", Ed25519PEM: p.apps[1].keys.ed, RSAPEM: p.apps[1].keys.rsa, Until: p.apps[1].until})
	if a.Name != "Rapid for TallyPrime" || a.Days != 12 || a.Until != "3 Jan 2027" || a.FP != want || len(a.Links) != 4 || len(a.Offers) != 5 {
		t.Errorf("application = %+v, want fingerprint %s", a, want)
	}
	for _, b := range v.Banks {
		if b.HasKeys == (b.Code == "fernlight") || b.HasKeys != (b.FP != "") {
			t.Errorf("bank = %+v", b)
		}
	}
	if p.asked != 0 {
		t.Error("Windows asked for permission just to show the setup")
	}
}

func TestDeskKeepsTheLastCopyWhileStopped(t *testing.T) {
	p, d := sample(t, "four")
	d.state()
	p.StopService()
	p.now = p.now.AddDate(0, 0, 2)
	d = p.desk(startPage{Route: "home"}) // opened again
	v := d.state()
	if !v.Known || len(v.Banks) != 4 || v.Asof != "22 Dec 2026" || v.Banks[0].Name == v.Banks[0].Code {
		t.Fatalf("state = %+v", v)
	}
	if v.Catalog.State != "ok" || len(v.Catalog.Banks) != len(bankNames) {
		t.Errorf("the saved catalog isn't used: %s, %d banks", v.Catalog.State, len(v.Catalog.Banks))
	}
	// Once the helper is there, it is asked instead.
	do(t, d, "startWin", `{"on":true}`)
	if v = d.state(); v.Asof != "" || !v.StartWin {
		t.Errorf("state with the helper = %+v", v)
	}
	// A copy from another install isn't shown.
	p.helper = false
	p.inst.Home = `D:\Other`
	if v = d.state(); v.Known {
		t.Error("another install's setup is shown")
	}
}

func TestDeskNeverSeen(t *testing.T) {
	_, d := sample(t, "unseen")
	if v := d.state(); v.Known || v.Service != "stopped" {
		t.Errorf("state = %+v", v)
	}
	if v := do(t, d, "start", "").(viewState); !v.Known || v.Service != "running" {
		t.Errorf("after start = %+v", v)
	}
}

func TestDeskAddBank(t *testing.T) {
	p, d := sample(t, "empty")
	v := do(t, d, "addBank", `{"code":"jadewater"}`).(viewState)
	if len(v.Banks) != 1 || v.Banks[0].Name != "Jadewater Bank" || !v.Banks[0].HasKeys {
		t.Fatalf("banks = %+v", v.Banks)
	}
	v = do(t, d, "addBank", `{"code":" mybank ","portal":"portal.mybank.example"}`).(viewState)
	if len(v.Banks) != 2 || v.Banks[1].Portal != "https://portal.mybank.example" {
		t.Fatalf("banks = %+v", v.Banks)
	}
	if p.asked != 1 {
		t.Errorf("Windows asked %d times, want 1", p.asked)
	}
	p.down["velmora"] = true
	if _, err := d.call("addBank", json.RawMessage(`{"code":"velmora"}`)); err == nil || !strings.Contains(err.Error(), "portal.velmora.example") {
		t.Errorf("error = %v", err)
	}
	for _, bad := range []string{`{"code":"nobank"}`, `{"code":"../x","portal":"a.example"}`, `{"code":"x","portal":"ftp://a"}`} {
		if _, err := d.call("addBank", json.RawMessage(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestDeskRefused(t *testing.T) {
	p, d := sample(t, "refuse")
	if _, err := d.call("addBank", json.RawMessage(`{"code":"velmora"}`)); err != errRefused {
		t.Errorf("error = %v", err)
	}
	if len(p.banks) != 1 {
		t.Error("something was changed")
	}
}

func TestBankAddressesAreHTTPS(t *testing.T) {
	for _, typed := range []string{"portal.bankabc.example", " https://portal.bankabc.example/login "} {
		api, connect, err := portalURLs(typed)
		if err != nil || api != "https://portal.bankabc.example/api/v1" || connect != "https://portal.bankabc.example/connect" {
			t.Errorf("%q = %q, %q, %v", typed, api, connect, err)
		}
	}
	for _, typed := range []string{"http://portal.bankabc.example", "HTTP://portal.bankabc.example", "ftp://portal.bankabc.example", "https://", ""} {
		if api, _, err := portalURLs(typed); err == nil {
			t.Errorf("%q is accepted as %q", typed, api)
		}
	}
	if _, err := checkURL("http://portal.bankabc.example/api/v1", "The address"); err == nil {
		t.Error("an http address is accepted")
	}
}

func TestDeskBankKeys(t *testing.T) {
	p, d := sample(t, "four")
	d.state()
	if r := do(t, d, "checkBankKeys", `{"code":"jadewater"}`).(keyCheck); !r.Same {
		t.Error("the same keys are called new")
	}
	p.portals["jadewater"] = newPair()
	r := do(t, d, "checkBankKeys", `{"code":"jadewater"}`).(keyCheck)
	if r.Same || p.asked != 0 {
		t.Fatalf("check = %+v, asked %d", r, p.asked)
	}
	v := do(t, d, "useBankKeys", `{"code":"jadewater","fp":"`+r.FP+`"}`).(viewState)
	for _, b := range v.Banks {
		if b.Code == "jadewater" && b.FP != r.FP {
			t.Errorf("fingerprint = %s, want %s", b.FP, r.FP)
		}
	}
	// The bank changed them once more after the person agreed.
	p.portals["jadewater"] = newPair()
	if _, err := d.call("useBankKeys", json.RawMessage(`{"code":"jadewater","fp":"`+r.FP+`"}`)); err == nil || !strings.Contains(err.Error(), "changed its keys again") {
		t.Errorf("error = %v", err)
	}
	do(t, d, "copyBankKeys", `{"code":"velmora","what":"both"}`)
	if !strings.Contains(p.copied, "BEGIN PUBLIC KEY") || !strings.Contains(p.copied, "Fingerprint") {
		t.Errorf("copied %q", p.copied)
	}
}

func TestDeskApplication(t *testing.T) {
	p, d := sample(t, "empty")
	p.own("jadewater")
	if v := do(t, d, "addApp", `{"slug":"`+treasury+`"}`).(viewState); appOf(v, treasury).Days != 365 {
		t.Fatalf("apps = %+v", v.Apps)
	}
	do(t, d, "copyFingerprint", `{"slug":"`+treasury+`"}`)
	if fp := appOf(d.state(), treasury).FP; fp == "" || p.copied != fp {
		t.Errorf("copied %q, want the fingerprint %q", p.copied, fp)
	}
	v := do(t, d, "download", `{"slug":"`+treasury+`"}`).(viewState)
	first := filepath.Join(p.docs(), "Rapid Treasury.xlsm")
	if appOf(v, treasury).Found != first {
		t.Fatalf("found = %q", appOf(v, treasury).Found)
	}
	do(t, d, "showFile", `{"slug":"`+treasury+`"}`)
	do(t, d, "openLink", `{"slug":"`+treasury+`","code":"jadewater"}`)
	do(t, d, "info", `{"slug":"`+treasury+`"}`)
	if len(p.opened) != 3 || p.opened[0] != "show "+first || !strings.HasPrefix(p.opened[1], "web https://portal.jadewater.example/dashboard/upload-keys?app="+treasury) || p.opened[2] != "web https://rapid.example/treasury" {
		t.Errorf("opened = %q", p.opened)
	}
	if _, err := d.call("openLink", json.RawMessage(`{"slug":"`+treasury+`","code":"velmora"}`)); err == nil {
		t.Error("a bank that isn't here has a link")
	}
	path := do(t, d, "saveKeys", `{"slug":"`+treasury+`"}`).(string)
	b, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(b), "PRIVATE") || !strings.Contains(string(b), appOf(v, treasury).FP) {
		t.Errorf("keys file: %v\n%s", err, b)
	}
	fp := appOf(v, treasury).FP
	v = do(t, d, "renew", `{"slug":"`+treasury+`","days":91}`).(viewState)
	if a := appOf(v, treasury); a.Days != 91 || a.FP == fp {
		t.Errorf("renewed = %+v", a)
	}
	if _, err := d.call("addApp", json.RawMessage(`{"slug":"a b"}`)); err == nil {
		t.Error("a bad slug was accepted")
	}
}

func TestDeskCatalogDates(t *testing.T) {
	_, d := sample(t, "changed")
	v := d.state()
	find := func(slug, code string) *offer {
		for _, o := range appOf(v, slug).Offers {
			if o.Code == code {
				return &o
			}
		}
		return nil
	}
	if o := find(tally, "cinderhay"); o == nil || !o.New {
		t.Errorf("new offer = %+v", o)
	}
	if o := find(treasury, "cinderhay"); o == nil || o.Ended != "20 Dec 2026" {
		t.Errorf("ended offer = %+v", o)
	}
	if o := find(tally, "jadewater"); o == nil || o.New || o.Ended != "" {
		t.Errorf("offer = %+v", o)
	}
	now := d.now()
	if got := offersOn([]directory.Offer{{Code: "a", Since: "2026-12-23"}, {Code: "b", Since: "2026-12-22"}, {Code: "c", Until: "2026-12-23"}, {Code: "d", Until: "2026-12-22"}}, now); len(got) != 3 || !got[0].New || got[1].Ended != "" || got[2].Ended == "" {
		t.Errorf("offersOn = %+v", got)
	}
	if offersOn(nil, now) != nil || offersOn([]directory.Offer{}, now) == nil {
		t.Error("not stated and none are the same")
	}
}

func TestDeskCatalogOffline(t *testing.T) {
	p, d := sample(t, "offline")
	v := d.state()
	if v.Catalog.State != "none" || len(v.Banks) != 1 || v.Banks[0].Name != "jadewater" {
		t.Errorf("state = %+v", v)
	}
	p.offline = false
	v = do(t, d, "catalog", `{"on":true}`).(viewState)
	if v.Catalog.State != "ok" || v.Banks[0].Name != "Jadewater Bank" {
		t.Errorf("state = %+v", v)
	}
	logo := v.Banks[0].Logo
	if m := do(t, d, "logos", `{"list":["`+logo+`"]}`).(map[string]string); !strings.HasPrefix(m[logo], "data:image/png;base64,") {
		t.Errorf("logo = %.40q", m[logo])
	}
	p.offline = true
	v = do(t, d, "catalog", `{"on":true}`).(viewState)
	if v.Catalog.State != "stale" || v.Banks[0].Name != "Jadewater Bank" {
		t.Errorf("state = %+v", v.Catalog.State)
	}
	if m := do(t, d, "logos", `{"list":["`+logo+`"]}`).(map[string]string); m[logo] == "" {
		t.Error("the saved logo isn't used")
	}
}

func TestDeskSettings(t *testing.T) {
	p, d := sample(t, "four")
	v := do(t, d, "configure", `{"port":"18500","proxy":{"on":true,"host":"proxy.example","port":"8080","user":"me","password":"p w"}}`).(viewState)
	if v.Port != "18500" || p.proxy != "http://me:p%20w@proxy.example:8080" {
		t.Errorf("port %s, proxy %s", v.Port, p.proxy)
	}
	for _, bad := range []string{`{"port":"80"}`, `{"port":"18500","proxy":{"on":true,"host":""}}`} {
		if _, err := d.call("configure", json.RawMessage(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestDeskPortTaken(t *testing.T) {
	p, d := sample(t, "port")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, p.inst.Port, _ = net.SplitHostPort(l.Addr().String())
	p.inst.Proxy = "http://me@proxy.example:8080"
	f := do(t, d, "start", "").(startFailure)
	if f.Failed != "port" || f.Free == "" {
		t.Fatalf("start = %+v", f)
	}
	p.startErr = nil
	v := do(t, d, "usePort", "").(viewState)
	if v.Service != "running" || v.Port == p.inst.Address || p.proxy != "http://me@proxy.example:8080" {
		t.Errorf("state = %+v, proxy %s", v, p.proxy)
	}
}

func TestHelperAnswersOnlyItsOps(t *testing.T) {
	p, _ := sample(t, "four")
	a, b := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- serveHelper(NewApp(p, "1.8.0"), b) }()
	enc, dec := json.NewEncoder(a), json.NewDecoder(a)
	ask := func(op string) (r helperReply) {
		enc.Encode(helperRequest{Op: op})
		if err := dec.Decode(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := ask("status"); r.Error != "" || !json.Valid(r.Result.Report) {
		t.Errorf("status = %+v", r)
	}
	if r := ask("run"); r.Error == "" {
		t.Error("an unknown op was done")
	}
	a.Close()
	if <-done == nil {
		t.Error("the helper goes on without a window")
	}
}

func TestPageMessages(t *testing.T) {
	html, token := buildPage("m=>0", pageCSP)
	if strings.Contains(html, "{{") {
		t.Error("a placeholder is left in the page")
	}
	if len(html) > 1<<20 {
		t.Errorf("the page is %d bytes; NavigateToString takes 2 MB", len(html))
	}
	if _, ok := readMessage(token, `{"id":1,"method":"state","token":"`+token+`"}`); !ok {
		t.Error("the page's message is refused")
	}
	if _, ok := readMessage(token, `{"id":1,"method":"state","token":""}`); ok {
		t.Error("a message without the token is accepted")
	}
	if got := replyJS(3, "</script>\u2028", nil); strings.Contains(got, "<") || strings.Contains(got, "\u2028") {
		t.Errorf("reply = %q", got)
	}
}
