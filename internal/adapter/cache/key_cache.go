package cache

import (
	"crypto/ed25519"
	"crypto/rsa"
	"fmt"
	"os"
	"rapid-bridge/domain/port"
	"rapid-bridge/internal/dto/application"
	"rapid-bridge/pkg/util"
	"strings"
	"sync"

	"go.uber.org/zap"
)

// KeyCacheAdapter keeps keys in memory after the first load from disk.
//
// Application keys are cached per application slug and key version, so a
// request for a new key version loads the new keys instead of reusing the
// previous version's. Bank keys are cached per bank slug and loaded again
// when either key file changes, so a bank that rotates its keys (rapid-bridge
// init bank again) needs no restart. Only complete,
// successful loads are cached; a failed load is retried on the next request.
// The adapter is safe for concurrent use.
type KeyCacheAdapter struct {
	mu sync.Mutex

	applicationPrivateCache map[string]*application.ApplicationKeys // slug/version -> private keys
	applicationPublicCache  map[string]*application.ApplicationKeys // slug/version -> public key PEM bytes
	bankCache               map[string]bankEntry                    // bank slug -> public keys

	loader port.KeyLoader
	logger port.Logger
}

func NewKeyCacheAdapter(keyLoader port.KeyLoader, logger port.Logger) port.KeyCache {
	return &KeyCacheAdapter{
		applicationPrivateCache: make(map[string]*application.ApplicationKeys),
		applicationPublicCache:  make(map[string]*application.ApplicationKeys),
		bankCache:               make(map[string]bankEntry),

		loader: keyLoader,
		logger: logger,
	}
}

// bankEntry is a bank's keys and the state of their files when loaded.
type bankEntry struct {
	keys  *application.BankKeys
	stamp string
}

// fileStamp names the version of the files on disk: their size and time of
// last change. An unreadable file gives "", which never matches a cached
// entry, so the load runs and reports the real error.
func fileStamp(paths ...string) string {
	var b strings.Builder
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return ""
		}
		fmt.Fprintf(&b, "%d/%d;", fi.Size(), fi.ModTime().UnixNano())
	}
	return b.String()
}

func versionKey(slug, keyVersion string) string {
	return slug + "/" + keyVersion
}

// GetKeys returns the application's private keys for keyVersion and the bank's
// public keys.
func (c *KeyCacheAdapter) GetKeys(source, destination, keyVersion string) (*application.Keys, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	appKeys, err := c.applicationPrivateKeys(source, keyVersion)
	if err != nil {
		return nil, err
	}
	bankKeys, err := c.bankKeys(destination)
	if err != nil {
		return nil, err
	}
	return &application.Keys{ApplicationKeys: appKeys, BankKeys: bankKeys}, nil
}

// SigningKey returns the application's Ed25519 private key for keyVersion.
func (c *KeyCacheAdapter) SigningKey(application, keyVersion string) (ed25519.PrivateKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	keys, err := c.applicationPrivateKeys(application, keyVersion)
	if err != nil {
		return nil, err
	}
	return keys.EDPrivateKey, nil
}

func (c *KeyCacheAdapter) applicationPrivateKeys(source, keyVersion string) (*application.ApplicationKeys, error) {
	k := versionKey(source, keyVersion)
	if cached, ok := c.applicationPrivateCache[k]; ok {
		return cached, nil
	}

	tempKey, err := c.loader.LoadPrivateKey(util.GetRSAPrivateKeyPath(source, keyVersion))
	if err != nil {
		c.logger.Error("Failed to load Application's RSA Private Key from file", zap.String("error", err.Error()))
		return nil, fmt.Errorf("application %s, key version %s: RSA private key: %w", source, keyVersion, err)
	}
	rsaPrivateKey, ok := tempKey.(*rsa.PrivateKey)
	if !ok {
		c.logger.Error("Failed to convert datatype from any to *rsa.PrivateKey")
		return nil, fmt.Errorf("application %s, key version %s: RSA private key has the wrong type", source, keyVersion)
	}

	tempKey, err = c.loader.LoadPrivateKey(util.GetEd25519PrivateKeyPath(source, keyVersion))
	if err != nil {
		c.logger.Error("Failed to load Application's ED25519 Private Key from file", zap.String("error", err.Error()))
		return nil, fmt.Errorf("application %s, key version %s: Ed25519 private key: %w", source, keyVersion, err)
	}
	ed25519PrivateKey, ok := tempKey.(ed25519.PrivateKey)
	if !ok {
		c.logger.Error("Failed to convert datatype from any to ed25519.PrivateKey")
		return nil, fmt.Errorf("application %s, key version %s: Ed25519 private key has the wrong type", source, keyVersion)
	}

	keys := &application.ApplicationKeys{RSAPrivateKey: rsaPrivateKey, EDPrivateKey: ed25519PrivateKey}
	c.applicationPrivateCache[k] = keys
	return keys, nil
}

