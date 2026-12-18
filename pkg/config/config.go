package config

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/viper"
)

// Config is read from .env in the working folder (see the --home flag).
// Every setting except SERVER_PORT is optional; leaving them out keeps the
// bridge's original behaviour.
type Config struct {
	// SERVER_PORT is the listen address, e.g. ":8080" (all interfaces) or
	// "127.0.0.1:18443" (this machine only).
	ServerPort string `mapstructure:"SERVER_PORT"`

	// BRIDGE_TLS_CERT_FILE and BRIDGE_TLS_KEY_FILE switch the server to HTTPS.
	TLSCertFile string `mapstructure:"BRIDGE_TLS_CERT_FILE"`
	TLSKeyFile  string `mapstructure:"BRIDGE_TLS_KEY_FILE"`

	// BRIDGE_ACCESS_KEY, when set, must be sent in X-Bridge-Access-Key on
	// every request, and puts the bridge in local mode (see README).
	AccessKey string `mapstructure:"BRIDGE_ACCESS_KEY"`

	// BRIDGE_PROXY_URL is the proxy for calls to Rapid, e.g.
	// "http://proxy.example.com:8080" or "http://user:pass@host:port". When
	// empty, the HTTPS_PROXY / HTTP_PROXY / NO_PROXY environment variables
	// apply, as before.
	ProxyURL string `mapstructure:"BRIDGE_PROXY_URL"`

	// BRIDGE_LOG_FILE makes the server write its log to this file, rotated
	// at 10 MB with 5 old files kept, instead of the console.
	LogFile string `mapstructure:"BRIDGE_LOG_FILE"`

	// BRIDGE_LOG_RAPID_RESPONSES=true logs the body of every reply from
	// Rapid. Off by default: error replies arrive in plain text and can hold
	// account details, so only the status and size are logged.
	LogRapidResponses bool `mapstructure:"BRIDGE_LOG_RAPID_RESPONSES"`
}

var keys = []string{
	"SERVER_PORT", "BRIDGE_TLS_CERT_FILE", "BRIDGE_TLS_KEY_FILE", "BRIDGE_ACCESS_KEY",
	"BRIDGE_PROXY_URL", "BRIDGE_LOG_FILE",
	"BRIDGE_LOG_RAPID_RESPONSES",
}

// Validate checks settings that would otherwise fail later or silently.
func (c *Config) Validate() error {
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return errors.New("set both BRIDGE_TLS_CERT_FILE and BRIDGE_TLS_KEY_FILE, or neither")
	}
	if c.AccessKey != "" && len(c.AccessKey) < 32 {
		return errors.New("BRIDGE_ACCESS_KEY must be at least 32 characters")
	}
	return nil
}

// LocalMode reports whether the bridge serves only local programs that hold
// the access key.
func (c *Config) LocalMode() bool { return c.AccessKey != "" }

func load(v *viper.Viper) (*Config, error) {
	for _, k := range keys {
		_ = v.BindEnv(k)
	}
	var config Config
	if err := v.Unmarshal(&config); err != nil {
		return nil, err
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &config, nil
}

func LoadConfig() (*Config, error) {
	v := viper.New()
	v.SetConfigFile(".env")
	v.SetConfigType("env")
	if err := v.ReadInConfig(); err != nil {
		fmt.Println("Can't find the file .env : ", err)
		return nil, err
	}

	config, err := load(v)
	if err != nil {
		fmt.Println("Environment can't be loaded: ", err)
		return nil, err
	}
	return config, nil
}

// LoadOptionalConfig reads .env if there is one. CLI commands use it for the
// proxy setting; a missing .env is not an error for them.
func LoadOptionalConfig() (*Config, error) {
	v := viper.New()
	if _, err := os.Stat(".env"); err == nil {
		v.SetConfigFile(".env")
		v.SetConfigType("env")
		if err := v.ReadInConfig(); err != nil {
			return nil, err
		}
	}
	return load(v)
}
