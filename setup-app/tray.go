package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"
	"unicode/utf16"
)

// The icon near the clock: what it shows and when it speaks up. It is this
// program again, started with --tray for everyone who signs in, without the
// window's page. tray_windows.go puts it on the taskbar.

// hideIconSetting is this person's choice: "1" when the icon is hidden.
const hideIconSetting = "HideIcon"

// trayTodo is something that needs the person. Args open the window there.
type trayTodo struct {
	Menu string
	Tip  string
	Args []string
}

type trayLook struct {
	Icon string
	Tip  string
	Head string
	Todo []trayTodo
	// Power is the menu's Start or Stop; "" while neither makes sense.
	Power string
}

// lookOf works out the icon. failed is when the bridge could not start;
// until it runs again, Windows trying once more doesn't change that.
func lookOf(service string, failed bool, apps []viewApp) trayLook {
	word := map[string]string{"running": "running", "starting": "starting", "stopping": "stopping"}[service]
	if word == "" {
		word = "stopped"
	}
	l := trayLook{Tip: "Rapid Bridge: " + word, Head: "Rapid Bridge is " + word}
	if failed {
		l.Tip, l.Head = "Rapid Bridge: couldn't start", "Rapid Bridge couldn't start"
		l.Todo = append(l.Todo, trayTodo{Menu: "See why it couldn't start", Args: []string{"--start"}})
	}
	for _, a := range dueApps(apps) {
		s := "Renew the keys for " + a.Name
		l.Todo = append(l.Todo, trayTodo{Menu: s, Tip: s + ".", Args: []string{"--renew", a.Slug}})
	}
	busy := !failed && (word == "starting" || word == "stopping")
	switch {
	case busy:
		l.Icon = iconBusy
	case word == "running" && len(l.Todo) > 0:
		l.Icon = iconWarn
	case word == "running":
		l.Icon = iconRunning
	case len(l.Todo) > 0:
		l.Icon = iconWarnOff
	default:
		l.Icon = iconStopped
	}
	if !busy {
		l.Power = "Start"
		if word == "running" {
			l.Power = "Stop"
		}
	}
	if !busy && !failed && len(l.Todo) == 1 {
		l.Tip += ". " + l.Todo[0].Tip
	} else if !busy && !failed && len(l.Todo) > 1 {
		l.Tip += fmt.Sprintf(". %d things need you.", len(l.Todo))
	}
	l.Tip = cut(l.Tip, 127)
	return l
}

// dueApps are the applications whose keys expire within 30 days, or have:
// the ones the window warns about (soon in ui/app.js), soonest first.
func dueApps(apps []viewApp) []viewApp {
	var due []viewApp
	for _, a := range apps {
		if a.Until != "" && a.Days <= 30 {
			due = append(due, a)
		}
	}
	sort.SliceStable(due, func(i, j int) bool { return due[i].Days < due[j].Days })
	return due
}

// cut shortens a text to what Windows has room for, counted as it counts.
func cut(s string, max int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= max {
		return s
	}
	u = u[:max-1]
	if last := u[len(u)-1]; last >= 0xd800 && last < 0xdc00 { // half a character
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u)) + "…"
}

// trayNote is a Windows notification. Clicking it opens the window there.
type trayNote struct {
	Title, Text string
	Args        []string
}

// trayTold is what this person was already told: for each application, the
// day its keys expire and how close that was.
type trayTold map[string]string

// keyNote says that keys are about to expire: 30 days before, a week
// before, the day before, and once they have. Several at once are one
// notification.
func keyNote(apps []viewApp, told trayTold) *trayNote {
	due := dueApps(apps)
	var fresh []viewApp
	for _, a := range due {
		step := "expired"
		for _, s := range []int{30, 7, 1} {
			if a.Days >= 0 && a.Days <= s {
				step = fmt.Sprint(s)
			}
		}
		if now := a.Until + " " + step; told[a.Slug] != now {
			told[a.Slug] = now
			fresh = append(fresh, a)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	a := fresh[0]
	n := trayNote{Title: "Renew the keys for " + a.Name, Text: "They stop working on " + a.Until + ".", Args: []string{"--renew", a.Slug}}
	if a.Days < 0 {
		n.Text = "They stopped working on " + a.Until + "."
	} else if a.Days == 0 {
		n.Text = "They stop working today."
	}
	if len(fresh) > 1 {
		n.Title, n.Args = fmt.Sprintf("Renew the keys for %d applications", len(fresh)), nil
		n.Text = "The first are for " + a.Name + ". " + n.Text
	}
	n.Title, n.Text = cut(n.Title, 63), cut(n.Text, 255)
	return &n
}

var failedNote = trayNote{Title: "Rapid Bridge couldn't start", Text: "Programs on this PC can't reach your banks. Click to see why.", Args: []string{"--start"}}

// failWatch decides when the bridge counts as failed. Windows starts it
// again 10 seconds after a crash, so one that comes back by then is no news.
type failWatch struct {
	since time.Time
	sure  bool // the person clicked Start and saw it fail
	told  bool
}

const failWait = 20 * time.Second

// see takes the service's state, and whether it ended with an error. tell
// is true once for each failure.
func (w *failWatch) see(service string, badExit bool, now time.Time) (failed, tell bool) {
	switch {
	case service == "running" || service == "missing" || service == "stopped" && !badExit:
		*w = failWatch{}
	case service == "stopped" && w.since.IsZero():
		w.since = now
	}
	failed = !w.since.IsZero() && (w.sure || now.Sub(w.since) >= failWait)
	tell = failed && !w.told
	w.told = w.told || failed
	return failed, tell
}

// startFailed is for a Start in the icon's menu: there is no doubt then.
func (w *failWatch) startFailed(now time.Time) {
	if w.since.IsZero() {
		w.since = now
	}
	w.sure, w.told = true, false
}

func loadTold(path string) trayTold {
	var told trayTold
	if b, err := os.ReadFile(path); err == nil {
		json.Unmarshal(b, &told)
	}
	if told == nil {
		told = trayTold{}
	}
	return told
}

// trayApps are the applications the bridge has, from the bridge itself when
// ask is true and it runs, or else from the window's last copy.
func trayApps(sys deskSystem, version string, now func() time.Time, ask bool) []viewApp {
	inst, err := sys.Install()
	if err != nil {
		return nil
	}
	d := newDesk(sys, version, startPage{})
	d.now = now
	if ask {
		if s := sys.ServiceState(); s == "running" {
			d.readReport(inst, s)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var r setupReport
	if d.report == nil || d.report.Home != inst.Home || json.Unmarshal(d.report.Setup, &r) != nil {
		return nil
	}
	_, apps := d.viewSetup(&r)
	return apps
}
