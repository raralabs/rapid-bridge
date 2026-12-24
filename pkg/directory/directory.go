// Package directory reads the Rapid directory: the Rapid clients that Rara
// Labs offers for Rapid Bridge (programs such as Rapid Treasury) and the
// banks that use Rapid. Rapid Bridge Setup lists both, and downloads a Rapid
// client after checking its size and SHA-256.
//
// The directory is a read-only JSON API at a base URL built into Setup:
//
//	GET {base}/api/v1/rapid-clients        {"rapid_clients": [RapidClient, ...]}
//	GET {base}/api/v1/rapid-clients/{id}   RapidClient
//	GET {base}/api/v1/banks                {"banks": [Bank, ...]}
//	GET {base}/api/v1/banks/{code}         Bank
//
// An error is the HTTP status with {"error": {"code": "not_found",
// "message": "..."}}; the codes are not_found, bad_request and unavailable.
// v1 only gains fields; this package ignores fields it doesn't know.
// Rapid Links will serve the same API later.
//
// A Rapid client's kind says what Setup does with its download:
//
//	file       save it in Documents (a workbook, a PDF, a zip)
//	installer  run it: a .msi or .exe that installs the program, such as an
//	           add-on for other software. Setup checks that Rara Labs signed
//	           it before it runs (setup-app/clientinstall.go).
//
// No kind means file. A kind this package doesn't know (one added after it
// was built) is still listed, but Supported is false and Download refuses it,
// so a newer directory never breaks an older Setup.
package directory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MaxFileSize is the largest download a Rapid client may have.
const MaxFileSize = 200 << 20

// RapidClient is a program that works with Rapid Bridge.
type RapidClient struct {
	ID       string `json:"id"`        // stable, e.g. rapid-treasury
	ClientID string `json:"client_id"` // its client ID on Rapid, the same at every bank, e.g. rara-rapid-excel-treasury
	Name     string `json:"name"`      // shown, e.g. Rapid Treasury
	Summary  string `json:"summary"`   // one sentence, shown under the name
	Version  string `json:"version"`
	Released string `json:"released"` // YYYY-MM-DD
	// Kind is file or installer (see the package doc); never empty after
	// RapidClients or RapidClient.
	Kind string `json:"kind"`
	// Instructions are shown after the download, for what Setup can't do
	// itself, e.g. "In Tally, open F1: Help > TDLs & Add-ons and add the
	// file." Optional, plain text.
	Instructions string `json:"instructions,omitempty"`
	Download     File   `json:"download"`

	// Banks are the banks that offer it. nil means the directory doesn't
	// say, so it may work at any bank; empty means no bank offers it yet.
	Banks []Offer `json:"banks"`
	Logo  *Logo   `json:"logo,omitempty"`

	// Shown in Setup's list, all optional and plain text.
	Publisher    string `json:"publisher,omitempty"`    // who makes it, e.g. Rara Labs; Setup groups by it
	Description  string `json:"description,omitempty"`  // a few sentences; shown instead of Summary
	Requirements string `json:"requirements,omitempty"` // e.g. 64-bit Microsoft Excel on Windows
	InfoURL      string `json:"info_url,omitempty"`     // https:// page about it, opened from "More about it"
}

// Offer is one bank that offers a Rapid client, from Since up to and not
// including Until; either may be empty.
type Offer struct {
	Code  string `json:"code"`
	Since string `json:"since,omitempty"` // YYYY-MM-DD
	Until string `json:"until,omitempty"` // YYYY-MM-DD
}

// Logo is a square PNG picture.
type Logo struct {
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Limits on a logo.
const (
	MaxLogoSize   = 64 << 10
	MinLogoPixels = 128
	MaxLogoPixels = 512
)

// Limits on the text fields, in bytes.
const (
	MaxPublisher    = 60
	MaxDescription  = 400
	MaxRequirements = 150
)

// The kinds this package knows.
const (
	KindFile      = "file"
	KindInstaller = "installer"
)

// MaxInstructions is the longest instructions text, in bytes.
const MaxInstructions = 500

// ErrUnsupported is returned by Download for a kind Setup can't handle.
var ErrUnsupported = errors.New("this kind of Rapid client can't be set up by this version of Rapid Bridge Setup")

// Supported reports whether this version of Setup can handle the client's
// kind.
func (rc RapidClient) Supported() bool { return rc.Kind == KindFile || rc.Kind == KindInstaller }

// File is where a Rapid client's download is and what it must be.
type File struct {
	URL      string `json:"url"`       // https:// address; any host
	FileName string `json:"file_name"` // saved as, e.g. "Rapid Treasury.xlsm"
	Size     int64  `json:"size"`      // bytes
	SHA256   string `json:"sha256"`    // hex
}

// Bank is a bank that uses Rapid, as Add a bank asks for it.
type Bank struct {
	Code        string `json:"code"`          // the bank code, e.g. abcbank
	Name        string `json:"name"`          // shown, e.g. ABC Bank
	Portal      string `json:"portal"`        // the Rapid portal's host, e.g. portal.bankabc.rapidlinks.io
	RapidURL    string `json:"rapid_url"`     // the portal API, e.g. https://portal.bankabc.rapidlinks.io/api/v1
	RapidAPIURL string `json:"rapid_api_url"` // the Rapid API, e.g. https://portal.bankabc.rapidlinks.io/connect
	Logo        *Logo  `json:"logo,omitempty"`
}

// Client calls the directory at Base, e.g. https://catalog.example.com.
type Client struct {
	HTTP      *http.Client
	Base      string
	UserAgent string // e.g. RapidBridgeSetup/1.4.0 (Windows)
}

// Error is an error the directory answered with.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("the directory answered %d %s", e.Status, http.StatusText(e.Status))
}

