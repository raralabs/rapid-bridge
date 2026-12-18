package cache

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"os"
	"path/filepath"
	"testing"
	"time"

	"rapid-bridge/pkg/util"
)

// fileLoader hands out a fixed key per file content, so a test can tell
// which version of a file was loaded.
type fileLoader struct {
	rsa   map[string]*rsa.PublicKey
	ed    map[string]ed25519.PublicKey
	loads int
}

func (l *fileLoader) LoadPrivateKey(string) (any, error) { return nil, os.ErrNotExist }

func (l *fileLoader) LoadPublicKey(path string) (any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	l.loads++
	if k, ok := l.rsa[string(b)]; ok {
		return k, nil
	}
	return l.ed[string(b)], nil
}

type quietLogger struct{}

func (quietLogger) Debug(string, ...interface{}) {}
func (quietLogger) Info(string, ...interface{})  {}
func (quietLogger) Warn(string, ...interface{})  {}
func (quietLogger) Error(string, ...interface{}) {}
func (quietLogger) Panic(string, ...interface{}) {}
func (quietLogger) Fatal(string, ...interface{}) {}
func (quietLogger) Sync() error                  { return nil }

func TestBankKeysReloadWhenFilesChange(t *testing.T) {
	t.Chdir(t.TempDir())

	newKeys := func() (*rsa.PublicKey, ed25519.PublicKey) {
		r, err := rsa.GenerateKey(rand.Reader, 1024)
		if err != nil {
			t.Fatal(err)
		}
		e, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return &r.PublicKey, e
	}
	r1, e1 := newKeys()
	r2, e2 := newKeys()
	l := &fileLoader{
		rsa: map[string]*rsa.PublicKey{"rsa-1": r1, "rsa-2": r2},
		ed:  map[string]ed25519.PublicKey{"ed-1": e1, "ed-2": e2},
	}
	c := &KeyCacheAdapter{bankCache: map[string]bankEntry{}, loader: l, logger: quietLogger{}}

	rsaPath, edPath := util.GetBankRSAPublicKeyPath("abcbank"), util.GetBankEd25519PublicKeyPath("abcbank")
	if err := os.MkdirAll(filepath.Dir(rsaPath), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string, when time.Time) {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	first := time.Now().Add(-time.Hour)
	write(rsaPath, "rsa-1", first)
	write(edPath, "ed-1", first)

	k, err := c.bankKeys("abcbank")
	if err != nil || k.RSAPublicKey != r1 || !k.EDPublicKey.Equal(e1) {
		t.Fatalf("first load: %v", err)
	}
	if _, err := c.bankKeys("abcbank"); err != nil || l.loads != 2 {
		t.Fatalf("unchanged files were loaded again (%d loads, %v)", l.loads, err)
	}

	// The bank is added again with new keys: the next request uses them.
	write(rsaPath, "rsa-2", first.Add(time.Minute))
	write(edPath, "ed-2", first.Add(time.Minute))
	k, err = c.bankKeys("abcbank")
	if err != nil || k.RSAPublicKey != r2 || !k.EDPublicKey.Equal(e2) {
		t.Fatalf("after the keys changed, got the old keys (%v)", err)
	}

	// The bank is removed: the request fails instead of using stale keys.
	if err := os.Remove(edPath); err != nil {
		t.Fatal(err)
	}
	if _, err := c.bankKeys("abcbank"); err == nil {
		t.Fatal("a removed key file still gave keys")
	}
}
