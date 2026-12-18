package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"rapid-bridge/pkg/keyupload"
)

// This file has no Windows calls: it turns what the bridge reports into what
// the window shows. ui_windows.go and system_windows.go do the Windows part.

// setupReport is GET /api/v1/setup from the bridge.
type setupReport struct {
	Banks []struct {
		Slug        string `json:"slug"`
		RapidURL    string `json:"rapid_url"`
		RapidAPIURL string `json:"rapid_api_url"`
		HasKeys     bool   `json:"has_keys"`
	} `json:"banks"`
	Applications []struct {
		Slug                  string     `json:"slug"`
		KeyVersion            string     `json:"key_version"`
		RSAKeysValidUntil     *time.Time `json:"rsa_keys_valid_until"`
		Ed25519KeysValidUntil *time.Time `json:"ed25519_keys_valid_until"`
		KeyVersions           []string   `json:"key_versions"`
	} `json:"applications"`
}

// Status is what the main window shows.
type Status struct {
	Bridge Bridge
	Banks  []Bank
	// Apps are the applications with keys on this PC. An application
	// doesn't belong to a bank: its keys can be uploaded to any of them.
	Apps []Application
	// Problem is set when the setup can't be read; Banks is then empty.
	Problem string
}

type Bridge struct {
	Installed bool
	State     string // running, stopped, starting, stopping, missing
	Address   string
	Port      string
	Proxy     string // without its password
	Home      string
	LastError string
	Version   string
	// StartWithWindows: see install.
	StartWithWindows bool
}

type Bank struct {
	Slug        string
	Portal      string // host, for sentences
	PortalBase  string // scheme://host, for links
	RapidURL    string
	RapidAPIURL string
	HasKeys     bool
}

type Application struct {
	Slug       string
	KeyVersion string
	ValidUntil string    // YYYY-MM-DD local, the earlier of the two keys
	Until      time.Time // the same moment; zero if unknown
	DaysLeft   int
}

// Keys are what the user uploads to a bank's portal. Bank, Portal and
// PortalBase are the bank chosen on the Upload keys page; empty until then.
type Keys struct {
	Bank       string
	Portal     string // host
	PortalBase string // scheme://host
	Slug       string
	KeyVersion string
	Ed25519    string // PEM
	RSA        string // PEM
	ValidUntil string // YYYY-MM-DD local
	Until      time.Time
}

// renewWithin is when the list starts asking for new keys.
const renewWithin = 30

// defaultKeyDays is how long new keys last unless Advanced says otherwise.
const defaultKeyDays = 365

func buildStatus(r *setupReport, now time.Time) ([]Bank, []Application) {
	banks := []Bank{}
	for _, b := range r.Banks {
		banks = append(banks, Bank{
			Slug: b.Slug, Portal: portalHost(b.RapidURL), PortalBase: portalBase(b.RapidURL),
			RapidURL: b.RapidURL, RapidAPIURL: b.RapidAPIURL, HasKeys: b.HasKeys,
		})
	}
	apps := []Application{}
	for _, a := range r.Applications {
		app := Application{Slug: a.Slug, KeyVersion: a.KeyVersion}
		var until *time.Time
		for _, t := range []*time.Time{a.RSAKeysValidUntil, a.Ed25519KeysValidUntil} {
			if t != nil && (until == nil || t.Before(*until)) {
				until = t
			}
		}
		if until != nil {
			local := until.In(now.Location())
			app.Until = *until
			app.ValidUntil = local.Format(time.DateOnly)
			app.DaysLeft = daysBetween(now, local)
		}
		apps = append(apps, app)
	}
	sortBanks(banks)
	sortApps(apps)
	return banks, apps
}

// Status levels for the list.
const (
	levelOK = iota
	levelWarn
	levelBad
)

// appStatus is the Status column for an application.
func appStatus(a Application) (string, int) {
	switch {
	case a.ValidUntil == "":
		return "Validity unknown", levelWarn
	case a.DaysLeft < 0:
		return "Expired: renew", levelBad
	case a.DaysLeft == 0:
		return "Expires today: renew", levelBad
	case a.DaysLeft <= renewWithin:
		return fmt.Sprintf("Expires in %s: renew", plural(a.DaysLeft, "day")), levelWarn
	}
	return "Valid", levelOK
}