// IsNotFound is whether err is the directory's not_found.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Code == "not_found" || e.Status == http.StatusNotFound)
}

// RapidClients lists every Rapid client offered. An entry that fails its
// check is left out, so one mistake in the directory doesn't hide the rest;
// a list with nothing valid in it is an error.
func (c *Client) RapidClients(ctx context.Context) ([]RapidClient, error) {
	var out struct {
		RapidClients []json.RawMessage `json:"rapid_clients"`
	}
	if err := c.get(ctx, "rapid-clients", &out); err != nil {
		return nil, err
	}
	list, seen := []RapidClient{}, map[string]bool{}
	var bad error
	for i, raw := range out.RapidClients {
		var rc RapidClient
		err := json.Unmarshal(raw, &rc)
		if err == nil {
			rc.defaults()
			err = rc.Check()
		}
		if err == nil && seen[rc.ID] {
			err = errors.New("listed twice")
		}
		if err != nil {
			bad = fmt.Errorf("Rapid client %d (%s): %w", i+1, rc.ID, err)
			continue
		}
		seen[rc.ID] = true
		list = append(list, rc)
	}
	if len(list) == 0 && bad != nil {
		return nil, bad
	}
	return list, nil
}

// RapidClient reads one Rapid client.
func (c *Client) RapidClient(ctx context.Context, id string) (*RapidClient, error) {
	if !idRE.MatchString(id) {
		return nil, fmt.Errorf("%q is not a Rapid client id", id)
	}
	var rc RapidClient
	if err := c.get(ctx, "rapid-clients/"+id, &rc); err != nil {
		return nil, err
	}
	rc.defaults()
	if err := rc.Check(); err != nil {
		return nil, fmt.Errorf("Rapid client %s: %w", id, err)
	}
	return &rc, nil
}

// Banks lists every bank, leaving out bad entries as RapidClients does.
func (c *Client) Banks(ctx context.Context) ([]Bank, error) {
	var out struct {
		Banks []json.RawMessage `json:"banks"`
	}
	if err := c.get(ctx, "banks", &out); err != nil {
		return nil, err
	}
	list, seen := []Bank{}, map[string]bool{}
	var bad error
	for i, raw := range out.Banks {
		var b Bank
		err := json.Unmarshal(raw, &b)
		if err == nil {
			err = b.Check()
		}
		if err == nil && seen[b.Code] {
			err = errors.New("listed twice")
		}
		if err != nil {
			bad = fmt.Errorf("bank %d (%s): %w", i+1, b.Code, err)
			continue
		}
		seen[b.Code] = true
		list = append(list, b)
	}
	if len(list) == 0 && bad != nil {
		return nil, bad
	}
	return list, nil
}

// Bank reads one bank.
func (c *Client) Bank(ctx context.Context, code string) (*Bank, error) {
	if !codeRE.MatchString(code) || strings.Contains(code, "..") {
		return nil, fmt.Errorf("%q is not a bank code", code)
	}
	var b Bank
	if err := c.get(ctx, "banks/"+url.PathEscape(code), &b); err != nil {
		return nil, err
	}
	if err := b.Check(); err != nil {
		return nil, fmt.Errorf("bank %s: %w", code, err)
	}
	return &b, nil
}

// maxReply bounds a directory reply; the lists are short.
const maxReply = 1 << 20

func (c *Client) get(ctx context.Context, path string, into any) error {
	base := strings.TrimRight(c.Base, "/")
	if base == "" {
		return errors.New("no directory address in this build")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		return err
	}
	if len(body) > maxReply {
		return errors.New("the directory's reply is too large")
	}
	if resp.StatusCode != http.StatusOK {
		e := &Error{Status: resp.StatusCode}
		var reply struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &reply) == nil {
			e.Code, e.Message = reply.Error.Code, clean(reply.Error.Message, 300)
		}
		return e
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("the directory's reply is not readable: %w", err)
	}
	return nil
}

// clean keeps a server's message to one short line of printable text.
func clean(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if len(s) > max {
		s = s[:max] + "…"
	}
	return strings.TrimSpace(s)
}

// ---------- checks ----------
//
// Everything from the directory is checked before it reaches the screen or
// the disk.

// The file types each kind may download.
var allowedExt = map[string]map[string]bool{
	KindFile:      {".xlsm": true, ".xlsx": true, ".zip": true, ".pdf": true},
	KindInstaller: {".msi": true, ".exe": true},
}

