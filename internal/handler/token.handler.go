package handler

import (
	"encoding/json"
	"net/http"
	"rapid-bridge/internal/service"

	"github.com/labstack/echo/v4"
)

// TokenHandler serves POST /api/v1/token: an access token from the bank for
// a program on this PC. See service.TokenService.
//
// Request (JSON), by grant_type (client_credentials when left out):
//
//	{"bank": "abcbank", "client_id": "rara-rapid-excel-treasury", "account_no": "0012345", "key_version": "<optional>"}
//	{"bank": ..., "client_id": ..., "grant_type": "authorization_code", "code": ..., "redirect_uri": ..., "code_verifier": ...}
//	{"bank": ..., "client_id": ..., "grant_type": "refresh_token", "refresh_token": ..., "scope": "<optional>"}
//
// Each may also have "slug", the application's slug in this bridge, when it
// is not the client_id.
//
// Reply: the bank's status and JSON reply, with "key_version" (the key that
// signed the request) added to an object reply. When the bridge could not
// ask the bank, an OAuth-style error:
//
//	400 invalid_request         a field is missing, not valid, or not used by the grant
//	400 unsupported_grant_type  grant_type is none of the three
//	404 unknown_bank      the bank is not set up in this bridge
//	404 unknown_client    there are no keys for slug, or client_id without it (or that key_version)
//	502 bank_unreachable  the bank's token endpoint did not answer
//	500 server_error      the key could not be read
type TokenHandler struct {
	tokens *service.TokenService
}

func NewTokenHandler(tokens *service.TokenService) *TokenHandler {
	return &TokenHandler{tokens: tokens}
}

func (h *TokenHandler) HandleToken(c echo.Context) error {
	var req service.TokenRequest
	dec := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 8<<10))
	if err := dec.Decode(&req); err != nil {
		return tokenError(c, http.StatusBadRequest, "invalid_request", "the body must be JSON: {\"bank\", \"client_id\", \"grant_type\", ...}")
	}
	reply, terr := h.tokens.Token(c.Request().Context(), req)
	if terr != nil {
		return tokenError(c, terr.Status, terr.Code, terr.Message)
	}

	c.Response().Header().Set("Cache-Control", "no-store")
	c.Response().Header().Set("X-Key-Version", reply.KeyVersion)
	var obj map[string]any
	if json.Unmarshal(reply.Body, &obj) != nil {
		// Not JSON (a proxy's error page, say): keep the status, say what
		// came back.
		detail := string(reply.Body)
		if len(detail) > 300 {
			detail = detail[:300]
		}
		return tokenError(c, reply.Status, "bank_error", "the bank's reply was not JSON: "+detail)
	}
	obj["key_version"] = reply.KeyVersion
	return c.JSON(reply.Status, obj)
}

func tokenError(c echo.Context, status int, code, message string) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(status, map[string]string{"error": code, "error_description": message})
}
