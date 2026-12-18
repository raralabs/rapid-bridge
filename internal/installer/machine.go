//go:build windows

// Package installer holds the steps the Windows installer (MSI) and the setup
// app run through "rapid-bridge installer ...": prepare the data folder, its
// settings and certificate, check that the service answers, and undo it all.
// This file has the plain file work; windows.go has the parts that talk to
// Windows (permissions, root store, registry, service).
package installer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"rapid-bridge/constants"
	"rapid-bridge/pkg/util"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Files the installer manages, relative to the home folder.
const (
	machineCertFile = "certs/bridge.crt"
	machineKeyFile  = "certs/bridge.key"
	machineLogFile  = "logs/bridge.log"

	// A certificate closer than this to its expiry date is replaced.
	certRenewBefore = 30 * 24 * time.Hour
	certValidFor    = 3650 * 24 * time.Hour
)

// machineSettings are the choices made in the installer.
type machineSettings struct {
	Port  int
	Proxy string // empty: connect to the bank directly
}

type machineResult struct {
	Address    string // https://127.0.0.1:<port>
	Port       int
	AccessKey  string
	CertFile   string // absolute path
	Thumbprint string
	// OldThumbprint is the certificate this run replaced, if any, so it
	// can be removed from the trusted root store.
	OldThumbprint string
	// ProxyDisplay is the proxy without its password, safe to show and to
	// store where every user can read it.
	ProxyDisplay string
}

var accessKeyPattern = regexp.MustCompile(`^[A-Za-z0-9]{32,}$`)

// configureMachineHome prepares the current folder for a bridge serving this
// machine only: core.json, an access key, an HTTPS certificate and .env.
// Existing keys, banks, the access key and a still valid certificate are
// kept, so running it again (repair, change, upgrade) changes only what the
// settings change.
func configureMachineHome(s machineSettings, now time.Time) (*machineResult, error) {
	if s.Port < 1024 || s.Port > 65535 {
		return nil, fmt.Errorf("port %d: choose a number from 1024 to 65535", s.Port)
	}
	for _, dir := range []string{constants.RapidBridgeData, filepath.Dir(machineCertFile), filepath.Dir(machineLogFile)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}

	corePath := filepath.Join(constants.RapidBridgeData, "core.json")
	if _, err := os.Stat(corePath); errors.Is(err, os.ErrNotExist) {
		if err := util.WriteFileAtomic(corePath, []byte("{\n  \"rapid_links_url\": \"\"\n}\n"), 0o644); err != nil {
			return nil, err
		}
	}

	env, err := readEnvFile(".env")
	if err != nil {
		return nil, err
	}

	accessKey := env.get("BRIDGE_ACCESS_KEY")
	if !accessKeyPattern.MatchString(accessKey) {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		accessKey = hex.EncodeToString(b)
	}

	proxy, err := resolveProxy(s.Proxy, env.get("BRIDGE_PROXY_URL"))
	if err != nil {
		return nil, err
	}

	res := &machineResult{
		Address:   fmt.Sprintf("https://127.0.0.1:%d", s.Port),
		Port:      s.Port,
		AccessKey: accessKey,
	}
	if proxy != "" {
		res.ProxyDisplay = proxyWithoutPassword(proxy)
	}

	thumb, usable := existingCert(now)
	if usable {
		res.Thumbprint = thumb
	} else {
		cert, err := generateCert(machineCertFile, machineKeyFile, []string{"localhost", "127.0.0.1", "::1"}, certValidFor)
		if err != nil {
			return nil, fmt.Errorf("certificate: %w", err)
		}
		res.Thumbprint, res.OldThumbprint = cert.Thumbprint, thumb
	}
	if res.CertFile, err = filepath.Abs(machineCertFile); err != nil {
		return nil, err
	}

	env.set("SERVER_PORT", fmt.Sprintf("127.0.0.1:%d", s.Port))
	env.set("BRIDGE_ACCESS_KEY", accessKey)
	env.set("BRIDGE_TLS_CERT_FILE", machineCertFile)
	env.set("BRIDGE_TLS_KEY_FILE", machineKeyFile)
	env.set("BRIDGE_LOG_FILE", machineLogFile)
	if proxy != "" {
		// Single quotes: the .env reader takes the value literally, so a
		// "#" or "$" in a password stays as it is.
		env.set("BRIDGE_PROXY_URL", "'"+proxy+"'")
	} else {
		env.remove("BRIDGE_PROXY_URL")
	}
	if err := util.WriteFileAtomic(".env", env.bytes(), 0o600); err != nil {
		return nil, err
	}
	return res, nil
}

// existingCert reports the thumbprint of the installer's certificate, if
// there is one, and whether it can stay: it matches its key, is for
// 127.0.0.1 and is not about to expire.
func existingCert(now time.Time) (thumbprint string, usable bool) {
	pair, err := tls.LoadX509KeyPair(machineCertFile, machineKeyFile)
	if err != nil {
		// Unusable, but still trusted from last time: report its
		// thumbprint so it can be removed from the root store.
		if pemBytes, rerr := os.ReadFile(machineCertFile); rerr == nil {
			if leaf := parseFirstCert(pemBytes); leaf != nil {
				return certThumbprint(leaf.Raw), false
			}
		}
		return "", false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return "", false
	}
	thumbprint = certThumbprint(leaf.Raw)
	if leaf.NotAfter.Before(now.Add(certRenewBefore)) || leaf.VerifyHostname("127.0.0.1") != nil {
		return thumbprint, false
	}
	return thumbprint, true
}

