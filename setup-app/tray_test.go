package main

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLookOf(t *testing.T) {
	ok := viewApp{Slug: "a", Name: "Alpha", Until: "1 Jan 2028", Days: 300}
	soon := viewApp{Slug: "b", Name: "Beta", Until: "3 Jan 2027", Days: 12}
	over := viewApp{Slug: "c", Name: "Gamma", Until: "20 Dec 2026", Days: -2}
	unknown := viewApp{Slug: "d", Name: "Delta"}
	for _, c := range []struct {
		service string
		failed  bool
		apps    []viewApp
		icon    string
		tip     string
		head    string
		first   []string
		power   string
	}{
		{"running", false, []viewApp{ok, unknown}, iconRunning, "Rapid Bridge: running", "Rapid Bridge is running", nil, "Stop"},
		{"stopped", false, nil, iconStopped, "Rapid Bridge: stopped", "Rapid Bridge is stopped", nil, "Start"},
		{"starting", false, []viewApp{soon}, iconBusy, "Rapid Bridge: starting", "Rapid Bridge is starting", []string{"--renew", "b"}, ""},
		{"stopping", false, nil, iconBusy, "Rapid Bridge: stopping", "Rapid Bridge is stopping", nil, ""},
		{"running", false, []viewApp{ok, soon}, iconWarn, "Rapid Bridge: running. Renew the keys for Beta.", "Rapid Bridge is running", []string{"--renew", "b"}, "Stop"},
		{"stopped", false, []viewApp{soon, over}, iconWarnOff, "Rapid Bridge: stopped. 2 things need you.", "Rapid Bridge is stopped", []string{"--renew", "c"}, "Start"},
		{"stopped", true, nil, iconWarnOff, "Rapid Bridge: couldn't start", "Rapid Bridge couldn't start", []string{"--start"}, "Start"},
		// Windows keeps trying: the icon doesn't blink.
		{"starting", true, []viewApp{soon}, iconWarnOff, "Rapid Bridge: couldn't start", "Rapid Bridge couldn't start", []string{"--start"}, "Start"},
	} {
		l := lookOf(c.service, c.failed, c.apps)
		var first []string
		if len(l.Todo) > 0 {
			first = l.Todo[0].Args
		}
		if l.Icon != c.icon || l.Tip != c.tip || l.Head != c.head || l.Power != c.power || !reflect.DeepEqual(first, c.first) {
			t.Errorf("%s failed=%v: %+v", c.service, c.failed, l)
		}
	}
	soon.Name = strings.Repeat("😀", 100)
	if l := lookOf("running", false, []viewApp{soon}); len([]rune(l.Tip)) >= 127 || !strings.HasSuffix(l.Tip, "😀…") {
		t.Errorf("long tip = %q", l.Tip)
	}
}

func TestKeyNote(t *testing.T) {
	told := trayTold{}
	at := func(days ...int) *trayNote {
		var apps []viewApp
		for i, d := range days {
			apps = append(apps, viewApp{Slug: string(rune('a' + i)), Name: "App " + string(rune('A'+i)), Until: "3 Jan 2027", Days: d})
		}
		return keyNote(apps, told)
	}
	if n := at(31); n != nil {
		t.Errorf("31 days: %+v", n)
	}
	said := map[int]bool{30: true, 7: true, 1: true, -1: true}
	for d := 30; d >= -3; d-- {
		n := at(d)
		if (n != nil) != said[d] {
			t.Errorf("%d days: %+v", d, n)
		}
		if n != nil && (n.Title != "Renew the keys for App A" || !reflect.DeepEqual(n.Args, []string{"--renew", "a"})) {
			t.Errorf("%d days: %+v", d, n)
		}
	}
	if n := at(-3, 5, 20); n == nil || n.Title != "Renew the keys for 2 applications" || n.Text != "The first are for App B. They stop working on 3 Jan 2027." || n.Args != nil {
		t.Errorf("two more: %+v", n)
	}
	// New keys, which then come close too.
	if n := keyNote([]viewApp{{Slug: "a", Name: "App A", Until: "3 Jan 2028", Days: 0}}, told); n == nil || n.Text != "They stop working today." {
		t.Errorf("new keys: %+v", n)
	}
}

