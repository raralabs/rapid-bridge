//go:build windows

package cli

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	server "rapid-bridge/cmd/server"
	"rapid-bridge/internal/installer"
	"strings"

	"github.com/spf13/cobra"
)

// "rapid-bridge installer ..." is run by the Windows installer (MSI) as
// SYSTEM, and by the setup app. It is hidden from --help because people use
// the installer, not these commands.

var installerPort int
var installerProxy string
var installerProxyStdin bool
var installerStartWithWindows bool
var installerKeepRunning bool

var installerCmd = &cobra.Command{
	Use:    "installer",
	Short:  "Steps run by the Windows installer",
	Hidden: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		if homeDir == "" {
			return errors.New("--home is required")
		}
		abs, err := filepath.Abs(homeDir)
		if err != nil {
			return err
		}
		homeDir = abs
		return nil
	},
}

var installerConfigureCmd = &cobra.Command{
	Use:   "configure",
	Short: "Create or update the data folder, certificate, access key and settings",
	RunE: func(cmd *cobra.Command, args []string) error {
		proxy := installerProxy
		if installerProxyStdin {
			// The proxy can hold a password, which other users could read
			// on a command line. The installer and the setup app send it
			// on stdin instead.
			line, err := bufio.NewReader(os.Stdin).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			proxy = strings.TrimSpace(line)
		}
		var start *bool
		if cmd.Flags().Changed("start-with-windows") {
			start = &installerStartWithWindows
		}
		return installer.Configure(installer.Options{
			Home:             homeDir,
			ServiceName:      server.ServiceName,
			Port:             installerPort,
			Proxy:            proxy,
			StartWithWindows: start,
			Out:              cmd.OutOrStdout(),
		})
	},
}

var installerStartupCmd = &cobra.Command{
	Use:   "startup",
	Short: "Set whether the service starts with Windows",
	Long:  "Changes only the start type; the service keeps running or stays stopped.",
	RunE: func(cmd *cobra.Command, args []string) error {
		if !cmd.Flags().Changed("start-with-windows") {
			return errors.New("--start-with-windows=true or --start-with-windows=false is required")
		}
		return installer.SetStartup(server.ServiceName, installerStartWithWindows, cmd.OutOrStdout())
	},
}

var installerVerifyCmd = &cobra.Command{
	Use:   "verify",
	Short: "Check that the bridge answers over HTTPS with a certificate Windows trusts",
	Long:  "Afterwards the service is stopped unless it starts with Windows or --keep-running is given.",
	RunE: func(cmd *cobra.Command, args []string) error {
		return installer.Verify(homeDir, server.ServiceName, installerKeepRunning, cmd.OutOrStdout())
	},
}

var installerRemoveCmd = &cobra.Command{
	Use:   "remove",
	Short: "Remove the certificate from Windows' trusted roots and delete the registry settings",
	Long:  "Keeps the data folder: its keys are registered at the bank.",
	RunE: func(cmd *cobra.Command, args []string) error {
		return installer.Remove(cmd.OutOrStdout())
	},
}

func init() {
	installerConfigureCmd.Flags().IntVar(&installerPort, "port", 18443, "Port on 127.0.0.1")
	installerConfigureCmd.Flags().StringVar(&installerProxy, "proxy", "", "Proxy for calls to the bank; empty to connect directly")
	installerConfigureCmd.Flags().BoolVar(&installerProxyStdin, "proxy-stdin", false, "Read the proxy from the first line of stdin instead of --proxy, so its password is not on the command line")
	installerConfigureCmd.Flags().BoolVar(&installerStartWithWindows, "start-with-windows", false, "Start the service with Windows; without the flag the current choice is kept")
	installerStartupCmd.Flags().BoolVar(&installerStartWithWindows, "start-with-windows", false, "Start the service with Windows")
	installerVerifyCmd.Flags().BoolVar(&installerKeepRunning, "keep-running", false, "Leave the service running: it was running before the install")
	installerCmd.AddCommand(installerConfigureCmd, installerStartupCmd, installerVerifyCmd, installerRemoveCmd)
	RootCmd.AddCommand(installerCmd)
}
