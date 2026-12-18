package setup

import (
	"log"
	"net/http"
	"rapid-bridge/domain/port"
	"rapid-bridge/internal/adapter/cache"
	"rapid-bridge/internal/adapter/config"
	keymanagementfs "rapid-bridge/internal/adapter/keymanagement_fs"
	"rapid-bridge/internal/adapter/logger"
)

// Options are what the server or CLI chose from .env before building the
// application.
type Options struct {
	Log logger.Options
	// HTTP is the client for calls to Rapid (httpclient.NewOutbound).
	HTTP *http.Client
}

type Application struct {
	Config   port.ServerConfig
	Logger   port.Logger
	KeyCache port.KeyCache
	HTTP     *http.Client
}

type CLIApplication struct {
	Config   port.CLIConfig
	Logger   port.Logger
	KeyCache port.KeyCache
	HTTP     *http.Client
}

func NewApplication(opts Options) *Application {
	logger, err := logger.NewZapLogger(opts.Log)
	if err != nil {
		log.Fatalf("failed to initialize logger: %v", err)
	}

	cfg, err := config.LoadServerConfig()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	keyLoader := keymanagementfs.NewFSKeyLoader()

	keyCacheAdapter := cache.NewKeyCacheAdapter(keyLoader, logger)

	return &Application{
		Config:   cfg,
		Logger:   logger,
		KeyCache: keyCacheAdapter,
		HTTP:     opts.HTTP,
	}
}

func NewCLIApplication(opts Options) *CLIApplication {
	logger, err := logger.NewZapLogger(opts.Log)
	if err != nil {
		log.Fatalf("failed to initialize logger: %v", err)
	}

	cfg, err := config.LoadCLIConfig()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	keyLoader := keymanagementfs.NewFSKeyLoader()

	keyCache := cache.NewKeyCacheAdapter(keyLoader, logger)

	return &CLIApplication{
		Config:   cfg,
		Logger:   logger,
		KeyCache: keyCache,
		HTTP:     opts.HTTP,
	}
}
