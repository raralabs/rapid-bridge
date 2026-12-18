package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"rapid-bridge/constants"
	"rapid-bridge/pkg/util"
	"sort"
	"strings"
	"time"
)

// SetupReport describes what has been set up in this bridge: the banks it
// can reach and the applications it holds keys for. It contains no secrets
// and no private keys.
type SetupReport struct {
	Banks        []SetupBank        `json:"banks"`
	Applications []SetupApplication `json:"applications"`
}

type SetupBank struct {
	Slug string `json:"slug"`
	// RapidURL is the bank's Rapid URL ending in /api/v1, as given to
	// "init bank --rapidUrl". TokenURL is the OAuth token endpoint under it.
	RapidURL    string `json:"rapid_url"`
	RapidAPIURL string `json:"rapid_api_url"`
	TokenURL    string `json:"token_url"`
	// HasKeys is false until the bank's public keys have been fetched.
	HasKeys bool `json:"has_keys"`
}

type SetupApplication struct {
	Slug string `json:"slug"`
	// KeyVersion is the newest key version made with "init app". It may not
	// have been uploaded to the bank yet.
	KeyVersion            string     `json:"key_version"`
	RSAKeysValidUntil     *time.Time `json:"rsa_keys_valid_until,omitempty"`
	Ed25519KeysValidUntil *time.Time `json:"ed25519_keys_valid_until,omitempty"`
	// KeyVersions lists every key version with private keys on disk, oldest
	// first. Requests can use any of them in X-Key-Version.
	KeyVersions []string `json:"key_versions"`
}

// ReadSetup reads the setup from the data folder on disk, so it reflects
// changes made by the CLI while the server is running.
func ReadSetup(dataDir string) (*SetupReport, error) {
	var core struct {
		RegisteredApplications []string `json:"registered_applications"`
		RegisteredBanks        []string `json:"registered_banks"`
	}
	if err := readJSON(filepath.Join(dataDir, "core.json"), &core); err != nil {
		return nil, err
	}

	report := &SetupReport{Banks: []SetupBank{}, Applications: []SetupApplication{}}

	for _, slug := range unique(core.RegisteredBanks) {
		if !util.ValidSlug(slug) {
			continue
		}
		dir := filepath.Join(dataDir, constants.Bank, slug)
		var b struct {
			RapidURL    string `json:"bank_rapid_url"`
			RapidAPIURL string `json:"bank_rapid_api_url"`
		}
		if err := readJSON(filepath.Join(dir, slug+".json"), &b); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		bank := SetupBank{
			Slug:        slug,
			RapidURL:    b.RapidURL,
			RapidAPIURL: b.RapidAPIURL,
			HasKeys:     fileExists(filepath.Join(dir, constants.RSAPublicKeyFile)) && fileExists(filepath.Join(dir, constants.Ed25519PublicKeyFile)),
		}
		if b.RapidURL != "" {
			bank.TokenURL = strings.TrimRight(b.RapidURL, "/") + "/oauth/token"
		}
		report.Banks = append(report.Banks, bank)
	}

	for _, slug := range unique(core.RegisteredApplications) {
		if !util.ValidSlug(slug) {
			continue
		}
		dir := filepath.Join(dataDir, constants.Application, slug)
		var a struct {
			KeyVersion            string    `json:"key_version"`
			RSAKeysValidUntil     time.Time `json:"rsa_keys_valid_until"`
			Ed25519KeysValidUntil time.Time `json:"ed25519_keys_valid_until"`
		}
		if err := readJSON(filepath.Join(dir, slug+".json"), &a); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		app := SetupApplication{Slug: slug, KeyVersion: a.KeyVersion, KeyVersions: []string{}}
		if !a.RSAKeysValidUntil.IsZero() {
			app.RSAKeysValidUntil = &a.RSAKeysValidUntil
		}
		if !a.Ed25519KeysValidUntil.IsZero() {
			app.Ed25519KeysValidUntil = &a.Ed25519KeysValidUntil
		}
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() &&
				fileExists(filepath.Join(dir, e.Name(), constants.RSAPrivateKeyFile)) &&
				fileExists(filepath.Join(dir, e.Name(), constants.Ed25519PrivateKeyFile)) {
				app.KeyVersions = append(app.KeyVersions, e.Name())
			}
		}
		sort.Strings(app.KeyVersions) // ULIDs sort by creation time
		report.Applications = append(report.Applications, app)
	}
	return report, nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func unique(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
