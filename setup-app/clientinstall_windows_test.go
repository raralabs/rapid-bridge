//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The real signature check, on files every Windows 11 has.
func TestFileSignature(t *testing.T) {
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, b []byte) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if sig, err := fileSignature(put("unsigned.exe", self)); err != nil || sig.Signed {
		t.Errorf("unsigned: %+v, %v", sig, err)
	}
	// Says it has a signature, and what is there is none.
	junk := append([]byte{}, self...)
	pe := int(binary.LittleEndian.Uint32(junk[0x3c:]))
	entry := pe + 24 + 112 + 4*8 // IMAGE_DIRECTORY_ENTRY_SECURITY, 64-bit
	binary.LittleEndian.PutUint32(junk[entry:], uint32(len(junk)))
	binary.LittleEndian.PutUint32(junk[entry+4:], 64)
	junk = append(junk, make([]byte, 64)...)
	if sig, err := fileSignature(put("junk.exe", junk)); err == nil {
		t.Errorf("junk signature: %+v", sig)
	}
	if sig, err := fileSignature(put("text.msi", []byte("not a program"))); err == nil {
		t.Errorf("not a program: %+v", sig)
	}

	edge, err := os.ReadFile(filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`))
	if err != nil {
		t.Skip("no Edge to try a real signature on")
	}
	sig, err := fileSignature(put("edge.exe", edge))
	if err != nil || sig.Signer != "Microsoft Corporation" {
		t.Errorf("signed: %+v, %v", sig, err)
	}
	if err := checkSignature(sig, err, true); err == nil {
		t.Error("another signer's program would run")
	}
	edge[len(edge)/2] ^= 1
	if sig, err := fileSignature(put("changed.exe", edge)); err == nil {
		t.Errorf("changed after signing: %+v", sig)
	}

	// The helper refuses each of these before it runs anything.
	if !elevated() {
		t.Skip("the helper's side needs administrator rights")
	}
	old := allowUnsignedInstallers
	defer func() { allowUnsignedInstallers = old }()
	allowUnsignedInstallers = true
	edge[len(edge)/2] ^= 1
	for name, c := range map[string]struct {
		data []byte
		sum  string
		says string
	}{
		"another signer": {edge, "", "isn't from Rara Labs"},
		"junk signature": {junk, "", "doesn't trust"},
		"changed file":   {self, strings.Repeat("0", 64), "was changed"},
	} {
		if c.sum == "" {
			h := sha256.Sum256(c.data)
			c.sum = hex.EncodeToString(h[:])
		}
		_, err := winSystem{}.RunClientInstaller(clientInstaller{Path: put("x.exe", c.data), SHA256: c.sum, Unsigned: true})
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
