// Package keyupload builds what a user needs to upload an application's
// public keys in the bank's portal: the upload link and the fingerprint.
// The CLI and Rapid Bridge Setup both use it, so they always agree with
// each other and with the portal's upload page.
package keyupload

import (
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Path is the portal page that opens Upload Keys filled in. Installed copies
// of Setup and the CLI keep using it, so the portal must keep serving it.
const Path = "/dashboard/upload-keys"

// Keys are an application's public keys as the bank gets them.
type Keys struct {
	// PortalBase is scheme://host of the bank's portal; empty if the bank
	// is not known.
	PortalBase string
	Slug       string
	KeyVersion string
	Ed25519PEM string
	RSAPEM     string
	// Until is when the keys expire; zero if not known.
	Until time.Time
}

// PortalBase is scheme://host of the bank's portal, taken from the bank's
// Rapid URL (the --rapidUrl of "init bank"). Empty if it isn't a web address.
func PortalBase(rapidURL string) string {
	u, err := url.Parse(strings.TrimSpace(rapidURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// PublicKeyDER returns the key bytes inside a PEM public key.
func PublicKeyDER(pemText string) ([]byte, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemText)))
	if block == nil || len(block.Bytes) == 0 {
		return nil, errors.New("not a PEM public key")
	}
	return block.Bytes, nil
}

// Day is the expiry date the bank gets, YYYY-MM-DD: the UTC date of Until,
// so the bank never holds the keys as valid past their real expiry. Empty
// when Until is not known. The link, the fingerprint and keys copied by
// hand all use it.
func Day(k Keys) string {
	if k.Until.IsZero() {
		return ""
	}
	return k.Until.UTC().Format(time.DateOnly)
}

// crockford is Crockford's base32 alphabet, no padding.
var crockford = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

// Fingerprint is the key bundle's fingerprint, e.g. "GWCA-PAB1-HDRV-GQKF":
// SHA-256 of five lines, each ending in "\n", then the first 80 bits in
// Crockford base32, in groups of four. The lines name the fields as the
// portal's upload API does. Keys are standard base64 of their DER; both
// dates are Day at midnight UTC, which is what the portal sends for a date.
// The portal computes the same value, so the format must not change.
func Fingerprint(k Keys) (string, error) {
	ed, rsa, day, err := parts(k)
	if err != nil {
		return "", err
	}
	until := day + "T00:00:00Z"
	preimage := "key_version=" + k.KeyVersion + "\n" +
		"ed25519_public_key=" + base64.StdEncoding.EncodeToString(ed) + "\n" +
		"ed25519_key_valid_until=" + until + "\n" +
		"rsa_public_key=" + base64.StdEncoding.EncodeToString(rsa) + "\n" +
		"rsa_key_valid_until=" + until + "\n"
	return short(preimage), nil
}

// BankFingerprint is the fingerprint of a bank's two public keys, for the
// customer to compare with the one the bank gives them: as Fingerprint, of
// two lines. The banks compute the same value, so the format must not
// change.
func BankFingerprint(ed25519PEM, rsaPEM string) (string, error) {
	ed, err := PublicKeyDER(ed25519PEM)
	if err != nil {
		return "", fmt.Errorf("ED25519 key: %w", err)
	}
	rsa, err := PublicKeyDER(rsaPEM)
	if err != nil {
		return "", fmt.Errorf("RSA key: %w", err)
	}
	return short("ed25519_public_key=" + base64.StdEncoding.EncodeToString(ed) + "\n" +
		"rsa_public_key=" + base64.StdEncoding.EncodeToString(rsa) + "\n"), nil
}

// short is the first 80 bits of preimage's SHA-256, in groups of four.
func short(preimage string) string {
	sum := sha256.Sum256([]byte(preimage))
	s := crockford.EncodeToString(sum[:10])
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
}

// Link is the portal address that opens Upload Keys with these keys. The
// keys go as base64url of their bytes (the PEM body without line breaks or
// padding), so nothing needs escaping.
func Link(k Keys) (string, error) {
	if k.PortalBase == "" {
		return "", errors.New("the bank's portal address is not known")
	}
	ed, rsa, day, err := parts(k)
	if err != nil {
		return "", err
	}
	q := "app=" + url.QueryEscape(k.Slug) +
		"&v=" + url.QueryEscape(k.KeyVersion) +
		"&until=" + day +
		"&ed=" + base64.RawURLEncoding.EncodeToString(ed) +
		"&rsa=" + base64.RawURLEncoding.EncodeToString(rsa)
	return strings.TrimRight(k.PortalBase, "/") + Path + "?" + q, nil
}

func parts(k Keys) (ed, rsa []byte, day string, err error) {
	if ed, err = PublicKeyDER(k.Ed25519PEM); err != nil {
		return nil, nil, "", fmt.Errorf("ED25519 key: %w", err)
	}
	if rsa, err = PublicKeyDER(k.RSAPEM); err != nil {
		return nil, nil, "", fmt.Errorf("RSA key: %w", err)
	}
	if day = Day(k); day == "" {
		return nil, nil, "", errors.New("the keys' expiry date is not known")
	}
	return ed, rsa, day, nil
}
