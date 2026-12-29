package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"rapid-bridge/domain/port"
	httpclient "rapid-bridge/internal/adapter/http_client"
	"rapid-bridge/internal/adapter/logger"
	customErr "rapid-bridge/internal/error"
	"rapid-bridge/internal/route"
	"rapid-bridge/internal/setup"
	"rapid-bridge/pkg/config"
	"rapid-bridge/pkg/util"

	"go.uber.org/zap"

	rmiddleware "rapid-bridge/pkg/middleware"

	"github.com/labstack/echo/v4/middleware"
	"github.com/spf13/cobra"

	"github.com/labstack/echo/v4"
)

var InitServerCmd = &cobra.Command{
	Use:   "server",
	Short: "Initialize backend server configuration",
	Run: func(cmd *cobra.Command, args []string) {
		StartServer()
	},
}

func StartServer() {
	cfg, err := config.LoadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Failed to load config:", err)
		os.Exit(1)
	}
	client, err := httpclient.NewOutbound(cfg.ProxyURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Failed to configure outbound connection:", err)
		os.Exit(1)
	}

	app := setup.NewApplication(setup.Options{
		Log:  logger.Options{File: cfg.LogFile, Stacktraces: true},
		HTTP: client,
	})
	defer app.Logger.Sync()

	e := NewEcho(app, cfg)

	err = runServer(func(ctx context.Context, ready func()) error { return serve(ctx, e, cfg, app.Logger, ready) })
	if err != nil {
		app.Logger.Fatal("Server stopped", zap.Error(err))
	}
}

// NewEcho builds the HTTP handler with its middleware and routes.
func NewEcho(app *setup.Application, cfg *config.Config) *echo.Echo {
	e := echo.New()
	e.Validator = util.NewCustomValidator()

	// Custom error handler for RapidLinksError
	e.HTTPErrorHandler = func(err error, c echo.Context) {
		if rapidErr, ok := err.(customErr.RapidLinksError); ok {
			c.JSON(rapidErr.GetStatusCode(), map[string]interface{}{
				"message": rapidErr.Message,
				"code":    rapidErr.GetStatusCode(),
			})
			return
		}
		e.DefaultHTTPErrorHandler(err, c)
	}

	// A panic in a handler returns a 500 instead of dropping the connection.
	e.Use(middleware.Recover())
	e.Use(middleware.Secure())
	e.Use(middleware.RemoveTrailingSlash())
	e.Use(rmiddleware.CreateEchoLogger(app.Logger))
	if cfg.LocalMode() {
		// Local mode: only programs holding the access key may call the
		// bridge. No CORS, so web pages can't call it from a browser.
		e.Use(rmiddleware.AccessKeyMiddleware(cfg.AccessKey))
	} else {
		e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
			AllowOrigins: []string{"*"},
			AllowMethods: []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions},
		}))
	}

	route.SetupRoutes(e, app, route.Options{LocalMode: cfg.LocalMode(), LogRapidResponses: cfg.LogRapidResponses})
	return e
}

// serve listens on cfg.ServerPort and serves until ctx is cancelled. It
// fails straight away if the port is taken or the certificate can't be read.
// ready is called once the port is open.
func serve(ctx context.Context, handler http.Handler, cfg *config.Config, log port.Logger, ready func()) error {
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 30 * time.Second}
	scheme := "http"
	if cfg.TLSCertFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return fmt.Errorf("TLS certificate: %w", err)
		}
		srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		scheme = "https"
	}

	ln, err := net.Listen("tcp", cfg.ServerPort)
	if err != nil {
		return fmt.Errorf("cannot listen on %s (is another program using the port?): %w", cfg.ServerPort, err)
	}
	if srv.TLSConfig != nil {
		ln = tls.NewListener(ln, srv.TLSConfig)
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("Server started successfully", zap.String("address", scheme+"://"+ln.Addr().String()))
	ready()

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		log.Info("Server stopping")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}
