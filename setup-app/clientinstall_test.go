package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rapid-bridge/pkg/directory"
)

const tallyAddOn = "sample-tally-installer"

func installerPC(t *testing.T, unsigned bool) (*fakePC, *desk) {
	p, d := sample(t, "four")
	p.offer(tallyAddOn, "Rapid for Tally", "RapidForTally.exe", nil, func(c *directory.RapidClient) { c.Kind = directory.KindInstaller })
	do(t, d, "catalog", `{"on":true}`)
	do(t, d, "addApp", `{"slug":"`+tallyAddOn+`"}`)
	old := allowUnsignedInstallers
	allowUnsignedInstallers = unsigned
	t.Cleanup(func() { allowUnsignedInstallers = old })
	return p, d
}

func left(p *fakePC) int {
	m, _ := filepath.Glob(filepath.Join(p.DataDir(), "installers", "*"))
	return len(m)
}

const runIt, runItYes = `{"slug":"` + tallyAddOn + `"}`, `{"slug":"` + tallyAddOn + `","on":true}`

func TestInstallerSigned(t *testing.T) {
	p, d := installerPC(t, false)
	if a := appOf(d.state(), tallyAddOn); !a.Installer || a.Ran != "" || a.File != "" || a.Version != "1.0.0" {
		t.Fatalf("app = %+v", a)
	}
	p.sig = signature{Signed: true, Signer: "Rara Labs"}
	r := do(t, d, "installClient", runIt).(installerOutcome)
	if r.Ask || r.Cancelled || appOf(*r.State, tallyAddOn).Ran != "1.0.0" || p.ranData != "file of "+tallyAddOn || p.ranWith[0].Unsigned {
		t.Fatalf("outcome = %+v, ran %q with %+v", r, p.ranData, p.ranWith)
	}
	p.exit = clientCancelled
	if r := do(t, d, "installClient", runIt).(installerOutcome); !r.Cancelled {
		t.Errorf("outcome = %+v", r)
	}
	p.exit = 1
	if _, err := d.call("installClient", json.RawMessage(runIt)); err == nil || !strings.Contains(err.Error(), "exit code 1") {
		t.Errorf("error = %v", err)
	}
	if left(p) != 0 {
		t.Error("a download was left behind")
	}
	if _, err := d.call("download", json.RawMessage(runIt)); err == nil {
		t.Error("an installer was saved as a file")
	}
}

func TestInstallerRefused(t *testing.T) {
	for name, c := range map[string]struct {
		allow bool
		sig   signature
		err   error
		says  string
	}{
		"unsigned, not allowed":            {false, signature{}, nil, "isn't signed"},
		"broken":                           {false, signature{Signed: true}, errors.New("bad digest"), "doesn't trust"},
		"broken, unsigned allowed":         {true, signature{Signed: true}, errors.New("bad digest"), "doesn't trust"},
		"someone else's":                   {false, signature{Signed: true, Signer: "Rara Labs Fake"}, nil, "isn't from Rara Labs"},
		"someone else's, unsigned allowed": {true, signature{Signed: true, Signer: "Other"}, nil, "isn't from Rara Labs"},
	} {
		t.Run(name, func(t *testing.T) {
			p, d := installerPC(t, c.allow)
			p.sig, p.sigErr = c.sig, c.err
			asked := len(p.elevated)
			for _, in := range []string{runIt, runItYes} {
				if _, err := d.call("installClient", json.RawMessage(in)); err == nil || !strings.Contains(err.Error(), c.says) {
					t.Errorf("error = %v, want %q", err, c.says)
				}
			}
			if len(p.ranWith) != 0 || len(p.elevated) != asked || left(p) != 0 {
				t.Errorf("ran %v, elevated %v, %d left", p.ranWith, p.elevated[asked:], left(p))
			}
			// The helper decides for itself, whatever the window says.
			if err := checkSignature(c.sig, c.err, true); err == nil {
				t.Error("the helper would run it")
			}
		})
	}
}

func TestInstallerUnsigned(t *testing.T) {
	p, d := installerPC(t, true)
	if err := checkSignature(signature{}, nil, false); !errors.Is(err, errUnsigned) {
		t.Fatalf("without a yes: %v", err)
	}
	if r := do(t, d, "installClient", runIt).(installerOutcome); !r.Ask || len(p.ranWith) != 0 || left(p) != 1 {
		t.Fatalf("outcome = %+v, ran %v", r, p.ranWith)
	}
	do(t, d, "dropInstaller", "")
	if left(p) != 0 {
		t.Error("the refused download is still there")
	}
	do(t, d, "installClient", runIt)
	r := do(t, d, "installClient", runItYes).(installerOutcome)
	if r.Ask || len(p.ranWith) != 1 || !p.ranWith[0].Unsigned || appOf(*r.State, tallyAddOn).Ran != "1.0.0" || left(p) != 0 {
		t.Fatalf("outcome = %+v, ran %+v", r, p.ranWith)
	}
}

func TestInstallerWrongSum(t *testing.T) {
	p, d := installerPC(t, true)
	p.cat.files["https://files.example/"+tallyAddOn] = []byte("FILE of " + tallyAddOn)
	for _, in := range []string{runIt, runItYes} {
		if _, err := d.call("installClient", json.RawMessage(in)); err == nil || !strings.Contains(err.Error(), "SHA-256") {
			t.Errorf("error = %v", err)
		}
	}
	if len(p.ranWith) != 0 {
		t.Error("it ran")
	}
	if e, _ := os.ReadDir(filepath.Join(p.DataDir(), "installers")); len(e) != 0 {
		t.Errorf("left: %v", e)
	}
}
