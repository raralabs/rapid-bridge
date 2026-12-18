package cli

import (
	"fmt"
	"rapid-bridge/constants"
	"rapid-bridge/internal/service"

	"github.com/spf13/cobra"
)

var statusJSON bool

// statusCmd prints what GET /api/v1/setup returns, read from the data folder
// directly, so it works while the service is stopped. Rapid Bridge Setup
// runs it with --json.
var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show the banks and applications set up in this bridge",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		out := output{json: statusJSON}
		report, err := service.ReadSetup(constants.RapidBridgeData)
		if err != nil {
			return out.fail(fmt.Errorf("the setup could not be read: %w", err))
		}
		if statusJSON {
			return out.result(report)
		}
		fmt.Println("Banks:")
		if len(report.Banks) == 0 {
			fmt.Println("  none")
		}
		for _, b := range report.Banks {
			keys := "has keys"
			if !b.HasKeys {
				keys = "no keys yet"
			}
			fmt.Printf("  %s  %s  (%s)\n", b.Slug, b.RapidURL, keys)
		}
		fmt.Println("Applications:")
		if len(report.Applications) == 0 {
			fmt.Println("  none")
		}
		for _, a := range report.Applications {
			until := "validity unknown"
			if a.Ed25519KeysValidUntil != nil {
				until = "valid until " + a.Ed25519KeysValidUntil.Format("2006-01-02")
			}
			fmt.Printf("  %s  key version %s, %s\n", a.Slug, a.KeyVersion, until)
		}
		return nil
	},
}

func init() {
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, "Print the setup as JSON, as GET /api/v1/setup does")
	RootCmd.AddCommand(statusCmd)
}
