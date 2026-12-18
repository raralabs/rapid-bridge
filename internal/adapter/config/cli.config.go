package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"rapid-bridge/constants"
	"rapid-bridge/domain/port"
	"rapid-bridge/pkg/util"
	"time"

	"github.com/spf13/viper"
)

type CLIConfig struct {
	RapidLinks         RapidLinks                 `mapstructure:",squash"`
	ApplicationDetails port.CLIApplicationDetails `json:"application"`
	BankDetails        BankDetails                `json:"bank"`

	RegisteredApplications []string `mapstructure:"registered_applications"`
	RegisteredBanks        []string `mapstructure:"registered_banks"`
}

type FlatCLIConfig struct {
	RapidLinksURL          string   `json:"rapid_links_url"`
	RegisteredApplications []string `json:"registered_applications"`
	RegisteredBanks        []string `json:"registered_banks"`
}

type FileConfigAdapter struct {
	CLIConfig
}

func (f *FileConfigAdapter) GetRegisteredBanks() []string {
	return f.CLIConfig.RegisteredBanks
}

func (f *FileConfigAdapter) GetRegisteredApplications() []string {
	return f.CLIConfig.RegisteredApplications
}

func (f *FileConfigAdapter) GetApplicationDetails(applicationSlug string) *port.CLIApplicationDetails {
	return &f.CLIConfig.ApplicationDetails
}

func (f *FileConfigAdapter) AddApplicationSlug(applicationSlug string) {
	f.CLIConfig.ApplicationDetails.Slug = applicationSlug
}

func (f *FileConfigAdapter) AddApplicationUlid(ulid string) {
	f.CLIConfig.ApplicationDetails.KeyVersion = ulid
}

func (f *FileConfigAdapter) AddApplicationKeysPaths(rsaPrivateKeyPath string, rsaPublicKeyPath string, ed25519PrivateKeyPath string, ed25519PublicKeyPath string) {
	f.CLIConfig.ApplicationDetails.RSAPrivateKeyPath = rsaPrivateKeyPath
	f.CLIConfig.ApplicationDetails.RSAPublicKeyPath = rsaPublicKeyPath
	f.CLIConfig.ApplicationDetails.Ed25519PrivateKeyPath = ed25519PrivateKeyPath
	f.CLIConfig.ApplicationDetails.Ed25519PublicKeyPath = ed25519PublicKeyPath
}

func (f *FileConfigAdapter) AddRegisteredApplications(applicationSlug string) {
	f.CLIConfig.RegisteredApplications = append(f.CLIConfig.RegisteredApplications, applicationSlug)
}

func (f *FileConfigAdapter) AddKeysValidityPeriod(encryptionKeyValidityPeriod, signingKeyValidityPeriod int) {
	f.CLIConfig.ApplicationDetails.RSAKeysValidUntil = time.Now().AddDate(0, 0, encryptionKeyValidityPeriod)
	f.CLIConfig.ApplicationDetails.Ed25519KeysValidUntil = time.Now().AddDate(0, 0, signingKeyValidityPeriod)
}

func (f *FileConfigAdapter) AddBankSlug(bankSlug string) {
	f.CLIConfig.BankDetails.Slug = bankSlug
}

func (f *FileConfigAdapter) AddBankRapidUrl(rapidUrl string) {
	f.CLIConfig.BankDetails.BankRapidUrl = rapidUrl
}

func (f *FileConfigAdapter) AddBankRapidAPIUrl(rapidAPIUrl string) {
	f.CLIConfig.BankDetails.BankRapidAPIUrl = rapidAPIUrl
}

func (f *FileConfigAdapter) AddRegisteredBanks(bankSlug string) {
	f.CLIConfig.RegisteredBanks = append(f.CLIConfig.RegisteredBanks, bankSlug)
}

func (f *FileConfigAdapter) AddBankKeysPaths(rsaPublicKeyPath string, ed25519PublicKeyPath string) {
	f.CLIConfig.BankDetails.RSAPublicKeyPath = rsaPublicKeyPath
	f.CLIConfig.BankDetails.Ed25519PublicKeyPath = ed25519PublicKeyPath
}

