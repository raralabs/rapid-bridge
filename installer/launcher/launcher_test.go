package main

import (
	"reflect"
	"testing"
)

func TestArgs(t *testing.T) {
	p, err := parseArgs([]string{"PORTAL=portal.bankabc.rapidlinks.io", "app=rara-rapid-excel-treasury"})
	if err != nil || p.prop("APP") != "rara-rapid-excel-treasury" {
		t.Fatalf("parseArgs = %+v, %v", p, err)
	}
	for _, bad := range [][]string{{"/elevated", "x"}, {"/documents", "d"}, {"GET=rapid-treasury"}, {"/extract", "x", "/quiet"}, {"/log"}} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("%q accepted", bad)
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
	want := []string{"--install", "r.msi", "--sha256", "ab", "--prop", "PORT=18500", "--prop", "START_WITH_WINDOWS=1", "--log", `C:\l.log`,
		"--bank", "abcbank", "--app", "rara-rapid-excel-treasury"}
	if got := setupArgs(p, "r.msi", "ab"); !reflect.DeepEqual(got, want) {
		t.Errorf("setupArgs = %q", got)
	}
	if got := setupArgs(plan{}, "r.msi", "ab"); !reflect.DeepEqual(got, []string{"--install", "r.msi", "--sha256", "ab"}) {
		t.Errorf("no settings: %q", got)
	}
}
