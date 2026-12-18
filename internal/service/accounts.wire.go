package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The bank's linked-accounts endpoint, as rapid-be serves it:
//
//	POST <rapid_url>/linked-accounts
//	Content-Type: application/x-www-form-urlencoded
//	client_id, business_pan, key_version, client_assertion_type (jwt-bearer), client_assertion
//
//	JWT header  {"alg": "EdDSA", "kid": "application/<client_id>/business/<business_pan>/sig/<key_version>"}
//	JWT claims  {"iss": client_id, "sub": client_id, "aud": <the URL above>,
//	             "jti": random, "iat": now, "exp": now + 60s}
//
// The PAN is in the signed header, so the signature covers it. It must be
// exactly 9 digits.
//
// rapid_url ends in /api/v1, so the audience is <issuer>/api/v1/linked-accounts.
// The kid differs from the token endpoint's, so an assertion made for one
// is refused by the other.
//
// 200 {"error": false, "data": {"client_id", "business_pan", "business_name",
// "key_version", "accounts": [{"account_no", "account_name", "bank_code",
// "branch_code", "branch_name", "currency", "status", "key_valid_until"}]}}.
// Errors are {"error": true, "error_code", "message"} with error_code
// invalid_request (400), unknown_key (401: this key version isn't live for
// the app; try the previous one), invalid_assertion (401) or
// key_business_mismatch (403: wrong PAN, or the key is another business's).
// The bridge passes errors through as they are.

// AccountsPath is the bank's linked-accounts endpoint under its Rapid URL.
const AccountsPath = "/linked-accounts"

type accountsCall struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
}

func buildAccountsCall(rapidURL string, req AccountsRequest, key ed25519.PrivateKey, now time.Time) (*accountsCall, error) {
	endpoint := strings.TrimRight(rapidURL, "/") + AccountsPath
	assertion, err := accountsAssertion(req, endpoint, key, now)
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("client_id", req.ClientID)
	form.Set("business_pan", req.PAN)
	form.Set("key_version", req.KeyVersion)
	form.Set("client_assertion_type", assertionType)
	form.Set("client_assertion", assertion)
	h := http.Header{}
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	h.Set("Accept", "application/json")
	return &accountsCall{Method: http.MethodPost, URL: endpoint, Header: h, Body: []byte(form.Encode())}, nil
}

// accountsAssertion signs a new assertion, with a new jti, for every call:
// the bank accepts each jti once.
func accountsAssertion(req AccountsRequest, audience string, key ed25519.PrivateKey, now time.Time) (string, error) {
	if len(key) != ed25519.PrivateKeySize {
		return "", errors.New("the signing key is not an Ed25519 private key")
	}
	jti := make([]byte, 16)
	if _, err := rand.Read(jti); err != nil {
		return "", err
	}
	header, err := json.Marshal(map[string]string{
		"alg": "EdDSA",
		"kid": "application/" + req.ClientID + "/business/" + req.PAN + "/sig/" + req.KeyVersion,
	})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"iss": req.ClientID,
		"sub": req.ClientID,
		"aud": audience,
		"jti": hex.EncodeToString(jti),
		"iat": now.Unix(),
		"exp": now.Add(assertionLifetime).Unix(),
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	return signing + "." + enc.EncodeToString(ed25519.Sign(key, []byte(signing))), nil
}
