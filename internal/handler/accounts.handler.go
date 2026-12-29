package handler

import (
	"encoding/json"
	"net/http"
	"rapid-bridge/internal/service"

	"github.com/labstack/echo/v4"
)

// AccountsHandler serves POST /api/v1/accounts: the accounts a business has
// linked to an application at one bank. See service.AccountsService.
//
// Request (JSON):
//
//	{"bank": "abcbank", "client_id": "rara-rapid-excel-treasury", "pan": "123456789", "key_version": "01M9..."}
//
// "slug", the application's slug in this bridge, is needed only when it is
// not the client_id.
//
// Reply: the bank's status and JSON reply, decrypted when the bank
// encrypted it. X-Key-Version names the key that signed the request, and
// X-Rapid-Encrypted is "true" when the reply was decrypted. When the bridge
// could not ask the bank, or could not read its reply:
//
//	400 invalid_request   a field is missing or not valid
//	404 unknown_bank      the bank is not set up in this bridge
//	404 unknown_client    there is no such key_version for slug, or client_id without it, on this PC
//	502 bank_unreachable  the bank did not answer
//	502 bank_error        the reply was not JSON, too large, or its signature or encryption was wrong
//	500 server_error      the key could not be read
type AccountsHandler struct {
	accounts *service.AccountsService
}

func NewAccountsHandler(accounts *service.AccountsService) *AccountsHandler {
	return &AccountsHandler{accounts: accounts}
}

func (h *AccountsHandler) HandleAccounts(c echo.Context) error {
	var req service.AccountsRequest
	dec := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 8<<10))
	if err := dec.Decode(&req); err != nil {
		return tokenError(c, http.StatusBadRequest, "invalid_request", "the body must be JSON: {\"bank\", \"client_id\", \"pan\", \"key_version\"}")
	}
	reply, aerr := h.accounts.Accounts(c.Request().Context(), req)
	if aerr != nil {
		return tokenError(c, aerr.Status, aerr.Code, aerr.Message)
	}

	c.Response().Header().Set("Cache-Control", "no-store")
	c.Response().Header().Set("X-Key-Version", req.KeyVersion)
	if reply.Encrypted {
		c.Response().Header().Set("X-Rapid-Encrypted", "true")
	}
	if !json.Valid(reply.Body) {
		// Not JSON (a proxy's error page, say): say what came back.
		detail := string(reply.Body)
		if len(detail) > 300 {
			detail = detail[:300]
		}
		status := reply.Status
		if status >= 200 && status < 300 {
			status = http.StatusBadGateway
		}
		return tokenError(c, status, "bank_error", "the bank's reply was not JSON: "+detail)
	}
	return c.JSONBlob(reply.Status, reply.Body)
}