func daysBetween(now, until time.Time) int {
	a := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(until.Year(), until.Month(), until.Day(), 0, 0, 0, 0, time.UTC)
	return int(b.Sub(a).Hours() / 24)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func portalHost(rapidURL string) string {
	u, err := url.Parse(rapidURL)
	if err != nil || u.Host == "" {
		return rapidURL
	}
	return u.Host
}

// portalBase is scheme://host of the bank's portal, where its web pages are.
func portalBase(rapidURL string) string { return keyupload.PortalBase(rapidURL) }

var slugPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// validSlug matches the bridge's own rule (pkg/util/slug.go).
func validSlug(s string) bool {
	return slugPattern.MatchString(s) && !strings.Contains(s, "..")
}

// portalURLs turns what the user typed as the portal address into the two
// URLs the bridge needs. Most banks use /api/v1 and /connect on the portal
// host; Advanced on the Add bank page overrides them.
func portalURLs(portal string) (rapidURL, apiURL string, err error) {
	portal = strings.TrimSpace(portal)
	if portal == "" {
		return "", "", errors.New("Enter the portal address, for example portal.bankabc.rapidlinks.io.")
	}
	if !strings.Contains(portal, "://") {
		portal = "https://" + portal
	}
	u, err := url.Parse(portal)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", "", errors.New("That is not a web address. Enter it like portal.bankabc.rapidlinks.io.")
	}
	base := u.Scheme + "://" + u.Host
	return base + "/api/v1", base + "/connect", nil
}

func checkURL(s, what string) (string, error) {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("%s must be a full address starting with https://.", what)
	}
	return strings.TrimRight(s, "/"), nil
}

// bridgeError is {"error": "..."} printed by the bridge's --json commands.
func bridgeError(stdout []byte, runErr error) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(lastJSON(stdout), &e) == nil && e.Error != "" {
		return e.Error
	}
	if runErr != nil {
		return runErr.Error()
	}
	return "unknown error"
}

// lastJSON returns the JSON object at the end of the output; the bridge may
// log lines before it.
func lastJSON(out []byte) []byte {
	s := strings.TrimSpace(string(out))
	if i := strings.Index(s, "{"); i >= 0 {
		return []byte(s[i:])
	}
	return []byte(s)
}

// friendlyFetchError explains why the bank's keys could not be fetched.
func friendlyFetchError(detail, host string) string {
	d := strings.ToLower(detail)
	switch {
	case strings.Contains(d, "no such host"), strings.Contains(d, "i/o timeout"), strings.Contains(d, "connection refused"),
		strings.Contains(d, "deadline exceeded"), strings.Contains(d, "network is unreachable"), strings.Contains(d, "proxyconnect"),
		strings.Contains(d, "actively refused"), strings.Contains(d, "did not properly respond"):
		return fmt.Sprintf("The portal at %s didn't answer. Check the address. If your company uses a proxy, set it in Advanced…", host)
	case strings.Contains(d, "x509"), strings.Contains(d, "certificate"):
		return fmt.Sprintf("%s's certificate is not trusted on this PC. If your network inspects HTTPS traffic, ask your IT team to allow this address.", host)
	case strings.Contains(d, "http 404"):
		return fmt.Sprintf("%s answered, but has no Rapid keys at that address. Check the portal address with the bank.", host)
	case strings.Contains(d, "http 4"), strings.Contains(d, "http 5"), strings.Contains(d, "without public keys"), strings.Contains(d, "invalid character"):
		return fmt.Sprintf("%s answered, but not with the bank's keys. Check the portal address with the bank.", host)
	}
	return fmt.Sprintf("The bank's keys could not be fetched from %s.", host)
}

func keysText(k Keys) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Rapid keys for application %s at %s\r\n", k.Slug, k.Bank)
	fmt.Fprintf(&b, "Upload them in %s: open the business, then the application, then Keys, then Upload Keys.\r\n\r\n", k.Portal)
	fmt.Fprintf(&b, "Key version\r\n%s\r\n\r\n", k.KeyVersion)
	fmt.Fprintf(&b, "ED25519 public key\r\n%s\r\n\r\n", strings.ReplaceAll(strings.TrimSpace(k.Ed25519), "\n", "\r\n"))
	fmt.Fprintf(&b, "RSA public key\r\n%s\r\n\r\n", strings.ReplaceAll(strings.TrimSpace(k.RSA), "\n", "\r\n"))
	fmt.Fprintf(&b, "Valid until\r\n%s\r\n", uploadDate(k))
	return b.String()
}

