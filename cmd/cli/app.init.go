package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"rapid-bridge/constants"
	keymanagementfs "rapid-bridge/internal/adapter/keymanagement_fs"
	keyhandler "rapid-bridge/internal/handler"
	"rapid-bridge/internal/service"
	"rapid-bridge/internal/setup"
	"rapid-bridge/pkg/util"
	"slices"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var applicationSlug string
var encryptionKeyValidityPeriod int
var signingKeyValidityPeriod int
var applicationInitializationReason string

// Flags for running without prompts.
var appGenerate bool
var appNewKeys bool
var appValidDays int
var appJSON bool

// MaxKeyValidityDays is the longest validity the Rapid portal accepts.
const MaxKeyValidityDays = 365

var initAppCmd = &cobra.Command{
	Use:   "app",
	Short: "Initialize app configuration",
	Long: `Initialize app configuration.

Without flags the command asks what to do. To run it without prompts, for
example from a setup program:

  rapid-bridge init app --slug my-app --generate --new-keys --valid-days 365 --json`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if !util.ValidSlug(applicationSlug) {
			return fmt.Errorf("--slug %q is not valid: use letters, digits, '.', '_' and '-' only", applicationSlug)
		}
		if cmd.Flags().Changed("valid-days") && (appValidDays < 1 || appValidDays > MaxKeyValidityDays) {
			return fmt.Errorf("--valid-days must be between 1 and %d", MaxKeyValidityDays)
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		out := output{json: appJSON}

		rootCtx := cmd.Context()
		app := rootCtx.Value(constants.Application).(*setup.CLIApplication)

		// set ulid in context
		ulid := util.GenerateULID().String()

		rootCtx = context.WithValue(rootCtx, constants.ApplicationUlid, ulid)

		// check if this applicationSlug is already registered in registered applications of cli config
		isApplicationRegistered := slices.Contains(app.Config.GetRegisteredApplications(), applicationSlug)

		if isApplicationRegistered && !appNewKeys {
			if appJSON || appGenerate {
				return out.fail(fmt.Errorf("application %s already has keys; add --new-keys to make a new key version", applicationSlug))
			}
			fmt.Printf("\nThis application: %s is already registered", applicationSlug)

			fmt.Println("\n\nDo you want to re-initialize the application? \n[1:Yes || 2:No]")
			fmt.Print("\nEnter your choice: ")

			var choice int
			fmt.Scanln(&choice)

			if choice == 2 {
				return nil
			} else if choice != 1 {
				return errors.New("invalid choice")
			}
		}
		if appJSON && !appGenerate {
			return out.fail(errors.New("--json needs --generate: the other option asks for key file paths"))
		}

		out.say("\nInitializing application...")

		var choice int
		if appGenerate {
			choice = 1
		} else {
			fmt.Println("\nChoose an option:")
			fmt.Println("1) Generate a new key pair")
			fmt.Println("2) Use your own existing key pair")
			fmt.Print("Enter your choice: ")
			fmt.Scanln(&choice)
		}

		var rsaPublicKeyPath string
		var rsaPrivateKeyPath string
		var ed25519PublicKeyPath string
		var ed25519PrivateKeyPath string

		encryptionKeyValidityPeriod = constants.EncryptionKeyValidityPeriod
		signingKeyValidityPeriod = constants.SigningKeyValidityPeriod
		if cmd.Flags().Changed("valid-days") {
			encryptionKeyValidityPeriod = appValidDays
			signingKeyValidityPeriod = appValidDays
		}

		keyLoader := keymanagementfs.NewFSKeyLoader()
		keySaver := keymanagementfs.NewFSKeySaver()
		keyConverter := keymanagementfs.NewFSKeyConverter()
		keyService := service.NewKeyService(keyLoader, keyConverter, keySaver, nil, app.Logger, app.Config)
		keyHandler := keyhandler.NewKeyHandler(keyService)

		switch choice {
		case 1:
			out.say("Generating new key pair...")
			if err := keyHandler.HandleApplicationGenerateKeyPair(applicationSlug, ulid); err != nil {
				app.Logger.Error("Error while generating key pair", zap.String("error", err.Error()))
				return out.fail(fmt.Errorf("generate key pair: %w", err))
			}
			out.say("Key pair generated and saved successfully")
		case 2:
			fmt.Println("Please provide the path to your application's public and private key files.")

			fmt.Print("RSA Public key path: ")
			fmt.Scanln(&rsaPublicKeyPath)

			fmt.Print("RSA Private key path: ")
			fmt.Scanln(&rsaPrivateKeyPath)

			fmt.Print("Ed25519 Public key path: ")
			fmt.Scanln(&ed25519PublicKeyPath)

			fmt.Print("Ed25519 Private key path: ")
			fmt.Scanln(&ed25519PrivateKeyPath)

			if err := keyHandler.HandleApplicationExistingKeyPair(applicationSlug, ulid, rsaPrivateKeyPath, rsaPublicKeyPath, ed25519PrivateKeyPath, ed25519PublicKeyPath); err != nil {
				app.Logger.Error("Error while handling existing key pair", zap.String("error", err.Error()))
				return out.fail(fmt.Errorf("load existing key pair: %w", err))
			}

			fmt.Println("Key pair loaded successfully")
		default:
			// Used to fall through and save a config with no keys.
			return out.fail(errors.New("invalid choice"))
		}

		if !isApplicationRegistered {
			app.Config.AddRegisteredApplications(applicationSlug)
		}

		app.Config.AddApplicationSlug(applicationSlug)
		app.Config.AddApplicationKeysPaths(constants.RapidBridgeData+"/application/"+applicationSlug+"/"+ulid+"/rsa_private_key.pem", constants.RapidBridgeData+"/application/"+applicationSlug+"/"+ulid+"/rsa_public_key.pem", constants.RapidBridgeData+"/application/"+applicationSlug+"/"+ulid+"/ed25519_private_key.pem", constants.RapidBridgeData+"/application/"+applicationSlug+"/"+ulid+"/ed25519_public_key.pem")
		app.Config.AddKeysValidityPeriod(encryptionKeyValidityPeriod, signingKeyValidityPeriod)

		app.Config.AddApplicationUlid(ulid)

		if err := app.Config.SaveApplicationConfigToFile(); err != nil {
			app.Logger.Error("Error while saving config", zap.String("error", err.Error()))
			return out.fail(fmt.Errorf("save config: %w", err))
		}

		app.Logger.Info("Application configuration saved successfully")

		info, err := readUploadInfo(applicationSlug, "")
		if err != nil {
			return out.fail(err)
		}
		if !out.json {
			info.print(os.Stdout)
		}
		return out.result(info)
	},
}

func init() {
	initAppCmd.Flags().StringVar(&applicationSlug, "slug", "", "App slug identifier (required)")
	initAppCmd.MarkFlagRequired("slug")

	initAppCmd.Flags().BoolVar(&appGenerate, "generate", false, "Generate a new key pair without asking")
	initAppCmd.Flags().BoolVar(&appNewKeys, "new-keys", false, "Make a new key version for an application that already has keys, without asking")
	initAppCmd.Flags().IntVar(&appValidDays, "valid-days", 0, fmt.Sprintf("Days the new keys are valid, 1 to %d (default: %d for RSA, %d for Ed25519)", MaxKeyValidityDays, constants.EncryptionKeyValidityPeriod, constants.SigningKeyValidityPeriod))
	initAppCmd.Flags().BoolVar(&appJSON, "json", false, "Print the result (key version, validity, public keys, upload links) as JSON")
}
