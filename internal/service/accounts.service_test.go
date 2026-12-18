package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rapid-bridge/constants"
	"rapid-bridge/domain/security"
	"rapid-bridge/internal/adapter/cache"
	keymanagementfs "rapid-bridge/internal/adapter/keymanagement_fs"
	securityadapter "rapid-bridge/internal/adapter/security"
)

const accountsPAN = "123456789"

const accountsPayload = `{"error":false,"data":{"client_id":"rara-rapid-excel-treasury","business_pan":"123456789","business_name":"BBSM Pvt Ltd","accounts":[{"account_no":"0012345678","account_name":"Current","currency":"NPR","status":"APPROVED","key_valid_until":"2027-06-01T00:00:00Z"}]}}`

// accountsBank is a bank's linked-accounts endpoint. It checks the signed
// request as rapid-be does and answers in the clear or encrypted.
type accountsBank struct {
	t       *testing.T
	url     string
	pub     ed25519.PublicKey // the app key the business uploaded
	appRSA  *rsa.PublicKey    // to encrypt replies to
	bankKey ed25519.PrivateKey
	encrypt bool
	status  int    // reply status when not 0
	raw     string // reply body when set
	calls   int
}

func (b *accountsBank) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.calls++
	w.Header().Set("Content-Type", "application/json")
	refuse := func(status int, why string) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]any{"error": true, "error_code": "invalid_request", "message": why})
	}
	if r.URL.Path != "/api/v1"+AccountsPath || r.Method != http.MethodPost {
		refuse(404, r.URL.Path)
		return
	}
	if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
		refuse(400, "form")
		return
	}
	body := struct{ ClientID, KeyVersion, PAN, AssertionType, Assertion string }{
		r.PostForm.Get("client_id"), r.PostForm.Get("key_version"), r.PostForm.Get("business_pan"),
		r.PostForm.Get("client_assertion_type"), r.PostForm.Get("client_assertion"),
	}
	parts := strings.Split(body.Assertion, ".")
	if body.AssertionType != assertionType || len(parts) != 3 {
		refuse(400, "assertion")
		return
	}
	var header struct{ Alg, Kid string }
	var claims struct {
		Iss, Sub, Aud, Jti string
		Iat, Exp           int64
	}
	for i, v := range []any{&header, &claims} {
		raw, _ := base64.RawURLEncoding.DecodeString(parts[i])
		json.Unmarshal(raw, v)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if header.Alg != "EdDSA" || header.Kid != "application/rara-rapid-excel-treasury/business/"+body.PAN+"/sig/"+body.KeyVersion ||
		claims.Iss != body.ClientID || claims.Sub != body.ClientID || claims.Aud != b.url+"/api/v1"+AccountsPath ||
		len(claims.Jti) < 16 || claims.Exp-claims.Iat != 60 {
		refuse(400, "claims")
		return
	}
	if !ed25519.Verify(b.pub, []byte(parts[0]+"."+parts[1]), sig) || body.KeyVersion != newVersion {
		w.WriteHeader(401)
		w.Write([]byte(`{"error":true,"error_code":"unknown_key","message":"no live key of this version"}`))
		return
	}
	if b.status != 0 {
		w.WriteHeader(b.status)
	}
	if b.raw != "" {
		w.Write([]byte(b.raw))
		return
	}
	if !b.encrypt {
		w.Write([]byte(accountsPayload))
		return
	}
	cipher := securityadapter.NewHybridCryptography()
	ct, key, nonce, err := cipher.Encrypt([]byte(accountsPayload), b.appRSA)
	if err != nil {
		b.t.Fatal(err)
	}
	signature, _ := cipher.CreateDigitalSignature(b.bankKey, ct, key, nonce)
	message, _ := cipher.CreateBase64Encrypted(ct, key, nonce)
	json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"from": "abcbank", "to": "rara-rapid-excel-treasury", "message": message, "signature": signature}})
}

// accountsSetup makes a data folder with bank abcbank (its keys fetched)
// pointing at a fake bank, and key version newVersion of the app.
func accountsSetup(t *testing.T) (*AccountsService, *accountsBank) {
	t.Chdir(t.TempDir())
	saver := keymanagementfs.NewFSKeySaver()
	dir := filepath.Join(constants.RapidBridgeData, constants.Application, "rara-rapid-excel-treasury", newVersion)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(saver.SaveEd25519PrivateKeyToPEM(priv, filepath.Join(dir, constants.Ed25519PrivateKeyFile)))
	must(saver.SaveRSAPrivateKeyToPEM(rsaKey, filepath.Join(dir, constants.RSAPrivateKeyFile)))

	bankPub, bankPriv, _ := ed25519.GenerateKey(rand.Reader)
	bankRSA, err := rsa.GenerateKey(rand.Reader, 2048)
	must(err)
	bank := &accountsBank{t: t, pub: pub, appRSA: &rsaKey.PublicKey, bankKey: bankPriv}
	srv := httptest.NewTLSServer(bank)
	t.Cleanup(srv.Close)
	bank.url = srv.URL

	bankDir := filepath.Join(constants.RapidBridgeData, constants.Bank, "abcbank")
	must(os.MkdirAll(bankDir, 0o700))
	cfg, _ := json.Marshal(map[string]string{"bank_rapid_url": srv.URL + "/api/v1", "bank_rapid_api_url": srv.URL + "/connect"})
	must(os.WriteFile(filepath.Join(bankDir, "abcbank.json"), cfg, 0o600))
	must(saver.SaveEd25519PublicKeyToPEM(bankPub, filepath.Join(bankDir, constants.Ed25519PublicKeyFile)))
	must(saver.SaveRSAPublicKeyToPEM(&bankRSA.PublicKey, filepath.Join(bankDir, constants.RSAPublicKeyFile)))

	keys := cache.NewKeyCacheAdapter(keymanagementfs.NewFSKeyLoader(), quietLogger{})
	sec := security.NewSecurity(securityadapter.NewHybridCryptography())
	return NewAccountsService(srv.Client(), keys, *sec, quietLogger{}), bank
}