func sortBanks(banks []Bank) {
	sort.SliceStable(banks, func(i, j int) bool { return strings.ToLower(banks[i].Slug) < strings.ToLower(banks[j].Slug) })
}

func sortApps(apps []Application) {
	sort.SliceStable(apps, func(i, j int) bool { return strings.ToLower(apps[i].Slug) < strings.ToLower(apps[j].Slug) })
}

// The upload link and the fingerprint come from the bridge's keyupload
// package, which the CLI uses too, so both show the same.

// forUpload converts Keys for keyupload. When the exact expiry is not known,
// the date shown in the list stands in for it.
func forUpload(k Keys) keyupload.Keys {
	until := k.Until
	if until.IsZero() {
		if d, err := time.Parse(time.DateOnly, k.ValidUntil); err == nil {
			until = d
		}
	}
	return keyupload.Keys{PortalBase: k.PortalBase, Slug: k.Slug, KeyVersion: k.KeyVersion,
		Ed25519PEM: k.Ed25519, RSAPEM: k.RSA, Until: until}
}

func fingerprint(k Keys) (string, error) { return keyupload.Fingerprint(forUpload(k)) }
func uploadLink(k Keys) (string, error)  { return keyupload.Link(forUpload(k)) }
func uploadDate(k Keys) string           { return keyupload.Day(forUpload(k)) }

// ---- Advanced: port and proxy ----

// proxyFields are the proxy as the Advanced window shows it.
type proxyFields struct {
	Host     string
	Port     string
	User     string
	Password string // only ever typed; the bridge keeps the saved one
}

// splitProxy reads the saved proxy (without its password) into fields.
func splitProxy(proxy string) proxyFields {
	proxy = strings.TrimSpace(proxy)
	if proxy == "" {
		return proxyFields{}
	}
	if !strings.Contains(proxy, "://") {
		proxy = "http://" + proxy
	}
	u, err := url.Parse(proxy)
	if err != nil {
		return proxyFields{}
	}
	f := proxyFields{Host: u.Hostname(), Port: u.Port()}
	if u.Scheme == "https" || u.Scheme == "socks5" {
		f.Host = u.Scheme + "://" + f.Host
	}
	if u.User != nil {
		f.User = u.User.Username()
	}
	return f
}

// proxyURL builds the --proxy value from the fields. A user name without a
// password keeps the password the bridge already has for that user.
func proxyURL(f proxyFields) (string, error) {
	host := strings.TrimSpace(f.Host)
	scheme := "http"
	if i := strings.Index(host, "://"); i >= 0 {
		scheme = strings.ToLower(host[:i])
		host = host[i+3:]
	}
	host = strings.TrimRight(host, "/")
	if scheme != "http" && scheme != "https" && scheme != "socks5" {
		return "", errors.New("The proxy address must start with http://, https:// or socks5://, or with none of them.")
	}
	if host == "" || strings.ContainsAny(host, " \t/\\@'\"") {
		return "", errors.New("Enter the proxy server's name, for example proxy.example.com.")
	}
	port := strings.TrimSpace(f.Port)
	if h, p, err := net.SplitHostPort(host); err == nil && port == "" {
		host, port = h, p
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("Enter the proxy's port, a number such as 8080.")
	}
	u := url.URL{Scheme: scheme, Host: net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(n))}
	user := strings.TrimSpace(f.User)
	switch {
	case user != "" && f.Password != "":
		u.User = url.UserPassword(user, f.Password)
	case user != "":
		u.User = url.User(user)
	case f.Password != "":
		return "", errors.New("Enter the proxy user name too.")
	}
	s := u.String()
	// The bridge refuses quotes, spaces and backslashes even when escaped by
	// hand; url.URL escapes them, so this only guards against surprises.
	if strings.ContainsAny(s, "'\"\\ \t") {
		return "", errors.New("The proxy address can't contain spaces, quotes or backslashes.")
	}
	return s, nil
}

// parsePort checks the port typed for programs on this PC.
func parsePort(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1024 || n > 65535 {
		return 0, errors.New("Enter a port from 1024 to 65535.")
	}
	return n, nil
}
