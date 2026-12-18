package service

import (
	"encoding/json"
	"rapid-bridge/constants"
	"rapid-bridge/domain/port"
	"rapid-bridge/domain/security"
	"rapid-bridge/internal/adapter"
	"rapid-bridge/internal/dto/application"
	"rapid-bridge/internal/dto/rapid"
	"rapid-bridge/pkg/util"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

type RapidResourceService struct {
	loader   port.KeyLoader
	security security.Security
	logger   port.Logger
	config   port.ServerConfig
	keyCache port.KeyCache
	rapid    adapter.RapidLinks
}

func (r *RapidResourceService) HandleResource(c echo.Context, request application.ResourceRequest) (application.ResourceResponse, error) {
	ctx := util.GetReqCtxFromEchoCtx(c)

	from := ctx.Value(constants.From).(string)
	to := ctx.Value(constants.To).(string)
	keyVersion := ctx.Value(constants.KeyVersion).(string)

	// The Rapid to call: RAPID_LINKS_URL when set, else the bank's own.
	rapidLinksUrl := r.config.GetRapidLinksUrl()
	if rapidLinksUrl == "" {
		var err error
		if rapidLinksUrl, err = adapter.BankRapidURL(to); err != nil {
			r.logger.Error("Unknown destination bank", zap.String("destination_slug", to), zap.String("error", err.Error()))
			return application.ResourceResponse{
				StatusCode: 400,
				Message:    err.Error(),
			}, err
		}
	}

	r.logger.Info("Application details for Rapid request",
		zap.String("source_slug", from),
		zap.String("destination_slug", to),
		zap.String("key_version", keyVersion),
		zap.String("rapid_url", rapidLinksUrl),
		zap.String("rapid_url_path", c.Request().URL.Path),
	)

	// Load keys from cache instead of file
	// If loading from cache fails then loading keys from the file structure

	keys, err := r.keyCache.GetKeys(from, to, keyVersion)
	if err != nil {
		r.logger.Error("Failed to load keys", zap.String("error", err.Error()))
		return application.ResourceResponse{
			StatusCode: 400,
			Message:    "Keys not available: " + err.Error(),
		}, err
	}

	// Marshal request into JSON
	data, err := json.Marshal(request)
	if err != nil {
		r.logger.Error("Failed to marshal request", zap.String("error", err.Error()))
		return application.ResourceResponse{
			StatusCode: 400,
			Message:    "Invalid request payload: " + err.Error(),
		}, err
	}

	// Encrypt payload
	ciphertext, encryptedAESKey, nonce, err := r.security.Encrypt(data, keys.BankKeys.RSAPublicKey)
	if err != nil {
		r.logger.Error("Failed to encrypt payload", zap.String("error", err.Error()))
		return application.ResourceResponse{
			StatusCode: 500,
			Message:    "Encryption failed: " + err.Error(),
		}, err
	}

	// Sign payload
	signature, err := r.security.CreateDigitalSignature(keys.ApplicationKeys.EDPrivateKey, ciphertext, encryptedAESKey, nonce)
	if err != nil {
		r.logger.Error("Failed to create digital signature", zap.String("error", err.Error()))
		return application.ResourceResponse{
			StatusCode: 500,
			Message:    "Digital signature failed: " + err.Error(),
		}, err
	}

	// Create base64 encrypted payload
	base64EncryptedPayload, err := r.security.CreateBase64Encrypted(ciphertext, encryptedAESKey, nonce)
	if err != nil {
		r.logger.Error("Failed to create base64 encrypted payload", zap.String("error", err.Error()))
		return application.ResourceResponse{
			StatusCode: 500,
			Message:    "Base64 encryption failed: " + err.Error(),
		}, err
	}

	// Build Rapid resource request
	rapidResourceRequest := rapid.RapidResourceRequest{
		From:       from,
		To:         to,
		Message:    base64EncryptedPayload,
		Signature:  signature,
		KeyVersion: keyVersion,
	}

	// Send request to Rapid Links
	rapidResourceResponse, err := r.rapid.Send(r.logger, rapidLinksUrl, c.Request().URL.Path, rapidResourceRequest, c.Request().Header)
	if err != nil {
		r.logger.Error("Failed to send request to Rapid Links", zap.String("error", err.Error()))
		return application.ResourceResponse{
			StatusCode: 502,
			Message:    "Failed to communicate with Rapid Links: " + err.Error(),
		}, err
	}

	// For Unencrypted Response
	// Check status code from Rapid Links
	if !(rapidResourceResponse.StatusCode >= 200 && rapidResourceResponse.StatusCode < 300) {
		r.logger.Error("Rapid Links returned error with Status Code `", zap.Int("status_code", rapidResourceResponse.StatusCode), " and Message `", zap.String("message", string(rapidResourceResponse.GetMessage())), "`")
		return application.ResourceResponse{
			StatusCode: rapidResourceResponse.StatusCode,
			Message:    string(rapidResourceResponse.GetMessage()),
		}, nil
	}

	// For Encrypted Response
	from = rapidResourceResponse.GetFrom()
	to = rapidResourceResponse.GetTo()
	message := rapidResourceResponse.GetMessage()
	signature = rapidResourceResponse.GetSignature()

	r.logger.Info("Successfully called to Rapid", zap.String("URL", rapidLinksUrl+c.Request().URL.Path), zap.String("Source Slug", rapidResourceRequest.From), zap.String("Destination Slug", rapidResourceRequest.To), zap.String("Key Version", rapidResourceRequest.KeyVersion))

	// Decode base64 encrypted message
	ciphertext, encryptedAESKey, nonce, err = r.security.DecodeBase64Encrypted(message)
	if err != nil {
		r.logger.Error("Failed to decode message", zap.String("error", err.Error()))
		return application.ResourceResponse{
			StatusCode: 500,
			Message:    "Failed to decode message: " + err.Error(),
		}, err
	}

	// Decrypt payload
	decryptedPayload, err := r.security.Decrypt(keys.ApplicationKeys.RSAPrivateKey, ciphertext, encryptedAESKey, nonce)
	if err != nil {
		r.logger.Error("Failed to decrypt payload", zap.String("error", err.Error()))
		return application.ResourceResponse{
			StatusCode: 500,
			Message:    "Failed to decrypt message: " + err.Error(),
		}, err
	}

	// Verify digital signature
	err = r.security.VerifyDigitalSignature(message, signature, keys.BankKeys.EDPublicKey)
	if err != nil {
		r.logger.Error("Failed to verify digital signature", zap.String("error", err.Error()))
		return application.ResourceResponse{
			StatusCode: 400,
			Message:    "Invalid digital signature: " + err.Error(),
		}, err
	}

	return application.ResourceResponse{
		StatusCode: rapidResourceResponse.StatusCode,
		Message:    string(decryptedPayload),
	}, nil

}

func NewRapidResourceService(keyLoader port.KeyLoader, security security.Security, logger port.Logger, config port.ServerConfig, keyCache port.KeyCache, rapid adapter.RapidLinks) *RapidResourceService {
	return &RapidResourceService{
		loader:   keyLoader,
		security: security,
		logger:   logger,
		config:   config,
		keyCache: keyCache,
		rapid:    rapid,
	}
}
