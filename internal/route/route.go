package route

import (
	"rapid-bridge/domain/security"
	"rapid-bridge/internal/adapter"
	keymanagementfs "rapid-bridge/internal/adapter/keymanagement_fs"
	securityadapter "rapid-bridge/internal/adapter/security"
	"rapid-bridge/internal/handler"
	"rapid-bridge/internal/service"
	"rapid-bridge/internal/setup"
	"rapid-bridge/pkg/middleware"

	"github.com/labstack/echo/v4"
)

// Options are the server settings the routes depend on.
type Options struct {
	// LocalMode: the bridge serves programs on this machine only, behind
	// the access key (BRIDGE_ACCESS_KEY).
	LocalMode bool
	// LogRapidResponses logs the body of every reply from Rapid.
	LogRapidResponses bool
}

func SetupRoutes(e *echo.Echo, app *setup.Application, opts Options) {

	swaggerRoutes(e)

	api := e.Group("/api/v1")

	rapidResource := api.Group("/resource", middleware.APIContractMiddleware())
	resourceForwardingRoutes(rapidResource, app, adapter.RapidLinks{
		HTTP:          app.HTTP,
		LogBodies:     opts.LogRapidResponses,
		AllowlistOnly: opts.LocalMode,
	})

	if opts.LocalMode {
		// The bridge proves to the bank who is asking on these two, with
		// the application's own key, so they exist only behind the access
		// key. Without it, anyone who can reach the port could get a token.

		// Access tokens from the bank: programs hold no client or account
		// secret.
		api.POST("/token", handler.NewTokenHandler(service.NewTokenService(app.HTTP, app.KeyCache, app.Logger)).HandleToken)

		// A business's accounts at one bank, with the bank's reply decrypted.
		accountsSecurity := security.NewSecurity(securityadapter.NewHybridCryptography())
		api.POST("/accounts", handler.NewAccountsHandler(service.NewAccountsService(app.HTTP, app.KeyCache, *accountsSecurity, app.Logger)).HandleAccounts)

		// What has been set up in this bridge, for programs on this
		// machine. The access key protects every route.
		api.GET("/setup", handler.NewSetupHandler(app.Logger).HandleSetup)
		// No register route: every program holding the access key could
		// otherwise make keys and change core.json. Applications are added
		// with "rapid-bridge init app" or the setup app instead.
		return
	}

	// Route to register new application in bridge
	// This is just for playground and not for production
	cliApp := setup.NewCLIApplication(setup.Options{HTTP: app.HTTP})
	keyLoader := keymanagementfs.NewFSKeyLoader()
	keyConverter := keymanagementfs.NewFSKeyConverter()
	keySaver := keymanagementfs.NewFSKeySaver()
	keyService := service.NewKeyService(keyLoader, keyConverter, keySaver, nil, cliApp.Logger, cliApp.Config)
	playgroundService := service.NewPlaygroundService(cliApp.Logger, cliApp, keyLoader, keyConverter, keySaver, keyService, app.KeyCache)
	playgroundHandler := handler.NewPlaygroundHandler(cliApp.Logger, playgroundService)
	api.POST("/application/register", playgroundHandler.HandleApplicationRegister)
}

func resourceForwardingRoutes(resourceRoutes *echo.Group, app *setup.Application, rapid adapter.RapidLinks) {

	newCipher := securityadapter.NewHybridCryptography()
	newSecurity := security.NewSecurity(newCipher)

	keyLoader := keymanagementfs.NewFSKeyLoader()

	service := service.NewRapidResourceService(keyLoader, *newSecurity, app.Logger, app.Config, app.KeyCache, rapid)
	handler := handler.NewRapidResourceHandler(app.Logger, service)

	resourceRoutes.POST("/balance", handler.HandleResource)
	resourceRoutes.POST("/statement", handler.HandleResource)
	resourceRoutes.POST("/payment/initiate", handler.HandleResource)
	resourceRoutes.POST("/payment/approve", handler.HandleResource)
	resourceRoutes.POST("/account/open", handler.HandleResource)
}
