package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"rapid-bridge/constants"
	"rapid-bridge/pkg/keyupload"
	"rapid-bridge/pkg/util"
	"strings"
	"time"
)

// SetupReport describes what has been set up in this bridge: the banks it
// can reach and the applications it holds keys for. It contains no secrets
// and no private keys.
type SetupReport struct {
	// Features names the endpoints this bridge has that older ones don't,
	// so a program can say "update Rapid Bridge" instead of failing.
	// "accounts": POST /api/v1/accounts.
	Features     []string           `json:"features"`
	Banks        []SetupBank        `json:"banks"`
	Applications []SetupApplication `json:"applications"`
}

// SetupFeatures is SetupReport.Features for this bridge.
var SetupFeatures = []string{"accounts"}

type SetupBank struct {
	Slug string `json:"slug"`
	// RapidURL is the bank's Rapid URL ending in /api/v1, as given to
	// "init bank --rapidUrl". TokenURL is the OAuth token endpoint under it.
	RapidURL    string `json:"rapid_url"`
	RapidAPIURL string `json:"rapid_api_url"`
	TokenURL    string `json:"token_url"`
	// HasKeys is false until the bank's public keys have been fetched.
	HasKeys bool `json:"has_keys"`
	// PublicKeys are the bank's public keys on this PC; nil without them.
	PublicKeys *SetupBankKeys `json:"public_keys,omitempty"`
}

// SetupBankKeys are a bank's public keys, as PEM. They are public: anyone
// can get them from the bank's portal.
type SetupBankKeys struct {
	RSA     string `json:"rsa_public_key"`
	Ed25519 string `json:"ed25519_public_key"`
	// Received is when they were saved here.
	Received time.Time `json:"received"`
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
	// UploadLinks maps each bank's slug to the portal link that uploads
	// the newest keys there. A bank whose portal address isn't known, or
	// keys that can't be read, get no link.
	UploadLinks map[string]string `json:"upload_links"`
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

	report := &SetupReport{Features: SetupFeatures, Banks: []SetupBank{}, Applications: []SetupApplication{}}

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
			PublicKeys:  bankKeys(dir),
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
		app := SetupApplication{Slug: slug, KeyVersion: a.KeyVersion, KeyVersions: []string{}, UploadLinks: map[string]string{}}
		if !a.RSAKeysValidUntil.IsZero() {
			app.RSAKeysValidUntil = &a.RSAKeysValidUntil
		}
		if !a.Ed25519KeysValidUntil.IsZero() {
			app.Ed25519KeysValidUntil = &a.Ed25519KeysValidUntil
		}
		if _, err := os.Stat(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		app.KeyVersions = append(app.KeyVersions, KeyVersions(dataDir, slug)...)
		addUploadLinks(&app, dir, report.Banks)
		report.Applications = append(report.Applications, app)
	}
	return report, nil
}

// bankKeys reads a bank's public keys. A key that is missing or can't be
// read gives nil, not an error: the rest of the report still helps.
func bankKeys(dir string) *SetupBankKeys {
	rsaFile := filepath.Join(dir, constants.RSAPublicKeyFile)
	rsaPEM, err := os.ReadFile(rsaFile)
	if err != nil {
		return nil
	}
	edPEM, err := os.ReadFile(filepath.Join(dir, constants.Ed25519PublicKeyFile))
	if err != nil {
		return nil
	}
	info, err := os.Stat(rsaFile)
	if err != nil {
		return nil
	}
	return &SetupBankKeys{RSA: string(rsaPEM), Ed25519: string(edPEM), Received: info.ModTime().UTC()}
}

// addUploadLinks adds the upload link of app's newest keys for each bank.
// The bank gets one date for both keys: the earlier one, as in
// "rapid-bridge keys show".
func addUploadLinks(app *SetupApplication, dir string, banks []SetupBank) {
	if !util.ValidSlug(app.KeyVersion) || app.RSAKeysValidUntil == nil || app.Ed25519KeysValidUntil == nil {
		return
	}
	rsaPEM, err := os.ReadFile(filepath.Join(dir, app.KeyVersion, constants.RSAPublicKeyFile))
	if err != nil {
		return
	}
	edPEM, err := os.ReadFile(filepath.Join(dir, app.KeyVersion, constants.Ed25519PublicKeyFile))
	if err != nil {
		return
	}
	until := *app.RSAKeysValidUntil
	if app.Ed25519KeysValidUntil.Before(until) {
		until = *app.Ed25519KeysValidUntil
	}
	k := keyupload.Keys{Slug: app.Slug, KeyVersion: app.KeyVersion, Ed25519PEM: string(edPEM), RSAPEM: string(rsaPEM), Until: until}
	for _, b := range banks {
		k.PortalBase = keyupload.PortalBase(b.RapidURL)
		if link, err := keyupload.Link(k); err == nil {
			app.UploadLinks[b.Slug] = link
		}
	}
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
