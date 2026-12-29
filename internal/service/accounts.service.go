package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"rapid-bridge/constants"
	"rapid-bridge/domain/port"
	"rapid-bridge/domain/security"
	"rapid-bridge/internal/adapter/config"
	"rapid-bridge/internal/dto/rapid"
	"rapid-bridge/pkg/util"
	"regexp"
	"strings"
	"time"

	"go.uber.org/zap"
)

// AccountsService gets the accounts a business has linked to an application
// at one bank. The program names the bank, its client ID, the key version
// and the business's PAN. The bridge signs the request with that key
// version's Ed25519 key, so the bank knows the business uploaded the key,
// and, when the bank encrypts its reply, decrypts it with the key version's
// RSA key and checks the bank's signature.
//
// One bank per call: a bank that fails doesn't hold up the others, and the
// program can ask one bank again on its own.
type AccountsService struct {
	http     *http.Client
	keys     port.KeyCache
	security security.Security
	logger   port.Logger
	now      func() time.Time
}

func NewAccountsService(client *http.Client, keys port.KeyCache, sec security.Security, logger port.Logger) *AccountsService {
	return &AccountsService{http: client, keys: keys, security: sec, logger: logger, now: time.Now}
}

// AccountsRequest is the body of POST /api/v1/accounts.
type AccountsRequest struct {
	Bank       string `json:"bank"`        // the bank's slug in this bridge
	ClientID   string `json:"client_id"`   // the program's client ID on Rapid, e.g. rara-rapid-excel-treasury
	Slug       string `json:"slug"`        // the application's slug in this bridge, whose keys are used; empty: the client ID
	PAN        string `json:"pan"`         // the business's PAN
	KeyVersion string `json:"key_version"` // the key to sign with; no fallback to another version
}

// AccountsReply is the bank's reply: decrypted and checked when the bank
// encrypted it, as it came otherwise.
type AccountsReply struct {
	Status    int
	Body      []byte
	Encrypted bool
}

const (
	accountsTimeout  = 60 * time.Second
	maxAccountsReply = 1 << 20
)

// A PAN is exactly 9 digits. It goes into the signed kid and a log line.
var panRE = regexp.MustCompile(`^[0-9]{9}$`)