func (f *FileConfigAdapter) SaveApplicationConfigToFile() error {
	applicationSlug := f.CLIConfig.ApplicationDetails.Slug

	folderPath := filepath.Join(constants.RapidBridgeData, constants.Application, applicationSlug)
	filePath := filepath.Join(folderPath, applicationSlug+".json")

	// create folder
	if err := os.MkdirAll(folderPath, 0755); err != nil {
		fmt.Fprintln(os.Stderr, "Error creating directory:", err)
		return err
	}

	// write to file
	dataToWrite, err := json.Marshal(f.CLIConfig.ApplicationDetails)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error marshalling data", err)
		return err
	}
	if err := util.WriteFileAtomic(filePath, dataToWrite, 0644); err != nil {
		fmt.Fprintln(os.Stderr, "Error writing to file", err)
		return err
	}

	return f.SaveConfigToFile()
}

func (f *FileConfigAdapter) SaveBankConfigToFile() error {

	bankSlug := f.CLIConfig.BankDetails.Slug

	folderPath := filepath.Join(constants.RapidBridgeData, constants.Bank, bankSlug)
	filePath := filepath.Join(folderPath, bankSlug+".json")

	// create folder
	if err := os.MkdirAll(folderPath, 0755); err != nil {
		fmt.Fprintln(os.Stderr, "Error creating directory:", err)
		return err
	}

	// write to file
	dataToWrite, err := json.Marshal(f.CLIConfig.BankDetails)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error marshalling data", err)
		return err
	}
	if err := util.WriteFileAtomic(filePath, dataToWrite, 0644); err != nil {
		fmt.Fprintln(os.Stderr, "Error writing to file", err)
		return err
	}

	return f.SaveConfigToFile()
}

func (f *FileConfigAdapter) SaveConfigToFile() error {

	var flatCliConfig FlatCLIConfig

	flatCliConfig.RapidLinksURL = f.CLIConfig.RapidLinks.Url
	flatCliConfig.RegisteredApplications = f.CLIConfig.RegisteredApplications
	flatCliConfig.RegisteredBanks = f.CLIConfig.RegisteredBanks

	data, err := json.MarshalIndent(flatCliConfig, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}
	if err := util.WriteFileAtomic(constants.RapidBridgeData+"/core.json", data, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}
	return nil
}

func LoadCLIConfig() (port.CLIConfig, error) {

	var cliConfig CLIConfig

	v := viper.New()

	v.SetConfigName("core")
	v.SetConfigType("json")
	v.AddConfigPath(constants.RapidBridgeData)

	if err := v.ReadInConfig(); err != nil {
		panic(fmt.Errorf("fatal error reading config file: %w", err))
	}

	if err := v.Unmarshal(&cliConfig); err != nil {
		panic(fmt.Errorf("unable to decode into struct: %w", err))
	}

	return &FileConfigAdapter{CLIConfig: cliConfig}, nil
}

func LoadApplicationSpecificConfig(applicationSlug string) port.ApplicationDetails {
	configPath := filepath.Join(constants.RapidBridgeData, constants.Application, applicationSlug, applicationSlug+".json")

	configData, err := os.ReadFile(configPath)
	if err != nil {
		panic(fmt.Errorf("fatal error reading config file: %w", err))
	}

	var applicationDetails port.ApplicationDetails
	if err := json.Unmarshal(configData, &applicationDetails); err != nil {
		panic(fmt.Errorf("unable to decode into struct: %w", err))
	}

	return applicationDetails
}

// ReadBankSpecificConfig reads a bank's config. It fails, rather than
// panicking, when the bank is not set up in this bridge.
func ReadBankSpecificConfig(bankSlug string) (port.BankDetails, error) {
	var bankDetails port.BankDetails
	configPath := filepath.Join(constants.RapidBridgeData, constants.Bank, bankSlug, bankSlug+".json")

	configData, err := os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		return bankDetails, fmt.Errorf("bank %s is not set up in this bridge", bankSlug)
	}
	if err != nil {
		return bankDetails, fmt.Errorf("bank %s: %w", bankSlug, err)
	}
	if err := json.Unmarshal(configData, &bankDetails); err != nil {
		return bankDetails, fmt.Errorf("bank %s: %w", bankSlug, err)
	}
	return bankDetails, nil
}
