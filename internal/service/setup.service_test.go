package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rapid-bridge/constants"
	keymanagementfs "rapid-bridge/internal/adapter/keymanagement_fs"
	"rapid-bridge/pkg/keyupload"
)

func TestSetupUploadLinks(t *testing.T) {
	data := t.TempDir()
	write := func(path string, v any) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(v)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const app = "rara-rapid-excel-treasury"
	write(filepath.Join(data, "core.json"), map[string]any{
		"registered_applications": []string{app},
		"registered_banks":        []string{"abcbank", "nourl"},
	})
	write(filepath.Join(data, constants.Bank, "abcbank", "abcbank.json"), map[string]string{"bank_rapid_url": "https://portal.abc.example/api/v1"})
	write(filepath.Join(data, constants.Bank, "nourl", "nourl.json"), map[string]string{})
	rsaUntil := time.Date(2027, 12, 16, 9, 0, 0, 0, time.UTC)
	edUntil := rsaUntil.Add(-24 * time.Hour)
	write(filepath.Join(data, constants.Application, app, app+".json"), map[string]any{
		"key_version": newVersion, "rsa_keys_valid_until": rsaUntil, "ed25519_keys_valid_until": edUntil,
	})
	dir := filepath.Join(data, constants.Application, app, newVersion)
	saver := keymanagementfs.NewFSKeySaver()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	for _, err := range []error{
		saver.SaveEd25519PrivateKeyToPEM(priv, filepath.Join(dir, constants.Ed25519PrivateKeyFile)),
		saver.SaveEd25519PublicKeyToPEM(pub, filepath.Join(dir, constants.Ed25519PublicKeyFile)),
		saver.SaveRSAPrivateKeyToPEM(rsaKey, filepath.Join(dir, constants.RSAPrivateKeyFile)),
		saver.SaveRSAPublicKeyToPEM(&rsaKey.PublicKey, filepath.Join(dir, constants.RSAPublicKeyFile)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	report, err := ReadSetup(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Features) != 1 || report.Features[0] != "accounts" {
		t.Fatalf("features: %v", report.Features)
	}
	if len(report.Applications) != 1 {
		t.Fatalf("applications: %+v", report.Applications)
	}
	links := report.Applications[0].UploadLinks
	if len(links) != 1 {
		t.Fatalf("links: %v, want only abcbank's", links)
	}
	link := links["abcbank"]
	if !strings.HasPrefix(link, "https://portal.abc.example"+keyupload.Path+"?app="+app+"&v="+newVersion+"&until=2027-12-15&") {
		t.Fatalf("link: %s", link)
	}
}
