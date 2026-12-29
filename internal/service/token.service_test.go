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
	"reflect"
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
	// The grant's own fields, as the bank's test client sends them, and the
	// kid the bank accepts for it.
	prefix := "application/rara-rapid-excel-treasury/sig/"
	var grantOK bool
	switch f.Get("grant_type") {
	case "client_credentials":
		prefix = "application/rara-rapid-excel-treasury/account/0012345678/sig/"
		grantOK = f.Get("account_no") == "0012345678" && !f.Has("code") && !f.Has("refresh_token")
	case "authorization_code":
		grantOK = f.Get("code") == "the-code" && f.Get("redirect_uri") == "http://127.0.0.1:53682/callback" &&
			f.Get("code_verifier") == testVerifier && !f.Has("account_no") && !f.Has("refresh_token")
	case "refresh_token":
		grantOK = f.Get("refresh_token") == "the-refresh-token" && !f.Has("account_no") && !f.Has("code")
	}
	if !grantOK || f.Get("client_assertion_type") != assertionType || f.Get("client_id") != "rara-rapid-excel-treasury" {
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
	if header.Alg != "EdDSA" || header.Typ != "JWT" || !strings.HasPrefix(header.Kid, prefix) {
		refuse(401, "invalid_client", "kid "+header.Kid+" is not for grant_type "+f.Get("grant_type"))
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

const testVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk" // RFC 7636 appendix B

var codeReq = TokenRequest{Bank: "abcbank", ClientID: "rara-rapid-excel-treasury", GrantType: "authorization_code",
	Code: "the-code", RedirectURI: "http://127.0.0.1:53682/callback", CodeVerifier: testVerifier}

var refreshReq = TokenRequest{Bank: "abcbank", ClientID: "rara-rapid-excel-treasury", GrantType: "refresh_token",
	RefreshToken: "the-refresh-token"}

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

// authorization_code and refresh_token sign with the application kid, and
// fall back to the previous key like client_credentials.
func TestTokenUserGrants(t *testing.T) {
	for name, req := range map[string]TokenRequest{"authorization_code": codeReq, "refresh_token": refreshReq} {
		s, bank := tokenSetup(t, oldVersion)
		tok, reply := token(t, s, req)
		if reply.Status != 200 || tok != "tok-"+oldVersion {
			t.Fatalf("%s: got %d %q: %s", name, reply.Status, tok, reply.Body)
		}
		if got := bank.calls(); len(got) != 2 || got[0] != newVersion || got[1] != oldVersion {
			t.Fatalf("%s: bank was asked %v, want new then old", name, got)
		}
	}
}

func TestClientAssertionKid(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	for account, want := range map[string]string{
		"0012345678": "application/c/account/0012345678/sig/v1",
		"":           "application/c/sig/v1",
	} {
		jwt, err := ClientAssertion("c", account, "v1", "https://bank/oauth/token", key, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(jwt, ".")[0])
		var h struct{ Kid string }
		json.Unmarshal(raw, &h)
		if h.Kid != want {
			t.Errorf("account %q: kid %q, want %q", account, h.Kid, want)
		}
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
		"unknown grant":   {with(tokenReq, func(r *TokenRequest) { r.GrantType = "password" }), 400, "unsupported_grant_type"},
		"cc with code":    {with(tokenReq, func(r *TokenRequest) { r.Code = "x" }), 400, "invalid_request"},
		"code no code":    {with(codeReq, func(r *TokenRequest) { r.Code = "" }), 400, "invalid_request"},
		"code no uri":     {with(codeReq, func(r *TokenRequest) { r.RedirectURI = "" }), 400, "invalid_request"},
		"code rel uri":    {with(codeReq, func(r *TokenRequest) { r.RedirectURI = "/callback" }), 400, "invalid_request"},
		"code no pkce":    {with(codeReq, func(r *TokenRequest) { r.CodeVerifier = "" }), 400, "invalid_request"},
		"code short pkce": {with(codeReq, func(r *TokenRequest) { r.CodeVerifier = "abc" }), 400, "invalid_request"},
		"code w/ account": {with(codeReq, func(r *TokenRequest) { r.AccountNo = "0012345678" }), 400, "invalid_request"},
		"refresh no tok":  {with(refreshReq, func(r *TokenRequest) { r.RefreshToken = "" }), 400, "invalid_request"},
		"refresh w/ code": {with(refreshReq, func(r *TokenRequest) { r.Code = "x" }), 400, "invalid_request"},
		"refresh huge":    {with(refreshReq, func(r *TokenRequest) { r.RefreshToken = strings.Repeat("a", maxGrantValue+1) }), 400, "invalid_request"},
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

func with(r TokenRequest, f func(*TokenRequest)) TokenRequest {
	f(&r)
	return r
}

// Each grant refuses every grant field it does not use, naming it.
func TestCheckGrantRefusesOtherGrantsFields(t *testing.T) {
	set := map[string]func(*TokenRequest){
		"account_no":    func(r *TokenRequest) { r.AccountNo = "0012345678" },
		"code":          func(r *TokenRequest) { r.Code = "x" },
		"redirect_uri":  func(r *TokenRequest) { r.RedirectURI = "https://app.example/cb" },
		"code_verifier": func(r *TokenRequest) { r.CodeVerifier = testVerifier },
		"refresh_token": func(r *TokenRequest) { r.RefreshToken = "r" },
		"scope":         func(r *TokenRequest) { r.Scope = "accounts" },
	}
	bases := map[string]TokenRequest{
		grantClientCredentials: with(tokenReq, func(r *TokenRequest) { r.GrantType = grantClientCredentials }),
		grantAuthorizationCode: codeReq,
		grantRefreshToken:      refreshReq,
	}
	for grant, base := range bases {
		if terr := checkGrant(base); terr != nil {
			t.Fatalf("%s: the valid request was refused: %v", grant, terr)
		}
		for _, f := range grantFields(base) {
			name := f[0]
			if grantAllowed[grant][name] {
				continue
			}
			terr := checkGrant(with(base, set[name]))
			want := name + " is not used with grant_type " + grant
			if terr == nil || terr.Code != "invalid_request" || terr.Message != want {
				t.Errorf("%s with %s: got %v, want invalid_request: %s", grant, name, terr, want)
			}
		}
	}
}

// With several stray fields the error always names the first in grantFields.
func TestCheckGrantNamesTheSameStrayField(t *testing.T) {
	req := with(refreshReq, func(r *TokenRequest) { r.Code = "x"; r.CodeVerifier = testVerifier; r.AccountNo = "1" })
	for i := 0; i < 20; i++ {
		if terr := checkGrant(req); terr == nil || terr.Message != "account_no is not used with grant_type refresh_token" {
			t.Fatalf("got %v", terr)
		}
	}
}

// A field added to TokenRequest is either common to every grant or listed in
// grantFields, so the allowlist covers it.
func TestEveryTokenRequestFieldIsCovered(t *testing.T) {
	common := map[string]bool{"bank": true, "client_id": true, "slug": true, "grant_type": true, "key_version": true}
	listed := map[string]bool{}
	for _, f := range grantFields(TokenRequest{}) {
		listed[f[0]] = true
	}
	typ := reflect.TypeOf(TokenRequest{})
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if !common[name] && !listed[name] {
			t.Errorf("TokenRequest.%s (%q) is in neither grantFields nor the common fields", typ.Field(i).Name, name)
		}
	}
	for grant, fields := range grantAllowed {
		for name := range fields {
			if !listed[name] {
				t.Errorf("grantAllowed[%s] has %q, which grantFields does not list", grant, name)
			}
		}
	}
}
