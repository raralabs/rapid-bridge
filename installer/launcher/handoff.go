package main

import (
	"crypto/rand"
	"fmt"
	"math/big"

	"rapid-bridge/pkg/handoff"
)

const nonceChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// newNonce ties this run of the installer to what Setup leaves for it
// (package handoff).
func newNonce() (string, error) {
	b := make([]byte, 32)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(nonceChars))))
		if err != nil {
			return "", err
		}
		b[i] = nonceChars[n.Int64()]
	}
	return string(b), nil
}

func failedText(f handoff.File, err error) string {
	return fmt.Sprintf("%s could not be saved: %v\n\nDownload it again from Start > Rapid Bridge Setup > Rapid clients….", f.Name, err)
}

func movedText(f handoff.File, wanted, path string, err error) string {
	return fmt.Sprintf("%s could not be saved in %s (%v), so it is in your Documents folder:\n\n%s", f.Name, wanted, err, path)
}
