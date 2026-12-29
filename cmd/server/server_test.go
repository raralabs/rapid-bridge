package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"rapid-bridge/constants"
	"rapid-bridge/internal/setup"
	"rapid-bridge/pkg/config"
	"strings"
	"testing"
)

const testKey = "0123456789abcdef0123456789abcdef"

// status is what a bridge with accessKey answers to a request that sends key.
func status(t *testing.T, accessKey, method, path, key string) int {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.Mkdir(constants.RapidBridgeData, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(constants.RapidBridgeData+"/core.json", []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := NewEcho(setup.NewApplication(setup.Options{HTTP: http.DefaultClient}), &config.Config{AccessKey: accessKey})
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set(constants.AccessKeyHeader, key)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec.Code
}

// The bridge signs /token and /accounts itself, so a bridge without an
// access key must not have them. 400 is the route refusing the empty body.
func TestSignedRoutesNeedTheAccessKey(t *testing.T) {
	for _, c := range []struct {
		name, accessKey, method, path, key string
		want                               int
	}{
		{"token, no access key set", "", "POST", "/api/v1/token", "", 404},
		{"accounts, no access key set", "", "POST", "/api/v1/accounts", "", 404},
		{"setup, no access key set", "", "GET", "/api/v1/setup", "", 404},
		{"resource, no access key set", "", "POST", "/api/v1/resource/balance", "", 400},
		{"register, no access key set", "", "POST", "/api/v1/application/register", "", 400},
		{"token without the key", testKey, "POST", "/api/v1/token", "", 401},
		{"accounts with a wrong key", testKey, "POST", "/api/v1/accounts", "wrong", 401},
		{"resource without the key", testKey, "POST", "/api/v1/resource/balance", "", 401},
		{"token with the key", testKey, "POST", "/api/v1/token", testKey, 400},
		{"accounts with the key", testKey, "POST", "/api/v1/accounts", testKey, 400},
		{"register in local mode", testKey, "POST", "/api/v1/application/register", testKey, 404},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := status(t, c.accessKey, c.method, c.path, c.key); got != c.want {
				t.Errorf("%s %s = %d, want %d", c.method, c.path, got, c.want)
			}
		})
	}
}