var accountsReq = AccountsRequest{Bank: "abcbank", ClientID: "rara-rapid-excel-treasury", PAN: accountsPAN, KeyVersion: newVersion}

func TestAccountsPlainReply(t *testing.T) {
	s, _ := accountsSetup(t)
	reply, aerr := s.Accounts(context.Background(), accountsReq)
	if aerr != nil {
		t.Fatalf("Accounts: %v", aerr)
	}
	if reply.Status != 200 || reply.Encrypted || string(reply.Body) != accountsPayload {
		t.Fatalf("got %d encrypted=%v: %s", reply.Status, reply.Encrypted, reply.Body)
	}
}

func TestAccountsEncryptedReply(t *testing.T) {
	s, bank := accountsSetup(t)
	bank.encrypt = true
	reply, aerr := s.Accounts(context.Background(), accountsReq)
	if aerr != nil {
		t.Fatalf("Accounts: %v", aerr)
	}
	if reply.Status != 200 || !reply.Encrypted || string(reply.Body) != accountsPayload {
		t.Fatalf("got %d encrypted=%v: %s", reply.Status, reply.Encrypted, reply.Body)
	}
}

func TestAccountsBadBankSignature(t *testing.T) {
	s, bank := accountsSetup(t)
	bank.encrypt = true
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	bank.bankKey = other // not the key the bridge fetched
	_, aerr := s.Accounts(context.Background(), accountsReq)
	if aerr == nil || aerr.Code != "bank_error" || !strings.Contains(aerr.Message, "signature") {
		t.Fatalf("got %v", aerr)
	}
}

func TestAccountsBankRefusal(t *testing.T) {
	// The bank's own error passes through unchanged.
	s, bank := accountsSetup(t)
	bank.status, bank.raw = 403, `{"error":true,"error_code":"key_business_mismatch","message":"Check the PAN and the key."}`
	reply, aerr := s.Accounts(context.Background(), accountsReq)
	if aerr != nil {
		t.Fatalf("Accounts: %v", aerr)
	}
	if reply.Status != 403 || string(reply.Body) != bank.raw {
		t.Fatalf("got %d: %s", reply.Status, reply.Body)
	}
}

func TestAccountsBankUnreachable(t *testing.T) {
	s, bank := accountsSetup(t)
	cfg, _ := json.Marshal(map[string]string{"bank_rapid_url": "https://127.0.0.1:1/api/v1"})
	os.WriteFile(filepath.Join(constants.RapidBridgeData, constants.Bank, "abcbank", "abcbank.json"), cfg, 0o600)
	s.http = &http.Client{Timeout: 2 * time.Second}
	_, aerr := s.Accounts(context.Background(), accountsReq)
	if aerr == nil || aerr.Code != "bank_unreachable" || aerr.Status != 502 {
		t.Fatalf("got %v", aerr)
	}
	if bank.calls != 0 {
		t.Fatalf("bank called %d times", bank.calls)
	}
}

func TestAccountsRefusedBeforeTheBank(t *testing.T) {
	s, bank := accountsSetup(t)
	ok := accountsReq
	with := func(f func(*AccountsRequest)) AccountsRequest { r := ok; f(&r); return r }
	cases := map[string]struct {
		req    AccountsRequest
		status int
		code   string
	}{
		"no bank":         {with(func(r *AccountsRequest) { r.Bank = "" }), 400, "invalid_request"},
		"path in bank":    {with(func(r *AccountsRequest) { r.Bank = "../x" }), 400, "invalid_request"},
		"no pan":          {with(func(r *AccountsRequest) { r.PAN = "" }), 400, "invalid_request"},
		"pan with dot":    {with(func(r *AccountsRequest) { r.PAN = "1234.6789" }), 400, "invalid_request"},
		"pan of 8 digits": {with(func(r *AccountsRequest) { r.PAN = "12345678" }), 400, "invalid_request"},
		"pan with letter": {with(func(r *AccountsRequest) { r.PAN = "12345678A" }), 400, "invalid_request"},
		"no version":      {with(func(r *AccountsRequest) { r.KeyVersion = "" }), 400, "invalid_request"},
		"unknown bank":    {with(func(r *AccountsRequest) { r.Bank = "xyzbank" }), 404, "unknown_bank"},
		"unknown client":  {with(func(r *AccountsRequest) { r.ClientID = "other-client" }), 404, "unknown_client"},
		"unknown version": {with(func(r *AccountsRequest) { r.KeyVersion = oldVersion }), 404, "unknown_client"},
	}
	for name, c := range cases {
		_, aerr := s.Accounts(context.Background(), c.req)
		if aerr == nil || aerr.Status != c.status || aerr.Code != c.code {
			t.Errorf("%s: got %v, want %d %s", name, aerr, c.status, c.code)
		}
	}
	if bank.calls != 0 {
		t.Fatalf("bank called %d times", bank.calls)
	}
}
