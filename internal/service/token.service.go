package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"rapid-bridge/constants"
	"rapid-bridge/domain/port"
	"rapid-bridge/internal/adapter/config"
	"rapid-bridge/pkg/util"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

// TokenService gets access tokens from a bank for a program on this PC. The
// program names the bank, its client ID and the account; the bridge proves
// who is asking with a client assertion (RFC 7523): a JWT signed with the
// Ed25519 key that was uploaded to the bank for that client. No client or
// account secret is involved.
//
// The bank's token endpoint is POST <rapid_url>/oauth/token, where rapid_url
// is the bank's portal API (".../api/v1") as given to "init bank". The
// assertion's audience is that same address.
type TokenService struct {
	http   *http.Client
	keys   port.KeyCache
	logger port.Logger
	now    func() time.Time

	mu sync.Mutex
	// refused remembers, for a few minutes, a key version the bank refused
	// for bank|client|account, so the next request goes straight to the
	// previous version instead of being refused again first.
	refused map[string]time.Time
}

func NewTokenService(client *http.Client, keys port.KeyCache, logger port.Logger) *TokenService {
	return &TokenService{http: client, keys: keys, logger: logger, now: time.Now, refused: map[string]time.Time{}}
}

// TokenRequest is the body of POST /api/v1/token.
type TokenRequest struct {
	Bank      string `json:"bank"`       // the bank's slug in this bridge
	ClientID  string `json:"client_id"`  // the program's client ID on Rapid, e.g. rara-rapid-excel-treasury
	AccountNo string `json:"account_no"` // the account the token is for
	// KeyVersion picks the key to sign with. Empty: the newest key, and the
	// one before it if the bank doesn't know the newest yet.
	KeyVersion string `json:"key_version,omitempty"`
}

// TokenReply is what the bank answered, and the key version that was used.
type TokenReply struct {
	Status     int
	Body       []byte // the bank's reply, JSON
	KeyVersion string
}

// TokenError is a request the bridge could not send to the bank.
type TokenError struct {
	Status  int
	Code    string // invalid_request, unknown_bank, unknown_client, bank_unreachable, server_error
	Message string
}

func (e *TokenError) Error() string { return e.Code + ": " + e.Message }

const (
	assertionType     = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
	assertionLifetime = 60 * time.Second
	refusedFor        = 10 * time.Minute
	tokenTimeout      = 30 * time.Second
	maxTokenReply     = 64 << 10
)

// An account number goes into the key ID between slashes, so it may not
// hold one.
var accountRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Token gets a token for req.
func (s *TokenService) Token(ctx context.Context, req TokenRequest) (*TokenReply, *TokenError) {
	req.Bank = strings.TrimSpace(req.Bank)
	req.ClientID = strings.TrimSpace(req.ClientID)
	req.AccountNo = strings.TrimSpace(req.AccountNo)
	req.KeyVersion = strings.TrimSpace(req.KeyVersion)
	switch {
	case !util.ValidSlug(req.Bank):
		return nil, badRequest("bank is missing or not valid")
	case !util.ValidSlug(req.ClientID):
		return nil, badRequest("client_id is missing or not valid")
	case !accountRE.MatchString(req.AccountNo):
		return nil, badRequest("account_no is missing or not valid: use letters, digits, '.', '_' and '-'")
	case req.KeyVersion != "" && !util.ValidSlug(req.KeyVersion):
		return nil, badRequest("key_version is not valid")
	}

	bank, err := config.ReadBankSpecificConfig(req.Bank)
	if err != nil || bank.BankRapidUrl == "" {
		return nil, &TokenError{Status: http.StatusNotFound, Code: "unknown_bank",
			Message: fmt.Sprintf("bank %s is not set up in this bridge; add it in Rapid Bridge Setup", req.Bank)}
	}
	tokenURL := strings.TrimRight(bank.BankRapidUrl, "/") + "/oauth/token"

	versions, terr := s.versions(req)
	if terr != nil {
		return nil, terr
	}

	var reply *TokenReply
	for i, v := range versions {
		key, kerr := s.keys.SigningKey(req.ClientID, v)
		if kerr != nil {
			s.logger.Error("Token: signing key not readable", zap.String("client_id", req.ClientID), zap.String("key_version", v), zap.String("error", kerr.Error()))
			return nil, &TokenError{Status: http.StatusInternalServerError, Code: "server_error",
				Message: fmt.Sprintf("the key %s of %s could not be read", v, req.ClientID)}
		}
		reply, err = s.post(ctx, tokenURL, req, v, key)
		if err != nil {
			s.logger.Error("Token: bank unreachable", zap.String("bank", req.Bank), zap.String("token_url", tokenURL), zap.String("error", err.Error()))
			return nil, &TokenError{Status: http.StatusBadGateway, Code: "bank_unreachable",
				Message: fmt.Sprintf("the bank's token endpoint %s could not be reached: %v", tokenURL, err)}
		}
		s.logger.Info("Token", zap.String("bank", req.Bank), zap.String("client_id", req.ClientID),
			zap.String("account", maskAccount(req.AccountNo)), zap.String("key_version", v), zap.Int("status", reply.Status))
		if reply.Status == http.StatusOK || !keyRefused(reply) || i == len(versions)-1 {
			break
		}
		s.remember(req, v)
	}
	return reply, nil
}

