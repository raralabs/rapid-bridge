package main

import "testing"

func TestParseRenew(t *testing.T) {
	o, err := parseArgs([]string{"--renew", "rara-rapid-excel-treasury"})
	if err != nil || o.renew != "rara-rapid-excel-treasury" || o.upload != "" {
		t.Fatalf("parseArgs = %+v, %v", o, err)
	}
	if _, err := parseArgs([]string{"--renew", "a", "--upload", "a"}); err == nil {
		t.Fatal("--renew with --upload was accepted")
	}
}