func (rc *RapidClient) defaults() {
	if rc.Kind == "" {
		rc.Kind = KindFile
	}
}

var (
	idRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	codeRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`) // as Setup accepts a bank code
	cidRE  = codeRE                                                   // a client ID on Rapid
	hostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+(:[0-9]{1,5})?$`)
	dateRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	kindRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

// Check validates a Rapid client. For a kind this package doesn't know,
// only the fields it can show are checked: its download is never used.
func (rc RapidClient) Check() error {
	if !idRE.MatchString(rc.ID) {
		return errors.New("id must be lower-case letters, digits and dashes")
	}
	if !cidRE.MatchString(rc.ClientID) || strings.Contains(rc.ClientID, "..") {
		return errors.New("client_id must be letters, digits, dots, dashes and underscores")
	}
	if err := checkName(rc.Name); err != nil {
		return err
	}
	if len(rc.Summary) > 300 || len(rc.Version) > 40 {
		return errors.New("summary or version is too long")
	}
	if rc.Released != "" && !dateRE.MatchString(rc.Released) {
		return errors.New("released must be YYYY-MM-DD")
	}
	if rc.Kind == "" {
		rc.Kind = KindFile
	}
	if !kindRE.MatchString(rc.Kind) {
		return errors.New("kind must be lower-case letters, digits and dashes")
	}
	for _, f := range []struct {
		name, v string
		max     int
	}{{"publisher", rc.Publisher, MaxPublisher}, {"description", rc.Description, MaxDescription}, {"requirements", rc.Requirements, MaxRequirements}} {
		if len(f.v) > f.max || strings.TrimSpace(f.v) != f.v || strings.IndexFunc(f.v, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			return fmt.Errorf("%s must be at most %d characters of plain text on one line", f.name, f.max)
		}
	}
	if rc.InfoURL != "" {
		if err := checkHTTPS(rc.InfoURL); err != nil {
			return fmt.Errorf("info_url %w", err)
		}
	}
	if len(rc.Instructions) > MaxInstructions || strings.IndexFunc(rc.Instructions, func(r rune) bool { return r < 0x20 && r != '\n' }) >= 0 {
		return fmt.Errorf("instructions must be at most %d characters of plain text", MaxInstructions)
	}
	for _, o := range rc.Banks {
		if !codeRE.MatchString(o.Code) || strings.Contains(o.Code, "..") {
			return fmt.Errorf("banks: %q is not a bank code", o.Code)
		}
		if (o.Since != "" && !isDate(o.Since)) || (o.Until != "" && !isDate(o.Until)) {
			return fmt.Errorf("banks: %s's dates must be YYYY-MM-DD", o.Code)
		}
	}
	exts, known := allowedExt[rc.Kind]
	if !known {
		return nil
	}
	d := rc.Download
	if err := checkHTTPS(d.URL); err != nil {
		return fmt.Errorf("download url %w", err)
	}
	if err := checkFileName(d.FileName, exts); err != nil {
		return err
	}
	if b, err := hex.DecodeString(d.SHA256); err != nil || len(b) != sha256.Size {
		return errors.New("download sha256 must be 64 hex digits")
	}
	if d.Size <= 0 || d.Size > MaxFileSize {
		return fmt.Errorf("download size must be 1 to %d bytes", MaxFileSize)
	}
	return nil
}

// Check validates a bank.
func (b Bank) Check() error {
	if !codeRE.MatchString(b.Code) || strings.Contains(b.Code, "..") {
		return errors.New("code must be letters, digits, dots, dashes and underscores")
	}
	if err := checkName(b.Name); err != nil {
		return err
	}
	if !hostRE.MatchString(b.Portal) || len(b.Portal) > 253 {
		return errors.New("portal must be a host name in lower case, like portal.bankabc.rapidlinks.io")
	}
	if err := checkHTTPS(b.RapidURL); err != nil {
		return fmt.Errorf("rapid_url %w", err)
	}
	if err := checkHTTPS(b.RapidAPIURL); err != nil {
		return fmt.Errorf("rapid_api_url %w", err)
	}
	return nil
}

func isDate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func checkName(s string) error {
	if s == "" || strings.TrimSpace(s) != s || len(s) > 60 || strings.IndexFunc(s, func(r rune) bool { return r < 0x20 }) >= 0 {
		return errors.New("name must be 1 to 60 characters")
	}
	return nil
}

func checkHTTPS(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("must be an https:// address")
	}
	return nil
}

func checkFileName(name string, exts map[string]bool) error {
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `\/:*?"<>|`) ||
		strings.HasPrefix(name, ".") || strings.TrimSpace(name) != name || len(name) > 100 {
		return errors.New("download file_name must be a plain file name")
	}
	for _, r := range name {
		if r < 0x20 {
			return errors.New("download file_name must be a plain file name")
		}
	}
	if !exts[strings.ToLower(filepath.Ext(name))] {
		return fmt.Errorf("download file_name %q has a type that isn't allowed", name)
	}
	return nil
}
