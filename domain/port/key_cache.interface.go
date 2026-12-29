package port

import (
	"crypto/ed25519"
	"rapid-bridge/internal/dto/application"
)

type KeyCache interface {
	GetKeys(source, destination, keyVersion string) (*application.Keys, error)

	GetRawApplicationKeys(source, rsaPublicKeyPath string, edPublicKeyPath string, keyVersion string, isApp bool) (*application.ApplicationKeys, error)

	// SigningKey is the application's Ed25519 private key for keyVersion,
	// which signs the client assertion of a token request.
	SigningKey(application, keyVersion string) (ed25519.PrivateKey, error)
}