func badRequest(msg string) *TokenError {
	return &TokenError{Status: http.StatusBadRequest, Code: "invalid_request", Message: msg}
}

// versions are the key versions to try, in order. With key_version given,
// only that one. Otherwise the newest, then the one before it, unless the
// bank refused the newest a moment ago.
func (s *TokenService) versions(req TokenRequest) ([]string, *TokenError) {
	all := KeyVersions(constants.RapidBridgeData, req.ClientID)
	if len(all) == 0 {
		return nil, &TokenError{Status: http.StatusNotFound, Code: "unknown_client",
			Message: fmt.Sprintf("there are no keys for %s on this PC; add it in Rapid Bridge Setup", req.ClientID)}
	}
	if req.KeyVersion != "" {
		for _, v := range all {
			if v == req.KeyVersion {
				return []string{v}, nil
			}
		}
		return nil, &TokenError{Status: http.StatusNotFound, Code: "unknown_client",
			Message: fmt.Sprintf("%s has no key version %s on this PC", req.ClientID, req.KeyVersion)}
	}
	newest := []string{all[len(all)-1]}
	if len(all) > 1 {
		newest = append(newest, all[len(all)-2])
	}
	if len(newest) == 2 && s.wasRefused(req, newest[0]) {
		return newest[1:], nil
	}
	return newest, nil
}

func refusedKey(req TokenRequest, version string) string {
	return req.Bank + "|" + req.ClientID + "|" + req.AccountNo + "|" + version
}

func (s *TokenService) remember(req TokenRequest, version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, until := range s.refused {
		if now.After(until) {
			delete(s.refused, k)
		}
	}
	s.refused[refusedKey(req, version)] = now.Add(refusedFor)
}

func (s *TokenService) wasRefused(req TokenRequest, version string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	until, ok := s.refused[refusedKey(req, version)]
	return ok && s.now().Before(until)
}

// keyRefused: the bank did not accept the client assertion, which is what it
// answers for a key it doesn't know yet (RFC 6749 5.2: invalid_client).
func keyRefused(r *TokenReply) bool {
	if r.Status != http.StatusBadRequest && r.Status != http.StatusUnauthorized {
		return false
	}
	var e struct {
		Error string `json:"error"`
	}
	return json.Unmarshal(r.Body, &e) == nil && e.Error == "invalid_client"
}

func (s *TokenService) post(ctx context.Context, tokenURL string, req TokenRequest, version string, key ed25519.PrivateKey) (*TokenReply, error) {
	assertion, err := ClientAssertion(req.ClientID, req.AccountNo, version, tokenURL, key, s.now())
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"grant_type":            {"client_credentials"},
		"client_id":             {req.ClientID},
		"account_no":            {req.AccountNo},
		"client_assertion_type": {assertionType},
		"client_assertion":      {assertion},
	}
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	hreq.Header.Set("Accept", "application/json")
	resp, err := s.http.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenReply))
	if err != nil {
		return nil, err
	}
	return &TokenReply{Status: resp.StatusCode, Body: bytes.TrimSpace(body), KeyVersion: version}, nil
}

// ClientAssertion is the signed JWT that proves the request comes from the
// holder of clientID's key keyVersion, for one account:
//
//	header  {"alg": "EdDSA", "typ": "JWT", "kid": "application/<client_id>/account/<account_no>/sig/<key_version>"}
//	claims  {"iss": client_id, "sub": client_id, "aud": <token endpoint>, "jti": random, "iat": now, "exp": now + 60s}
func ClientAssertion(clientID, accountNo, keyVersion, audience string, key ed25519.PrivateKey, now time.Time) (string, error) {
	if len(key) != ed25519.PrivateKeySize {
		return "", errors.New("the signing key is not an Ed25519 private key")
	}
	jti := make([]byte, 16)
	if _, err := rand.Read(jti); err != nil {
		return "", err
	}
	header, err := json.Marshal(map[string]string{
		"alg": "EdDSA",
		"typ": "JWT",
		"kid": "application/" + clientID + "/account/" + accountNo + "/sig/" + keyVersion,
	})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"iss": clientID,
		"sub": clientID,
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

// KeyVersions lists the key versions of an application with private keys on
// disk, oldest first (ULIDs sort by creation time).
func KeyVersions(dataDir, slug string) []string {
	dir := filepath.Join(dataDir, constants.Application, slug)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && util.ValidSlug(e.Name()) &&
			fileExists(filepath.Join(dir, e.Name(), constants.RSAPrivateKeyFile)) &&
			fileExists(filepath.Join(dir, e.Name(), constants.Ed25519PrivateKeyFile)) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// maskAccount keeps the last four characters of an account number for logs.
func maskAccount(a string) string {
	if len(a) <= 4 {
		return a
	}
	return strings.Repeat("*", len(a)-4) + a[len(a)-4:]
}
