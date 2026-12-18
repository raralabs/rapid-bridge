package handoff

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	pd := filepath.Join(t.TempDir(), "ProgramData")
	nonce := strings.Repeat("aB3", 8)
	good := func() *Handoff {
		return &Handoff{Nonce: nonce, Folder: filepath.Join(pd, FolderPrefix+"0123abcd"), Files: []File{
			{Name: "Rapid Treasury", FileName: "Rapid Treasury.xlsm", Size: 10, SHA256: strings.Repeat("ab", 32), Open: true},
		}}
	}
	enc := func(h *Handoff) string {
		v, err := h.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	h, err := Read(enc(good()), nonce, pd)
	if err != nil || len(h.Files) != 1 || !h.Files[0].Open || h.Path(h.Files[0]) != filepath.Join(pd, FolderPrefix+"0123abcd", "Rapid Treasury.xlsm") {
		t.Fatalf("Read = %+v, %v", h, err)
	}
	if _, err := Read(enc(good()), strings.Repeat("xY9", 8), pd); !errors.Is(err, ErrNone) {
		t.Errorf("another run's: %v", err)
	}
	if _, err := Read("", nonce, pd); !errors.Is(err, ErrNone) {
		t.Errorf("nothing: %v", err)
	}

	bad := map[string]func(*Handoff){
		"folder elsewhere":    func(h *Handoff) { h.Folder = filepath.Join(t.TempDir(), FolderPrefix+"x") },
		"folder name":         func(h *Handoff) { h.Folder = filepath.Join(pd, "Microsoft") },
		"bare prefix":         func(h *Handoff) { h.Folder = filepath.Join(pd, FolderPrefix) },
		"folder climbs":       func(h *Handoff) { h.Folder = filepath.Join(pd, FolderPrefix+"x", "..", "..", "Windows") },
		"file in a subfolder": func(h *Handoff) { h.Files[0].FileName = "a/b.xlsm" },
		"file climbs":         func(h *Handoff) { h.Files[0].FileName = ".." },
		"no size":             func(h *Handoff) { h.Files[0].Size = 0 },
		"bad hash":            func(h *Handoff) { h.Files[0].SHA256 = "abc" },
		"relative save to":    func(h *Handoff) { h.SaveTo = "Documents" },
	}
	for name, change := range bad {
		h := good()
		change(h)
		if _, err := Read(enc(h), nonce, pd); err == nil || errors.Is(err, ErrNone) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
}
