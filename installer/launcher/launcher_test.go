package main

import (
	"reflect"
	"strings"
	"testing"

	"rapid-bridge/pkg/handoff"
)

func TestElevatedSwitch(t *testing.T) {
	nonce := strings.Repeat("aB3", 8)
	p, err := parseArgs([]string{"/elevated", nonce, "/documents", `C:\Users\a\Documents`, "PORTAL=portal.bankabc.rapidlinks.io", "APP=rara-rapid-excel-treasury"})
	if err != nil || p.elevated != nonce || p.documents != `C:\Users\a\Documents` || p.prop("APP") != "rara-rapid-excel-treasury" {
		t.Fatalf("parseArgs = %+v, %v", p, err)
	}
	for _, bad := range [][]string{
		{"/elevated"}, {"/elevated", "short"}, {"/elevated", "has space in it 1234"},
		{"/extract", "x", "/elevated", nonce, "/documents", "d"},
		{"/elevated", nonce}, {"/documents", "d"},
	} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, gone := range []string{"GET=rapid-treasury", "GET_NAME=Rapid Treasury"} {
		if _, err := parseArgs([]string{gone}); err == nil {
			t.Errorf("%s accepted", gone)
		}
	}
}

func TestMsiexecLine(t *testing.T) {
	p, _ := parseArgs([]string{"/quiet", "PORT=18500"})
	if got := msiexecLine("msiexec.exe", "r.msi", p); got != `"msiexec.exe" /i "r.msi" /qn PORT="18500"` {
		t.Errorf("quiet: %s", got)
	}
}

func TestSetupArgs(t *testing.T) {
	p, _ := parseArgs([]string{"BANK=abcbank", "APP=rara-rapid-excel-treasury", "PORT=18500", "START_WITH_WINDOWS=1", "/log", `C:\l.log`})
	want := []string{"--install", "r.msi", "--prop", "PORT=18500", "--prop", "START_WITH_WINDOWS=1", "--log", `C:\l.log`,
		"--bank", "abcbank", "--app", "rara-rapid-excel-treasury", "--handoff", "N", "--documents", "D"}
	if got := setupArgs(p, "r.msi", "N", "D"); !reflect.DeepEqual(got, want) {
		t.Errorf("setupArgs = %q", got)
	}
	if got := setupArgs(plan{}, "r.msi", "", ""); !reflect.DeepEqual(got, []string{"--install", "r.msi"}) {
		t.Errorf("no settings: %q", got)
	}
}

func TestNonce(t *testing.T) {
	a, err := newNonce()
	b, _ := newNonce()
	if err != nil || !handoff.NonceRE.MatchString(a) || a == b {
		t.Fatalf("newNonce = %q, %q, %v", a, b, err)
	}
}
