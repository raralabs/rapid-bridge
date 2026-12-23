package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"rapid-bridge/constants"
	"rapid-bridge/domain/port"
	"rapid-bridge/internal/adapter/config"
	"rapid-bridge/internal/dto/rapid"

	"go.uber.org/zap"
)

// RapidLinks sends the bridge's requests to Rapid.
type RapidLinks struct {
	// HTTP is the client made by httpclient.NewOutbound.
	HTTP *http.Client
	// LogBodies logs the body of every reply (BRIDGE_LOG_RAPID_RESPONSES).
	LogBodies bool
	// AllowlistOnly forwards only allowedHeaders. The server sets it in
	// local mode.
	AllowlistOnly bool
}

func (r RapidLinks) Send(logger port.Logger, rapidLinksUrl string, urlPath string, payload rapid.RapidResourceRequest, header http.Header) (rapid.RapidResourceResponse, error) {
	var response rapid.RapidResourceResponse

	if rapidLinksUrl == "" {
		var err error
		if rapidLinksUrl, err = BankRapidURL(payload.To); err != nil {
			return response, err
		}
	}

	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		logger.Error("Request send to rapid: Error while marshalling json payload", zap.String("error", err.Error()))
		return response, err
	}

	req, err := http.NewRequest("POST", rapidLinksUrl+urlPath, bytes.NewBuffer(jsonPayload))
	if err != nil {
		logger.Error("Request send to rapid: Error while creating new http request", zap.String("url", rapidLinksUrl+urlPath), zap.String("error", err.Error()))
		return response, err
	}

	req.Header = r.ForwardHeaders(header)

	resp, err := r.HTTP.Do(req)
	if err != nil {
		logger.Error("Request send to rapid: Error while sending request to rapid", zap.String("error", err.Error()))
		return response, err
	}
	defer resp.Body.Close()

	responseBodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		logger.Error("Request send to rapid: Error while reading the response body", zap.String("error", err.Error()))
		return response, err
	}

	if r.LogBodies {
		logger.Info("Request send to rapid: Response from rapid", zap.Int("status", resp.StatusCode), zap.ByteString("body", responseBodyBytes))
	} else {
		logger.Info("Request send to rapid: Response from rapid", zap.Int("status", resp.StatusCode), zap.Int("bytes", len(responseBodyBytes)))
	}

	if err := json.Unmarshal(responseBodyBytes, &response); err != nil {
		logger.Error("Request send to rapid: Error while unmarshalling the response body", zap.String("error", err.Error()))
		if r.LogBodies {
			logger.Info(fmt.Sprintf("Response from bank: %s", responseBodyBytes))
		}
		return response, err
	}

	response.StatusCode = resp.StatusCode

	return response, nil
}

// Headers that describe the connection to the bridge rather than the request,
// so they must not be copied to the request the bridge makes. Accept-Encoding
// is dropped so Go's client negotiates compression itself and decompresses
// the reply; a copied "Accept-Encoding: gzip" would leave the body compressed.
var dropHeaders = map[string]bool{
	"Accept-Encoding":         true,
	"Connection":              true,
	"Content-Length":          true,
	"Host":                    true,
	"Keep-Alive":              true,
	"Proxy-Authenticate":      true,
	"Proxy-Authorization":     true,
	"Proxy-Connection":        true,
	"Te":                      true,
	"Trailer":                 true,
	"Transfer-Encoding":       true,
	"Upgrade":                 true,
	constants.AccessKeyHeader: true,
}

// In local mode only these headers are forwarded. Local programs (Excel's
// HTTP objects, for instance) add headers of their own that Rapid has no use
// for.
var allowedHeaders = map[string]bool{
	"Accept":             true,
	"Authorization":      true,
	"Content-Type":       true,
	"X-Request-Id":       true,
	constants.From:       true,
	constants.To:         true,
	constants.KeyVersion: true,
}

// BankRapidURL is the Rapid API URL of a bank set up in this bridge, or an
// error when the bank is not set up.
func BankRapidURL(bankSlug string) (string, error) {
	bank, err := config.ReadBankSpecificConfig(bankSlug)
	if err != nil {
		return "", err
	}
	if bank.BankRapidAPIUrl == "" {
		return "", fmt.Errorf("bank %s has no Rapid API URL", bankSlug)
	}
	return bank.BankRapidAPIUrl, nil
}

// ForwardHeaders returns the caller's headers to send on to Rapid, minus the
// bridge's own access key and connection-level headers.
func (r RapidLinks) ForwardHeaders(in http.Header) http.Header {
	allowlist := r.AllowlistOnly
	out := http.Header{}
	for name, values := range in {
		canonical := http.CanonicalHeaderKey(name)
		if dropHeaders[canonical] || (allowlist && !allowedHeaders[canonical]) {
			continue
		}
		for _, value := range values {
			out.Add(name, value)
		}
	}
	return out
}
