package main

import (
	"strings"
	"testing"
)

func TestMsiProgress(t *testing.T) {
	var p msiProgressState
	if p.percent() != -1 {
		t.Fatal("nothing yet should just move")
	}
	// Writing the script: no measure.
	p.message(msiProgress, "1: 0 2: 500 3: 0 4: 1 ")
	if p.percent() != -1 {
		t.Errorf("script: %d", p.percent())
	}
	// Running it: 1000 ticks, 250 of them reported, then ActionData of 50.
	p.message(msiProgress, "1: 0 2: 1000 3: 0 4: 0 ")
	p.message(msiProgress, "1: 2 2: 250 ")
	if p.percent() != 25 {
		t.Errorf("after 250 of 1000: %d", p.percent())
	}
	p.message(msiProgress, "1: 1 2: 50 3: 1 ")
	p.message(msiActionData, "File: x")
	p.message(msiActionData, "File: y")
	if p.percent() != 35 {
		t.Errorf("after two ActionData of 50: %d", p.percent())
	}
	p.message(msiProgress, "1: 3 2: 1000 ")
	if p.percent() != 17 {
		t.Errorf("after the total doubled: %d", p.percent())
	}
	// Rolling back counts down.
	p.message(msiProgress, "1: 0 2: 100 3: 1 4: 0 ")
	p.message(msiProgress, "1: 2 2: 40 ")
	if p.percent() != 60 {
		t.Errorf("rollback: %d", p.percent())
	}
	if !p.message(msiActionStart, "Action 12:34:56: InstallFiles. Copying new files") || p.action != "Copying new files" {
		t.Errorf("action = %q", p.action)
	}
	if p.message(msiActionStart, "Action 12:34:57: RB_Configure. ") || p.action != "Copying new files" {
		t.Errorf("an action with no description changed it to %q", p.action)
	}
}

func TestMsiCommandLine(t *testing.T) {
	got := msiCommandLine(map[string]string{"START_WITH_WINDOWS": "0", "PROXY_URL": `http://u:p"w@proxy:8080`, "REBOOT": "ReallySuppress"})
	want := `PROXY_URL="http://u:p""w@proxy:8080" REBOOT="ReallySuppress" START_WITH_WINDOWS="0"`
	if got != want {
		t.Errorf("msiCommandLine = %s", got)
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.4.0", "1.5.0", -1}, {"1.10.0", "1.9.0", 1}, {"1.5.0", "1.5.0", 0}, {"1.5", "1.5.0", 0}, {"0", "1.0.0", -1}} {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%s, %s) = %d", c.a, c.b, got)
		}
	}
}

func TestInstallArgs(t *testing.T) {
	o, err := parseArgs([]string{"--install", `C:\t\r.msi`, "--prop", "PORT=18500", "--prop", "proxy_url=http://p:8080",
		"--handoff", strings.Repeat("aB3", 8), "--documents", `C:\Users\a\Documents`, "--app", "rara-rapid-excel-treasury"})
	if err != nil || o.install == "" || o.props["PORT"] != "18500" || o.props["PROXY_URL"] != "http://p:8080" || o.app != "rara-rapid-excel-treasury" {
		t.Fatalf("parseArgs = %+v, %v", o, err)
	}
	for _, bad := range [][]string{
		{"--prop", "PORT=1"},                                          // no --install
		{"--install", "r.msi", "--prop", "PORTAL=x"},                  // not a setting the window shows
		{"--install", "r.msi", "--handoff", strings.Repeat("aB3", 8)}, // no --documents
		{"--handoff", strings.Repeat("aB3", 8), "--documents", "d"},   // no --install or --wizard
	} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
