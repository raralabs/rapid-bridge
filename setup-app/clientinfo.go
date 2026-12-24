package main

import (
	"fmt"
	"strings"
)

// sizeText is a download's size, e.g. "160 KB" or "2.4 MB".
func sizeText(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// infoURLOK is whether u may be handed to Windows to open: the directory
// checked it is https://; this also keeps it to one quoted argument.
func infoURLOK(u string) bool {
	return strings.HasPrefix(u, "https://") && !strings.ContainsAny(u, "\"\r\n\t ")
}
