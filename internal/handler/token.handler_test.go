package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rapid-bridge/internal/service"

	"github.com/labstack/echo/v4"
)

type quietLogger struct{}

func (quietLogger) Debug(string, ...interface{}) {}
func (quietLogger) Info(string, ...interface{})  {}
func (quietLogger) Warn(string, ...interface{})  {}
func (quietLogger) Error(string, ...interface{}) {}
func (quietLogger) Panic(string, ...interface{}) {}
func (quietLogger) Fatal(string, ...interface{}) {}
func (quietLogger) Sync() error                  { return nil }

// The bridge's own refusals are OAuth-style errors and never cached.
func TestTokenHandlerErrors(t *testing.T) {
	t.Chdir(t.TempDir()) // no banks set up
	h := NewTokenHandler(service.NewTokenService(http.DefaultClient, nil, quietLogger{}))
	cases := map[string]struct {
		body   string
		status int
		code   string
	}{
		"not json":     {`bank=abcbank`, 400, "invalid_request"},
		"missing":      {`{"bank": "abcbank"}`, 400, "invalid_request"},
		"unknown bank": {`{"bank": "abcbank", "client_id": "rara-rapid-excel-treasury", "account_no": "1"}`, 404, "unknown_bank"},
	}
	for name, c := range cases {
		e := echo.New()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/token", strings.NewReader(c.body))
		req.Header.Set("Content-Type", "application/json")
		if err := h.HandleToken(e.NewContext(req, rec)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		json.Unmarshal(rec.Body.Bytes(), &got)
		if rec.Code != c.status || got.Error != c.code || got.ErrorDescription == "" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}