// Accounts asks req.Bank for the business's accounts. A *TokenError is a
// request the bridge could not send, or a reply it could not read; the
// codes are those of POST /api/v1/token, plus bank_error.
func (s *AccountsService) Accounts(ctx context.Context, req AccountsRequest) (*AccountsReply, *TokenError) {
	req.Bank = strings.TrimSpace(req.Bank)
	req.ClientID = strings.TrimSpace(req.ClientID)
	req.Slug = strings.TrimSpace(req.Slug)
	req.PAN = strings.TrimSpace(req.PAN)
	req.KeyVersion = strings.TrimSpace(req.KeyVersion)
	if req.Slug == "" {
		req.Slug = req.ClientID
	}
	switch {
	case !util.ValidSlug(req.Bank):
		return nil, badRequest("bank is missing or not valid")
	case !util.ValidSlug(req.ClientID):
		return nil, badRequest("client_id is missing or not valid")
	case !util.ValidSlug(req.Slug):
		return nil, badRequest("slug is not valid")
	case !panRE.MatchString(req.PAN):
		return nil, badRequest("pan is missing or not valid: a PAN is 9 digits")
	case !util.ValidSlug(req.KeyVersion):
		return nil, badRequest("key_version is missing or not valid")
	}

	bank, err := config.ReadBankSpecificConfig(req.Bank)
	if err != nil || bank.BankRapidUrl == "" {
		return nil, &TokenError{Status: http.StatusNotFound, Code: "unknown_bank",
			Message: fmt.Sprintf("bank %s is not set up in this bridge; add it in Rapid Bridge Setup", req.Bank)}
	}
	if !hasVersion(KeyVersions(constants.RapidBridgeData, req.Slug), req.KeyVersion) {
		return nil, &TokenError{Status: http.StatusNotFound, Code: "unknown_client",
			Message: fmt.Sprintf("%s has no key version %s on this PC", req.Slug, req.KeyVersion)}
	}
	key, kerr := s.keys.SigningKey(req.Slug, req.KeyVersion)
	if kerr != nil {
		s.logger.Error("Accounts: signing key not readable", zap.String("client_id", req.ClientID), zap.String("slug", req.Slug), zap.String("key_version", req.KeyVersion), zap.String("error", kerr.Error()))
		return nil, &TokenError{Status: http.StatusInternalServerError, Code: "server_error",
			Message: fmt.Sprintf("the key %s of %s could not be read", req.KeyVersion, req.Slug)}
	}

	call, err := buildAccountsCall(bank.BankRapidUrl, req, key, s.now())
	if err != nil {
		s.logger.Error("Accounts: request not built", zap.String("error", err.Error()))
		return nil, &TokenError{Status: http.StatusInternalServerError, Code: "server_error", Message: "the request could not be signed: " + err.Error()}
	}

	ctx, cancel := context.WithTimeout(ctx, accountsTimeout)
	defer cancel()
	hreq, err := http.NewRequestWithContext(ctx, call.Method, call.URL, bytes.NewReader(call.Body))
	if err != nil {
		return nil, &TokenError{Status: http.StatusInternalServerError, Code: "server_error", Message: err.Error()}
	}
	for k, v := range call.Header {
		hreq.Header[k] = v
	}
	resp, err := s.http.Do(hreq)
	if err != nil {
		s.logger.Error("Accounts: bank unreachable", zap.String("bank", req.Bank), zap.String("url", call.URL), zap.String("error", err.Error()))
		return nil, &TokenError{Status: http.StatusBadGateway, Code: "bank_unreachable",
			Message: fmt.Sprintf("%s could not be reached: %v", call.URL, err)}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAccountsReply+1))
	if err != nil {
		return nil, &TokenError{Status: http.StatusBadGateway, Code: "bank_unreachable", Message: "the bank's reply was cut off: " + err.Error()}
	}
	if len(body) > maxAccountsReply {
		return nil, &TokenError{Status: http.StatusBadGateway, Code: "bank_error", Message: "the bank's reply is larger than 1 MB"}
	}
	body = bytes.TrimSpace(body)
	s.logger.Info("Accounts", zap.String("bank", req.Bank), zap.String("client_id", req.ClientID),
		zap.String("pan", maskAccount(req.PAN)), zap.String("key_version", req.KeyVersion), zap.Int("status", resp.StatusCode))

	reply := &AccountsReply{Status: resp.StatusCode, Body: body}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return reply, nil
	}
	env, ok := encryptedEnvelope(body)
	if !ok {
		return reply, nil
	}
	plain, terr := s.open(req, env)
	if terr != nil {
		return nil, terr
	}
	reply.Body, reply.Encrypted = plain, true
	return reply, nil
}

// encryptedEnvelope reports whether body is Rapid's encrypted envelope, as
// the API gateway sends it for /resource: {"message", "signature", ...},
// possibly under "data".
func encryptedEnvelope(body []byte) (*rapid.RapidResourceResponse, bool) {
	var env rapid.RapidResourceResponse
	if json.Unmarshal(body, &env) != nil {
		return nil, false
	}
	if env.GetMessage() == "" || env.GetSignature() == "" {
		return nil, false
	}
	return &env, true
}

// open checks the bank's signature on an encrypted reply and decrypts it
// with the key version's RSA key.
func (s *AccountsService) open(req AccountsRequest, env *rapid.RapidResourceResponse) ([]byte, *TokenError) {
	fail := func(what string, err error) *TokenError {
		s.logger.Error("Accounts: "+what, zap.String("bank", req.Bank), zap.String("error", err.Error()))
		return &TokenError{Status: http.StatusBadGateway, Code: "bank_error", Message: what + ": " + err.Error()}
	}
	keys, err := s.keys.GetKeys(req.Slug, req.Bank, req.KeyVersion)
	if err != nil {
		return nil, fail("the keys to read the bank's encrypted reply are missing; fetch the bank's keys in Rapid Bridge Setup", err)
	}
	message := env.GetMessage()
	if err := s.security.VerifyDigitalSignature(message, env.GetSignature(), keys.BankKeys.EDPublicKey); err != nil {
		return nil, fail("the bank's signature on its reply is not valid", err)
	}
	ciphertext, wrappedKey, nonce, err := s.security.DecodeBase64Encrypted(message)
	if err != nil {
		return nil, fail("the bank's encrypted reply could not be decoded", err)
	}
	plain, err := s.security.Decrypt(keys.ApplicationKeys.RSAPrivateKey, ciphertext, wrappedKey, nonce)
	if err != nil {
		return nil, fail("the bank's encrypted reply could not be decrypted", err)
	}
	return bytes.TrimSpace(plain), nil
}

func hasVersion(all []string, v string) bool {
	for _, a := range all {
		if a == v {
			return true
		}
	}
	return false
}
