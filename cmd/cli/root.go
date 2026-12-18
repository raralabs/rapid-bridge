package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	server "rapid-bridge/cmd/server"
	"rapid-bridge/constants"
	httpclient "rapid-bridge/internal/adapter/http_client"
	"rapid-bridge/internal/setup"
	"rapid-bridge/pkg/config"

	"github.com/spf13/cobra"
)

// homeDir is the folder holding .env and _rapid_bridge_data. Commands run in
// the current folder when it is empty, as before.
var homeDir string

var RootCmd = &cobra.Command{
	Use:   "rapid-bridge",
	Short: "Rapid Bridge CLI - Backend utility",
	Long:  `Rapid Bridge is a CLI tool for backend initialization and management.`,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		client, err := enterHome()
		if err != nil {
			return err
		}
		app := setup.NewCLIApplication(setup.Options{HTTP: client})
		ctx := context.WithValue(cmd.Context(), constants.Application, app)
		cmd.SetContext(ctx)
		return nil
	},
}

// enterHome changes to the --home folder (or RAPID_BRIDGE_HOME) and returns
// the client for calls to Rapid, with the proxy from .env if there is one. A
// Windows service starts in C:\Windows\System32, so the installer passes
// --home.
func enterHome() (*http.Client, error) {
	if err := chdirHome(); err != nil {
		return nil, err
	}
	cfg, err := config.LoadOptionalConfig()
	if err != nil {
		return nil, err
	}
	return httpclient.NewOutbound(cfg.ProxyURL)
}

// chdirHome changes to the --home folder (or RAPID_BRIDGE_HOME), if given.
func chdirHome() error {
	if homeDir == "" {
		homeDir = os.Getenv("RAPID_BRIDGE_HOME")
	}
	if homeDir != "" {
		if err := os.Chdir(homeDir); err != nil {
			return fmt.Errorf("--home: %w", err)
		}
	}
	return nil
}

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize Rapid Bridge",
	Long:  `Initialize Rapid Bridge.`,
}

func init() {
	RootCmd.PersistentFlags().StringVar(&homeDir, "home", "", "Folder holding .env and _rapid_bridge_data (default: current folder, or RAPID_BRIDGE_HOME)")

	initCmd.AddCommand(initAppCmd)
	initCmd.AddCommand(initBankCmd)
	initCmd.AddCommand(server.InitServerCmd)

	RootCmd.AddCommand(initCmd)
}

func Execute() {
	// Cobra has already printed "Error: ..." on stderr.
	if err := RootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