func parseFirstCert(pemBytes []byte) *x509.Certificate {
	for {
		var block *pem.Block
		block, pemBytes = pem.Decode(pemBytes)
		if block == nil {
			return nil
		}
		if block.Type == "CERTIFICATE" {
			if c, err := x509.ParseCertificate(block.Bytes); err == nil {
				return c
			}
		}
	}
}

func certThumbprint(der []byte) string {
	sum := sha1.Sum(der)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// resolveProxy checks the proxy chosen in the installer. The installer only
// ever sees the proxy without its password (see proxyWithoutPassword), so
// when the same proxy and user come back without a password, the password
// already in .env is kept.
func resolveProxy(chosen, current string) (string, error) {
	chosen = strings.TrimSpace(chosen)
	if chosen == "" {
		return "", nil
	}
	if !strings.Contains(chosen, "://") {
		chosen = "http://" + chosen
	}
	u, err := url.Parse(chosen)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("proxy %q: enter an address such as http://proxy.example.com:8080", proxyWithoutPassword(chosen))
	}
	switch u.Scheme {
	case "http", "https", "socks5":
	default:
		return "", fmt.Errorf("proxy %q: the address must start with http://, https:// or socks5://", proxyWithoutPassword(chosen))
	}
	if strings.ContainsAny(chosen, "'\"\\ \t\r\n") {
		return "", errors.New("the proxy address can't contain spaces, quotes or backslashes; write them as %20, %27, %22 and %5C")
	}
	if u.User != nil {
		if _, hasPassword := u.User.Password(); !hasPassword && current != "" {
			cur, err := url.Parse(current)
			if err == nil && cur.User != nil && cur.Scheme == u.Scheme && cur.Host == u.Host && cur.User.Username() == u.User.Username() {
				if _, ok := cur.User.Password(); ok {
					return current, nil
				}
			}
		}
	}
	return chosen, nil
}

func proxyWithoutPassword(proxy string) string {
	u, err := url.Parse(proxy)
	if err != nil || u.User == nil {
		if err != nil {
			return "(invalid address)"
		}
		return proxy
	}
	u.User = url.User(u.User.Username())
	return u.String()
}

// envFile edits .env line by line, keeping comments and settings the
// installer doesn't manage.
type envFile struct{ lines []string }

func readEnvFile(path string) (*envFile, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &envFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	e := &envFile{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		e.lines = append(e.lines, strings.TrimRight(sc.Text(), "\r"))
	}
	return e, sc.Err()
}

func envLineKey(line string) string {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return ""
	}
	line = strings.TrimPrefix(line, "export ")
	k, _, ok := strings.Cut(line, "=")
	if !ok {
		return ""
	}
	return strings.TrimSpace(k)
}

func (e *envFile) get(key string) string {
	for _, l := range e.lines {
		if envLineKey(l) == key {
			_, v, _ := strings.Cut(l, "=")
			v = strings.TrimSpace(v)
			if uq, err := strconv.Unquote(v); err == nil {
				return uq
			}
			return strings.Trim(v, `'`)
		}
	}
	return ""
}

func (e *envFile) set(key, value string) {
	line := key + "=" + value
	for i, l := range e.lines {
		if envLineKey(l) == key {
			e.lines[i] = line
			return
		}
	}
	e.lines = append(e.lines, line)
}

func (e *envFile) remove(key string) {
	out := e.lines[:0]
	for _, l := range e.lines {
		if envLineKey(l) != key {
			out = append(out, l)
		}
	}
	e.lines = out
}

func (e *envFile) bytes() []byte {
	return []byte(strings.Join(e.lines, "\r\n") + "\r\n")
}

// verifyBridge calls GET /api/v1/setup until the bridge answers or the time
// runs out. client must trust the bridge's certificate the way other
// programs on the machine will, i.e. through the system's root store.
func verifyBridge(ctx context.Context, client *http.Client, address, accessKey string) error {
	var last error
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, address+"/api/v1/setup", nil)
		req.Header.Set(constants.AccessKeyHeader, accessKey)
		resp, err := client.Do(req)
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			last = fmt.Errorf("%s answered %d: %s", address, resp.StatusCode, strings.TrimSpace(string(body)))
		} else {
			var certErr *tls.CertificateVerificationError
			var unknownAuth x509.UnknownAuthorityError
			if errors.As(err, &certErr) || errors.As(err, &unknownAuth) {
				// Waiting won't help if Windows doesn't trust the certificate.
				return fmt.Errorf("Windows does not trust the bridge's certificate: %w", err)
			}
			last = err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the bridge did not answer at %s: %w", address, last)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// portFromAddress returns the port of a SERVER_PORT value like 127.0.0.1:18443.
func portFromAddress(addr string) (int, error) {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(p)
}
