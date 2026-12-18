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
	"sync"
	"testing"
	"time"

	"rapid-bridge/constants"
	"rapid-bridge/internal/adapter/cache"
	keymanagementfs "rapid-bridge/internal/adapter/keymanagement_fs"
)

type quietLogger struct{}

func (quietLogger) Debug(string, ...interface{}) {}
func (quietLogger) Info(string, ...interface{})  {}
func (quietLogger) Warn(string, ...interface{})  {}
func (quietLogger) Error(string, ...interface{}) {}
func (quietLogger) Panic(string, ...interface{}) {}
func (quietLogger) Fatal(string, ...interface{}) {}
func (quietLogger) Sync() error                  { return nil }

const (
	oldVersion = "01JA00000000000000000000AA"
	newVersion = "01JB00000000000000000000BB"
)

// fakeBank is a token endpoint that knows the public keys of some key
// versions and checks each client assertion as a bank would.
type fakeBank struct {
	t     *testing.T
	url   string
	keys  map[string]ed25519.PublicKey // key version -> public key
	mu    sync.Mutex
	tried []string // key versions, in order
}

func (b *fakeBank) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, code, why string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": why})
	}
	if r.URL.Path != "/api/v1/oauth/token" || r.Method != http.MethodPost {
		refuse(404, "not_found", r.URL.Path)
		return
	}
	if err := r.ParseForm(); err != nil {
		refuse(400, "invalid_request", err.Error())
		return
	}
	f := r.PostForm
	if f.Get("grant_type") != "client_credentials" || f.Get("client_assertion_type") != assertionType ||
		f.Get("client_id") != "rara-rapid-excel-treasury" || f.Get("account_no") != "0012345678" {
		refuse(400, "invalid_request", "form: "+f.Encode())
		return
	}
	for _, secret := range []string{"client_secret", "account_secret"} {
		if f.Has(secret) {
			refuse(400, "invalid_request", secret+" sent")
			return
		}
	}
	parts := strings.Split(f.Get("client_assertion"), ".")
	if len(parts) != 3 {
		refuse(400, "invalid_request", "assertion is not a JWT")
		return
	}
	var header struct{ Alg, Typ, Kid string }
	var claims struct {
		Iss, Sub, Aud, Jti string
		Iat, Exp           int64
	}
	decode := func(s string, v any) {
		raw, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			b.t.Errorf("base64: %v", err)
		}
		if err := json.Unmarshal(raw, v); err != nil {
			b.t.Errorf("json: %v", err)
		}
	}
	decode(parts[0], &header)
	decode(parts[1], &claims)
	prefix := "application/rara-rapid-excel-treasury/account/0012345678/sig/"
	if header.Alg != "EdDSA" || header.Typ != "JWT" || !strings.HasPrefix(header.Kid, prefix) {
		refuse(400, "invalid_request", "header")
		return
	}
	version := strings.TrimPrefix(header.Kid, prefix)
	b.mu.Lock()
	b.tried = append(b.tried, version)
	b.mu.Unlock()
	if claims.Iss != "rara-rapid-excel-treasury" || claims.Sub != "rara-rapid-excel-treasury" || claims.Aud != b.url+"/api/v1/oauth/token" ||
		len(claims.Jti) < 16 || claims.Exp-claims.Iat != 60 || time.Since(time.Unix(claims.Iat, 0)) > time.Minute {
		refuse(400, "invalid_request", "claims")
		return
	}
	pub, ok := b.keys[version]
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if !ok || !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		refuse(401, "invalid_client", "Public keys not found")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-" + version, "token_type": "Bearer", "expires_in": 60})
}

func (b *fakeBank) calls() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.tried
	b.tried = nil
	return out
}

// tokenSetup makes a data folder with bank abcbank pointing at a fake bank
// and two key versions of rara-rapid-excel-treasury; the bank knows those in known.
func tokenSetup(t *testing.T, known ...string) (*TokenService, *fakeBank) {
	t.Chdir(t.TempDir())
	saver := keymanagementfs.NewFSKeySaver()
	bank := &fakeBank{t: t, keys: map[string]ed25519.PublicKey{}}
	for _, v := range []string{oldVersion, newVersion} {
		dir := filepath.Join(constants.RapidBridgeData, constants.Application, "rara-rapid-excel-treasury", v)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		rsaKey, err := rsa.GenerateKey(rand.Reader, 1024)
		if err != nil {
			t.Fatal(err)
		}
		if err := saver.SaveEd25519PrivateKeyToPEM(priv, filepath.Join(dir, constants.Ed25519PrivateKeyFile)); err != nil {
			t.Fatal(err)
		}
		if err := saver.SaveRSAPrivateKeyToPEM(rsaKey, filepath.Join(dir, constants.RSAPrivateKeyFile)); err != nil {
			t.Fatal(err)
		}
		for _, k := range known {
			if k == v {
				bank.keys[v] = pub
			}
		}
	}
	srv := httptest.NewTLSServer(bank)
	t.Cleanup(srv.Close)
	bank.url = srv.URL

	bankDir := filepath.Join(constants.RapidBridgeData, constants.Bank, "abcbank")
	if err := os.MkdirAll(bankDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]string{"bank_rapid_url": srv.URL + "/api/v1", "bank_rapid_api_url": srv.URL + "/connect"})
	if err := os.WriteFile(filepath.Join(bankDir, "abcbank.json"), cfg, 0o600); err != nil {
		t.Fatal(err)
	}

	keys := cache.NewKeyCacheAdapter(keymanagementfs.NewFSKeyLoader(), quietLogger{})
	return NewTokenService(srv.Client(), keys, quietLogger{}), bank
}

