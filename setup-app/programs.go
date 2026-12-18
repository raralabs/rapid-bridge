package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rapid-bridge/pkg/directory"
)

// directoryURL is the Rapid directory's base address (pkg/directory), set
// at build time: -ldflags "-X main.directoryURL=https://...". With it empty,
// Setup offers no Rapid clients and no list of banks.
var directoryURL = ""

// DirectoryOffered is whether this build shows Rapid clients and the list
// of banks.
func (a *App) DirectoryOffered() bool {
	return directoryURL != ""
}

func (a *App) directory(timeout time.Duration) *directory.Client {
	return &directory.Client{
		HTTP:      a.internetClient(timeout),
		Base:      directoryURL,
		UserAgent: "RapidBridgeSetup/" + a.version + " (Windows)",
	}
}

// RapidClients reads the list of Rapid clients.
func (a *App) RapidClients() ([]directory.RapidClient, error) {
	if !a.DirectoryOffered() {
		return nil, errors.New("This copy of Rapid Bridge Setup has no list of Rapid clients.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := a.directory(30 * time.Second).RapidClients(ctx)
	if err != nil {
		return nil, fmt.Errorf("The list of Rapid clients could not be loaded.\n\nTechnical detail: %v", err)
	}
	return list, nil
}

// Banks reads the list of banks that use Rapid.
func (a *App) Banks() ([]directory.Bank, error) {
	if !a.DirectoryOffered() {
		return nil, errors.New("This copy of Rapid Bridge Setup has no list of banks.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return a.directory(30 * time.Second).Banks(ctx)
}

// DownloadTo downloads a Rapid client into dir, checks its size and
// SHA-256, and returns where it is.
func (a *App) DownloadTo(rc directory.RapidClient, dir string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	path, err := directory.Download(ctx, a.internetClient(10*time.Minute), rc, dir)
	if err != nil {
		return "", fmt.Errorf("%s could not be downloaded.\n\nTechnical detail: %v", rc.Name, err)
	}
	return path, nil
}

// internetClient goes through the bridge's proxy when it has one, as the
// bridge's own calls to the bank do, and otherwise through the proxy in
// HTTPS_PROXY, if any.
func (a *App) internetClient(timeout time.Duration) *http.Client {
	proxy := http.ProxyFromEnvironment
	if inst, err := a.sys.Install(); err == nil {
		if p := envProxy(filepath.Join(inst.Home, ".env")); p != nil {
			proxy = http.ProxyURL(p)
		}
	}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		Proxy:           proxy,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}}
}

// envProxy reads BRIDGE_PROXY_URL from the bridge's .env, which holds the
// password too (Setup runs as an administrator, who may read it).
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
