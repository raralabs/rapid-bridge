package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"rapid-bridge/constants"
	keymanagementfs "rapid-bridge/internal/adapter/keymanagement_fs"
	"rapid-bridge/pkg/keyupload"
)

func TestSetupBankKeys(t *testing.T) {
	data := t.TempDir()
	os.WriteFile(filepath.Join(data, "core.json"), []byte(`{"registered_banks": ["abcbank", "nokeys", "half"]}`), 0o600)
	saver := keymanagementfs.NewFSKeySaver()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	abc := filepath.Join(data, constants.Bank, "abcbank")
	for _, err := range []error{
		saver.SaveEd25519PublicKeyToPEM(pub, filepath.Join(abc, constants.Ed25519PublicKeyFile)),
		saver.SaveRSAPublicKeyToPEM(&key.PublicKey, filepath.Join(abc, constants.RSAPublicKeyFile)),
		saver.SaveRSAPublicKeyToPEM(&key.PublicKey, filepath.Join(data, constants.Bank, "half", constants.RSAPublicKeyFile)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	r, err := ReadSetup(data)
	if err != nil || len(r.Banks) != 3 {
		t.Fatalf("ReadSetup = %+v, %v", r, err)
	}
	if r.Banks[1].PublicKeys != nil || r.Banks[2].PublicKeys != nil {
		t.Error("a bank without both keys must have none in the report")
	}
	k := r.Banks[0].PublicKeys
	if k == nil || k.Received.IsZero() || !r.Banks[0].HasKeys {
		t.Fatalf("keys = %+v", k)
	}
	fp, err := keyupload.BankFingerprint(k.Ed25519, k.RSA)
	if err != nil || !regexp.MustCompile(`^([0-9A-Z]{4}-){3}[0-9A-Z]{4}$`).MatchString(fp) {
		t.Errorf("fingerprint = %q, %v", fp, err)
	}
}