var tokenReq = TokenRequest{Bank: "abcbank", ClientID: "rara-rapid-excel-treasury", AccountNo: "0012345678"}

func token(t *testing.T, s *TokenService, req TokenRequest) (string, *TokenReply) {
	t.Helper()
	reply, terr := s.Token(context.Background(), req)
	if terr != nil {
		t.Fatalf("Token: %v", terr)
	}
	var body struct {
		AccessToken string `json:"access_token"`
	}
	json.Unmarshal(reply.Body, &body)
	return body.AccessToken, reply
}

func TestTokenNewestKey(t *testing.T) {
	s, bank := tokenSetup(t, oldVersion, newVersion)
	tok, reply := token(t, s, tokenReq)
	if reply.Status != 200 || tok != "tok-"+newVersion || reply.KeyVersion != newVersion {
		t.Fatalf("got %d %q %s: %s", reply.Status, tok, reply.KeyVersion, reply.Body)
	}
	if got := bank.calls(); len(got) != 1 {
		t.Fatalf("bank was asked %v", got)
	}
}

func TestTokenFallsBackToPreviousKey(t *testing.T) {
	// The new key is made but not uploaded yet.
	s, bank := tokenSetup(t, oldVersion)
	tok, reply := token(t, s, tokenReq)
	if reply.Status != 200 || tok != "tok-"+oldVersion || reply.KeyVersion != oldVersion {
		t.Fatalf("got %d %q: %s", reply.Status, tok, reply.Body)
	}
	if got := bank.calls(); len(got) != 2 || got[0] != newVersion || got[1] != oldVersion {
		t.Fatalf("bank was asked %v, want new then old", got)
	}
	// The next token skips the refused key for a while.
	token(t, s, tokenReq)
	if got := bank.calls(); len(got) != 1 || got[0] != oldVersion {
		t.Fatalf("second request asked %v, want only old", got)
	}
	// After that, the newest is tried again (it may be uploaded by now).
	s.now = func() time.Time { return time.Now().Add(refusedFor + time.Minute) }
	s.Token(context.Background(), tokenReq)
	if got := bank.calls(); len(got) == 0 || got[0] != newVersion {
		t.Fatalf("later request asked %v, want new first", got)
	}
}

func TestTokenExplicitVersionHasNoFallback(t *testing.T) {
	s, bank := tokenSetup(t, oldVersion)
	req := tokenReq
	req.KeyVersion = newVersion
	_, reply := token(t, s, req)
	if reply.Status != 401 || !strings.Contains(string(reply.Body), "invalid_client") {
		t.Fatalf("got %d: %s", reply.Status, reply.Body)
	}
	if got := bank.calls(); len(got) != 1 {
		t.Fatalf("bank was asked %v", got)
	}
}

func TestTokenNoKeyKnown(t *testing.T) {
	s, bank := tokenSetup(t)
	_, reply := token(t, s, tokenReq)
	if reply.Status != 401 {
		t.Fatalf("got %d: %s", reply.Status, reply.Body)
	}
	if got := bank.calls(); len(got) != 2 {
		t.Fatalf("bank was asked %v, want both keys once", got)
	}
}

func TestTokenRefusedBeforeTheBank(t *testing.T) {
	s, bank := tokenSetup(t, newVersion)
	cases := map[string]struct {
		req    TokenRequest
		status int
		code   string
	}{
		"no bank":         {TokenRequest{ClientID: "rara-rapid-excel-treasury", AccountNo: "1"}, 400, "invalid_request"},
		"path in bank":    {TokenRequest{Bank: "../x", ClientID: "rara-rapid-excel-treasury", AccountNo: "1"}, 400, "invalid_request"},
		"slash in acct":   {TokenRequest{Bank: "abcbank", ClientID: "rara-rapid-excel-treasury", AccountNo: "1/2"}, 400, "invalid_request"},
		"unknown bank":    {TokenRequest{Bank: "xyzbank", ClientID: "rara-rapid-excel-treasury", AccountNo: "1"}, 404, "unknown_bank"},
		"unknown client":  {TokenRequest{Bank: "abcbank", ClientID: "other-client", AccountNo: "1"}, 404, "unknown_client"},
		"unknown version": {TokenRequest{Bank: "abcbank", ClientID: "rara-rapid-excel-treasury", AccountNo: "1", KeyVersion: "01JNOPE"}, 404, "unknown_client"},
	}
	for name, c := range cases {
		_, terr := s.Token(context.Background(), c.req)
		if terr == nil || terr.Status != c.status || terr.Code != c.code {
			t.Errorf("%s: got %v", name, terr)
		}
	}
	if got := bank.calls(); len(got) != 0 {
		t.Fatalf("bank was asked %v", got)
	}
}