func TestFailWatch(t *testing.T) {
	var w failWatch
	now := time.Now()
	step := func(after time.Duration, service string, bad, failed, tell bool) {
		t.Helper()
		now = now.Add(after)
		if f, s := w.see(service, bad, now); f != failed || s != tell {
			t.Errorf("%s bad=%v: failed %v, tell %v", service, bad, f, s)
		}
	}
	step(0, "stopped", false, false, false) // stopped by a person
	step(time.Hour, "running", false, false, false)
	step(time.Second, "stopped", true, false, false) // a crash
	step(10*time.Second, "starting", true, false, false)
	step(time.Second, "running", false, false, false)
	step(time.Second, "stopped", true, false, false) // and one that stays
	step(10*time.Second, "starting", true, false, false)
	step(10*time.Second, "stopped", true, true, true)
	step(10*time.Second, "starting", true, true, false)
	step(time.Hour, "stopped", true, true, false)
	step(time.Second, "running", false, false, false)
	step(time.Second, "stopped", true, false, false)
	w.startFailed(now)
	step(time.Second, "stopped", true, true, true)
	step(time.Second, "stopped", false, false, false)
}

func TestTrayApps(t *testing.T) {
	p, d := sample(t, "busy")
	clock := func() time.Time { return p.now }
	if a := trayApps(p, "1.8.0", clock, false); a != nil {
		t.Errorf("never seen, not asked: %+v", a)
	}
	d.state() // a window saves what it saw
	before := p.reports
	a := trayApps(p, "1.8.0", clock, false)
	if len(a) != 2 || p.reports != before {
		t.Fatalf("from the copy: %+v, asked %d times", a, p.reports-before)
	}
	if due := dueApps(a); len(due) != 1 || due[0].Name != "Rapid for TallyPrime" || due[0].Days != 12 {
		t.Errorf("due = %+v", due)
	}
	p.addApp("acme-erp", 3)
	if a = trayApps(p, "1.8.0", clock, true); len(dueApps(a)) != 2 {
		t.Errorf("asked: %+v", a)
	}
	p.StopService()
	if a = trayApps(p, "1.8.0", clock, true); len(a) != 3 {
		t.Errorf("stopped: %+v", a)
	}
	if p.asked != 0 {
		t.Error("the icon asked Windows for permission")
	}
	p.missing = true
	if a = trayApps(p, "1.8.0", clock, true); a != nil {
		t.Errorf("uninstalled: %+v", a)
	}
}

func TestIconSetting(t *testing.T) {
	p, d := sample(t, "four")
	if !d.state().Icon {
		t.Error("the icon is hidden at first")
	}
	if v := do(t, d, "icon", `{"on":false}`).(viewState); v.Icon || len(p.opened) != 0 {
		t.Errorf("hidden: icon %v, opened %v", v.Icon, p.opened)
	}
	if v := do(t, d, "icon", `{"on":true}`).(viewState); !v.Icon || !reflect.DeepEqual(p.opened, []string{"icon"}) {
		t.Errorf("shown: icon %v, opened %v", v.Icon, p.opened)
	}
	if p.asked != 0 {
		t.Error("Windows asked for permission")
	}
}

func TestTrayArgs(t *testing.T) {
	o, err := parseArgs([]string{"--start"})
	if s := startPageOf(o); err != nil || s.Route != "home" || !s.Start {
		t.Errorf("--start = %+v, %v", s, err)
	}
	for _, a := range []string{"--tray", "--close-icons", "--show-icons"} {
		if o, err := parseArgs([]string{a}); err != nil || !(o.tray || o.closeIcons || o.showIcons) {
			t.Errorf("%s: %+v, %v", a, o, err)
		}
	}
}

func TestIconComesBack(t *testing.T) {
	for scene, want := range map[string]int{"update": 1, "same": 1, "install": 0} {
		p, d := sample(t, scene)
		d.useOptions(p.opts)
		p.msi = msiResult{Code: msiCancelled, Log: p.msi.Log}
		do(t, d, "install", `{"port":"`+ownPort()+`"}`)
		n := 0
		for _, o := range p.opened {
			if o == "icon" {
				n++
			}
		}
		if n != want {
			t.Errorf("%s cancelled: the icon was started %d times, want %d", scene, n, want)
		}
	}
	p, d := sample(t, "uninstallfail")
	d.useOptions(p.opts)
	do(t, d, "uninstall", `{}`)
	if !reflect.DeepEqual(p.opened, []string{"icon"}) {
		t.Errorf("failed uninstall: opened %v", p.opened)
	}
}
