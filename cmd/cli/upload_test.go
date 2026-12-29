package cli

import (
	"strings"
	"testing"
)

// The keys are printed even when there is a link: a portal without the
// Upload Keys page needs them typed in.
func TestPrintAlwaysShowsTheKeys(t *testing.T) {
	u := uploadInfo{
		Slug: "app-one", KeyVersion: "01M9YR0Y4EQS5Z8MZ2MYVQKHW4", Fingerprint: "GWCA-PAB1-HDRV-GQKF", ValidUntil: "2027-01-31",
		RSAPublicKey: "RSA-PEM", Ed25519PublicKey: "ED-PEM",
	}
	link := "https://portal.example/dashboard/upload-keys?app=app-one"
	for _, links := range [][]uploadLink{nil, {{Bank: "bankone", URL: link}}} {
		u.UploadLinks = links
		var b strings.Builder
		u.print(&b)
		for _, want := range []string{u.Slug, u.KeyVersion, u.Fingerprint, u.ValidUntil, "RSA-PEM", "ED-PEM"} {
			if !strings.Contains(b.String(), want) {
				t.Errorf("%d links: %q is missing from:\n%s", len(links), want, b.String())
			}
		}
		if got := strings.Contains(b.String(), link); got != (len(links) > 0) {
			t.Errorf("%d links: link shown is %v", len(links), got)
		}
	}
}
