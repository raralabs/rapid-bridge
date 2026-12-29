package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"rapid-bridge/constants"
	"rapid-bridge/pkg/keyupload"
	"rapid-bridge/pkg/util"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// uploadInfo is what a user needs to upload an application's public keys in
// a bank's portal. "init app --json" and "keys show --json" print it.
type uploadInfo struct {
	Slug                  string    `json:"slug"`
	KeyVersion            string    `json:"key_version"`
	RSAKeysValidUntil     time.Time `json:"rsa_keys_valid_until"`
	Ed25519KeysValidUntil time.Time `json:"ed25519_keys_valid_until"`
	RSAPublicKey          string    `json:"rsa_public_key"`
	Ed25519PublicKey      string    `json:"ed25519_public_key"`
	// ValidUntil is the expiry date the bank gets, YYYY-MM-DD (UTC).
	ValidUntil  string `json:"valid_until"`
	Fingerprint string `json:"fingerprint"`
	// UploadLinks has one link per bank set up in this bridge. Each opens
	// that bank's Upload Keys page with the keys filled in.
	UploadLinks []uploadLink `json:"upload_links"`
}

type uploadLink struct {
	Bank string `json:"bank"`
	URL  string `json:"url"`
}

// readUploadInfo reads the newest keys of an application, with an upload
// link for every bank set up here, or only for bank when it is given.
func readUploadInfo(slug, bank string) (*uploadInfo, error) {
	var a struct {
		KeyVersion            string    `json:"key_version"`
		RSAKeysValidUntil     time.Time `json:"rsa_keys_valid_until"`
		Ed25519KeysValidUntil time.Time `json:"ed25519_keys_valid_until"`
	}
	data, err := os.ReadFile(filepath.Join(constants.RapidBridgeData, constants.Application, slug, slug+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("application %s has no keys here; run: rapid-bridge init app --slug %s", slug, slug)
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, fmt.Errorf("application %s: %w", slug, err)
	}
	if !util.ValidSlug(a.KeyVersion) {
		return nil, fmt.Errorf("application %s has no key version recorded", slug)
	}
	rsaPEM, err := os.ReadFile(util.GetRSAPublicKeyPath(slug, a.KeyVersion))
	if err != nil {
		return nil, err
	}
	edPEM, err := os.ReadFile(util.GetEd25519PublicKeyPath(slug, a.KeyVersion))
	if err != nil {
		return nil, err
	}
	info := &uploadInfo{
		Slug: slug, KeyVersion: a.KeyVersion,
		RSAKeysValidUntil: a.RSAKeysValidUntil, Ed25519KeysValidUntil: a.Ed25519KeysValidUntil,
		RSAPublicKey: string(rsaPEM), Ed25519PublicKey: string(edPEM),
		UploadLinks: []uploadLink{},
	}
	// The bank gets one date for both keys: the earlier one.
	until := a.RSAKeysValidUntil
	if a.Ed25519KeysValidUntil.Before(until) {
		until = a.Ed25519KeysValidUntil
	}
	k := keyupload.Keys{
		Slug: slug, KeyVersion: a.KeyVersion,
		Ed25519PEM: info.Ed25519PublicKey, RSAPEM: info.RSAPublicKey, Until: until,
	}
	info.ValidUntil = keyupload.Day(k)
	if info.Fingerprint, err = keyupload.Fingerprint(k); err != nil {
		return nil, fmt.Errorf("application %s: %w", slug, err)
	}

	banks := setUpBanks()
	if bank != "" {
		if !slices.Contains(banks, bank) {
			return nil, fmt.Errorf("bank %s is not set up here; add it with: rapid-bridge init bank --slug %s", bank, bank)
		}
		banks = []string{bank}
	}
	for _, b := range banks {
		k.PortalBase = keyupload.PortalBase(bankRapidURL(b))
		if link, err := keyupload.Link(k); err == nil {
			info.UploadLinks = append(info.UploadLinks, uploadLink{Bank: b, URL: link})
		}
	}
	return info, nil
}

// setUpBanks are the banks added with "init bank", in the order they were
// added.
func setUpBanks() []string {
	var core struct {
		RegisteredBanks []string `json:"registered_banks"`
	}
	data, err := os.ReadFile(filepath.Join(constants.RapidBridgeData, "core.json"))
	if err != nil || json.Unmarshal(data, &core) != nil {
		return nil
	}
	var banks []string
	for _, b := range core.RegisteredBanks {
		if util.ValidSlug(b) && !slices.Contains(banks, b) {
			banks = append(banks, b)
		}
	}
	return banks
}

// bankRapidURL is the --rapidUrl given to "init bank", or "" if the bank is
// not set up here.
func bankRapidURL(bank string) string {
	if !util.ValidSlug(bank) {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(constants.RapidBridgeData, constants.Bank, bank, bank+".json"))
	if err != nil {
		return ""
	}
	var b struct {
		RapidURL string `json:"bank_rapid_url"`
	}
	if json.Unmarshal(data, &b) != nil {
		return ""
	}
	return b.RapidURL
}

// print tells a person how to upload the keys. The keys are always there:
// not every bank's portal has the page the links open yet.
func (u *uploadInfo) print(w io.Writer) {
	fmt.Fprintf(w, "\nUpload the public keys of %s in the portal of each bank it will call.\n", u.Slug)
	if len(u.UploadLinks) == 0 {
		fmt.Fprintf(w, "\nNo bank is set up here yet, so there is no upload link. Add one with \"rapid-bridge init bank\", then run:\n  rapid-bridge keys show --slug %s\nor enter the keys below by hand.\n", u.Slug)
	} else {
		fmt.Fprintln(w, "\nOpen the link for the bank, log in if asked, and check that the portal shows the same fingerprint:")
		for _, l := range u.UploadLinks {
			fmt.Fprintf(w, "\n  %s:\n  %s\n", l.Bank, l.URL)
		}
		fmt.Fprintln(w, "\nIf the portal says the page doesn't exist, open the application there, choose Upload Keys and enter these by hand:")
	}
	fmt.Fprintf(w, "\n  Fingerprint:  %s\n  Key version:  %s\n  Valid until:  %s\n", u.Fingerprint, u.KeyVersion, u.ValidUntil)
	fmt.Fprintf(w, "\nED25519 public key:\n%s\nRSA public key:\n%s\n", strings.TrimSpace(u.Ed25519PublicKey), strings.TrimSpace(u.RSAPublicKey))
}

var keysShowSlug, keysShowBank string
var keysShowJSON bool

var keysCmd = &cobra.Command{
	Use:   "keys",
	Short: "Show an application's public keys",
}

var keysShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Show the upload links and fingerprint for an application's newest keys",
	Long: `Show the upload links and fingerprint for an application's newest keys, as
"init app" does after making them: one link per bank set up here, or only
the --bank one.

  rapid-bridge keys show --slug my-app
  rapid-bridge keys show --slug my-app --bank bankAbc --json`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if !util.ValidSlug(keysShowSlug) {
			return fmt.Errorf("--slug %q is not valid: use letters, digits, '.', '_' and '-' only", keysShowSlug)
		}
		if keysShowBank != "" && !util.ValidSlug(keysShowBank) {
			return fmt.Errorf("--bank %q is not valid: use letters, digits, '.', '_' and '-' only", keysShowBank)
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		out := output{json: keysShowJSON}
		info, err := readUploadInfo(keysShowSlug, keysShowBank)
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
	keysShowCmd.Flags().StringVar(&keysShowSlug, "slug", "", "Application slug")
	keysShowCmd.Flags().StringVar(&keysShowBank, "bank", "", "Show the link for this bank only (default: every bank set up here)")
	keysShowCmd.Flags().BoolVar(&keysShowJSON, "json", false, "Print the result as JSON")
	_ = keysShowCmd.MarkFlagRequired("slug")
	keysCmd.AddCommand(keysShowCmd)
	RootCmd.AddCommand(keysCmd)
}