func (c *KeyCacheAdapter) bankKeys(destination string) (*application.BankKeys, error) {
	rsaPath, edPath := util.GetBankRSAPublicKeyPath(destination), util.GetBankEd25519PublicKeyPath(destination)
	stamp := fileStamp(rsaPath, edPath)
	if cached, ok := c.bankCache[destination]; ok && stamp != "" && cached.stamp == stamp {
		return cached.keys, nil
	}

	tempKey, err := c.loader.LoadPublicKey(rsaPath)
	if err != nil {
		c.logger.Error("Failed to load Bank's RSA Public Key from file", zap.String("error", err.Error()))
		return nil, fmt.Errorf("bank %s: RSA public key: %w", destination, err)
	}
	bankRsaPublicKey, ok := tempKey.(*rsa.PublicKey)
	if !ok {
		c.logger.Error("Failed to convert datatype from any to *rsa.PublicKey")
		return nil, fmt.Errorf("bank %s: RSA public key has the wrong type", destination)
	}

	tempKey, err = c.loader.LoadPublicKey(edPath)
	if err != nil {
		c.logger.Error("Failed to load Bank's ED25519 Public Key from file", zap.String("error", err.Error()))
		return nil, fmt.Errorf("bank %s: Ed25519 public key: %w", destination, err)
	}
	bankEdPublicKey, ok := tempKey.(ed25519.PublicKey)
	if !ok {
		c.logger.Error("Failed to convert datatype from any to ed25519.PublicKey")
		return nil, fmt.Errorf("bank %s: Ed25519 public key has the wrong type", destination)
	}

	keys := &application.BankKeys{RSAPublicKey: bankRsaPublicKey, EDPublicKey: bankEdPublicKey}
	c.bankCache[destination] = bankEntry{keys: keys, stamp: stamp}
	return keys, nil
}

// GetRawApplicationKeys returns the PEM bytes of the application's public keys
// for keyVersion.
func (c *KeyCacheAdapter) GetRawApplicationKeys(source, rsaPublicKeyPath string, edPublicKeyPath string, keyVersion string, isApp bool) (*application.ApplicationKeys, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	k := versionKey(source, keyVersion)
	if cached, ok := c.applicationPublicCache[k]; ok {
		return cached, nil
	}

	rsaPublicKeyBytes, err := util.ReadFile(rsaPublicKeyPath)
	if err != nil {
		c.logger.Error("Failed to read RSA public keys", zap.String("error", err.Error()))
		return nil, fmt.Errorf("application %s, key version %s: RSA public key: %w", source, keyVersion, err)
	}
	edPublicKeyBytes, err := util.ReadFile(edPublicKeyPath)
	if err != nil {
		c.logger.Error("Failed to read ED25519 public keys", zap.String("error", err.Error()))
		return nil, fmt.Errorf("application %s, key version %s: Ed25519 public key: %w", source, keyVersion, err)
	}

	keys := &application.ApplicationKeys{RSAPublicKey: rsaPublicKeyBytes, EDPublicKey: edPublicKeyBytes}
	c.applicationPublicCache[k] = keys
	return keys, nil
}
