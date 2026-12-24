package main

import (
	"bufio"
	"net/url"
	"os"
	"strings"
)

// saveDirSetting is the user setting that holds the folder chosen for
// downloads.
const saveDirSetting = "DownloadFolder"

// directoryURL is the Rapid directory's base address (pkg/directory), set
// at build time: -ldflags "-X main.directoryURL=https://...". With it empty,
// Setup offers no Rapid clients and no list of banks.
var directoryURL = ""

// envProxy reads BRIDGE_PROXY_URL from the bridge's .env, which holds the
// password too. Only administrators may read it, so the helper does.
func envProxy(path string) *url.URL {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || strings.TrimSpace(k) != "BRIDGE_PROXY_URL" {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `'"`)
		if u, err := url.Parse(v); err == nil && u.Host != "" {
			return u
		}
	}
	return nil
}
