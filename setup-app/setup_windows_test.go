//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The progress of an install and the window's answers take turns on a real
// pipe: neither side may read while the other's write waits for it.
func TestHelperProgressOnAPipe(t *testing.T) {
	var c *exec.Cmd
	p, err := startHelper(launch("installs", &c))
	if err != nil {
		t.Fatal(err)
	}
	enc, dec := json.NewEncoder(p), json.NewDecoder(p)
	for _, stopAt := range []int{101, 50} {
		done := make(chan error, 1)
		var r helperReply
		seen := 0
		go func() {
			var err error
			r, err = askHelper(enc, dec, helperRequest{Op: opInstall, Args: opArgs{MSI: &msiRequest{}}}, func(pct int, _ string) bool { seen++; return pct < stopAt })
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil || r.Result.MSI == nil || r.Result.MSI.ok() != (stopAt > 100) || seen < 6 {
				t.Errorf("stop at %d: %+v, %v, after %d", stopAt, r, err, seen)
			}
		case <-time.After(20 * time.Second):
			c.Process.Kill()
			t.Fatal("the window and the helper wait for each other")
		}
	}
	p.Close()
	c.Wait()
}

func TestCopyChecked(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "a.msi")
	os.WriteFile(from, []byte("msi"), 0o600)
	sum := sha256.Sum256([]byte("msi"))
	if err := copyChecked(from, filepath.Join(dir, "b.msi"), hex.EncodeToString(sum[:])); err != nil {
		t.Error(err)
	}
	os.WriteFile(from, []byte("another"), 0o600)
	if err := copyChecked(from, filepath.Join(dir, "c.msi"), hex.EncodeToString(sum[:])); err == nil {
		t.Error("a changed file was accepted")
	}
	if err := copyChecked(from, filepath.Join(dir, "d.msi"), ""); err == nil {
		t.Error("a file without a checksum was accepted")
	}
}

// Deleting the bridge's folder must not follow a junction out of it.
func TestRemoveTreeStaysInside(t *testing.T) {
	dir := t.TempDir()
	keep, tree := filepath.Join(dir, "keep"), filepath.Join(dir, "tree")
	os.MkdirAll(keep, 0o700)
	os.MkdirAll(filepath.Join(tree, "sub"), 0o700)
	os.WriteFile(filepath.Join(keep, "x"), nil, 0o600)
	os.WriteFile(filepath.Join(tree, "sub", "y"), nil, 0o600)
	junction := func(at string) {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, keep).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	junction(filepath.Join(tree, "link"))
	junction(filepath.Join(dir, "root"))
	if err := removeTree(tree); err != nil {
		t.Error(err)
	}
	if err := removeTree(filepath.Join(dir, "root")); err == nil {
		t.Error("a junction was deleted as if it were the folder")
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Error("the folder is still there")
	}
	if _, err := os.Stat(filepath.Join(keep, "x")); err != nil {
		t.Error("a file outside the folder was deleted")
	}
	if err := (winSystem{}).DeleteHome(keep); err == nil {
		t.Error("another folder would be deleted")
	}
}

func TestRecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Rapid Bridge test file.txt")
	os.WriteFile(path, []byte("x"), 0o600)
	s := &winDesk{}
	if err := s.Recycle(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the file is still there")
	}
	if err := s.Recycle(path); err == nil {
		t.Error("a file that isn't there was moved")
	}
}
