package cli

import (
	"errors"
	"fmt"
	"net/url"
	"rapid-bridge/constants"
	httpclient "rapid-bridge/internal/adapter/http_client"
	keymanagementfs "rapid-bridge/internal/adapter/keymanagement_fs"
	"rapid-bridge/internal/handler"
	"rapid-bridge/internal/service"
	"strings"

	"rapid-bridge/internal/setup"
	"rapid-bridge/pkg/util"
	"slices"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var bankSlug string

var rapidUrl string

var rapidAPIUrl string

// Flags for running without prompts.
var bankFetch bool
var bankOverwrite bool
var bankJSON bool

var initBankCmd = &cobra.Command{
	Use:   "bank",
	Short: "Initialize bank configuration",
	Long: `Initialize bank configuration.

Without flags the command asks what to do. To run it without prompts, for
example from a setup program:

  rapid-bridge init bank --slug bankAbc --rapidUrl https://portal.example --fetch --overwrite --json

A --rapidUrl with no path is the portal address: the bridge then uses
https://portal.example/api/v1 and, unless --rapidAPIUrl is given,
https://portal.example/connect.`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if !util.ValidSlug(bankSlug) {
			return fmt.Errorf("--slug %q is not valid: use letters, digits, '.', '_' and '-' only", bankSlug)
		}
		rapidUrl, rapidAPIUrl = expandPortalURL(rapidUrl, rapidAPIUrl)
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		out := output{json: bankJSON}

		app := cmd.Context().Value(constants.Application).(*setup.CLIApplication)

		// check if this bankSlug is already registered in registered banks of cli config
		isBankRegistered := slices.Contains(app.Config.GetRegisteredBanks(), bankSlug)

		if isBankRegistered && !bankOverwrite {
			if bankJSON || bankFetch {
				return out.fail(fmt.Errorf("bank %s is already set up; add --overwrite to replace its URLs and keys", bankSlug))
			}
			fmt.Printf("\nThis bank: %s is already registered", bankSlug)
			fmt.Println("\n\nDo you want to re-initialize the bank? \n[1:Yes || 2:No]")
			fmt.Print("\nEnter your choice: ")

			var choice int
			fmt.Scanln(&choice)

			if choice == 2 {
				return nil
			} else if choice != 1 {
				return errors.New("invalid choice")
			}
		}
		if bankJSON && !bankFetch {
			return out.fail(errors.New("--json needs --fetch: the other option asks for key file paths"))
		}

		out.say("\nInitializing Bank...")

		var choice int
		if bankFetch {
			choice = 1
		} else {
			fmt.Println("Choose an option:")
			fmt.Println("1) Fetch Bank Public Keys")
			fmt.Println("2) You already have the Bank Public Keys")
			fmt.Print("Enter your choice: ")
			fmt.Scanln(&choice)
		}

		var rsaPublicKeyPath string
		var ed25519PublicKeyPath string

		http_client := httpclient.NewHttpClient(app.Logger, app.HTTP)
		keyService := service.NewKeyService(keymanagementfs.NewFSKeyLoader(), keymanagementfs.NewFSKeyConverter(), keymanagementfs.NewFSKeySaver(), http_client, app.Logger, app.Config)
		keyHandler := handler.NewKeyHandler(keyService)

		switch choice {
		case 1:
			out.say("Fetching Bank Public Keys...")
			if err := keyHandler.HandleBankFetchKeys(rapidUrl, bankSlug); err != nil {
				app.Logger.Error("Error while fetching bank public keys", zap.String("error", err.Error()))
				return out.fail(fmt.Errorf("fetch bank public keys from %s: %w", rapidUrl, err))
			}

			out.say("Bank Public Keys fetched successfully")
		case 2:
			fmt.Println("Please provide the path to your bank's public and private key files.")

			fmt.Print("RSA Public key path: ")
			fmt.Scanln(&rsaPublicKeyPath)

			fmt.Print("Ed25519 Public key path: ")
			fmt.Scanln(&ed25519PublicKeyPath)

			if err := keyHandler.HandleBankExistingKeys(bankSlug, rsaPublicKeyPath, ed25519PublicKeyPath); err != nil {
				app.Logger.Error("Error while handling existing rsa and ed25519 keys of bank", zap.String("error", err.Error()))
				return out.fail(fmt.Errorf("load existing bank keys: %w", err))
			}

			fmt.Println("Bank RSA and ED25519 keys loaded successfully")
		default:
			// Used to fall through and save a config with no keys.
			return out.fail(errors.New("invalid choice"))
		}

		if !isBankRegistered {
			app.Config.AddRegisteredBanks(bankSlug)
		}

		app.Config.AddBankSlug(bankSlug)
		app.Config.AddBankRapidUrl(rapidUrl)
		app.Config.AddBankRapidAPIUrl(rapidAPIUrl)

		app.Config.AddBankKeysPaths(constants.RapidBridgeData+"/bank/"+bankSlug+"/rsa_public_key.pem", constants.RapidBridgeData+"/bank/"+bankSlug+"/ed25519_public_key.pem")

		// TODO: Create a util function to create a file path without manually appending names to a string

		if err := app.Config.SaveBankConfigToFile(); err != nil {
			app.Logger.Error("Error while saving config to file", zap.String("error", err.Error()))
			return out.fail(fmt.Errorf("save config: %w", err))
		}

		app.Logger.Info("Bank configuration initialized successfully")

		return out.result(map[string]string{
			"slug":          bankSlug,
			"rapid_url":     rapidUrl,
			"rapid_api_url": rapidAPIUrl,
			"token_url":     strings.TrimRight(rapidUrl, "/") + "/oauth/token",
		})
	},
}

func init() {
	initBankCmd.Flags().StringVar(&bankSlug, "slug", "", "Bank slug identifier (required)")
	initBankCmd.MarkFlagRequired("slug")

	initBankCmd.Flags().StringVar(&rapidUrl, "rapidUrl", "", "Rapid URL (required)")
	initBankCmd.MarkFlagRequired("rapidUrl")

	initBankCmd.Flags().StringVar(&rapidAPIUrl, "rapidAPIUrl", "", "Rapid API URL")
	//initBankCmd.MarkFlagRequired("rapidAPIUrl")

	initBankCmd.Flags().BoolVar(&bankFetch, "fetch", false, "Fetch the bank's public keys without asking")
	initBankCmd.Flags().BoolVar(&bankOverwrite, "overwrite", false, "Replace the URLs and keys of a bank that is already set up, without asking")
	initBankCmd.Flags().BoolVar(&bankJSON, "json", false, "Print the result as JSON")
}

// expandPortalURL treats a --rapidUrl without a path as the portal address,
// as the setup app does: Rapid's API is at /api/v1 and the connect API at
// /connect on the portal host.
func expandPortalURL(rapid, api string) (string, string) {
	u, err := url.Parse(strings.TrimSpace(rapid))
	if err != nil || u.Host == "" || strings.Trim(u.Path, "/") != "" {
		return rapid, api
	}
	base := u.Scheme + "://" + u.Host
	if api == "" {
		api = base + "/connect"
	}
	return base + "/api/v1", api
}
