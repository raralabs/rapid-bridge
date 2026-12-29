package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"rapid-bridge/pkg/keyupload"
)

// The window runs as the person signed in, who can't open the bridge's
// folder. What needs an administrator goes to a helper: this program again,
// started with --helper after Windows asked for permission. The helper does
// only what is listed here.

type opArgs struct {
	Code       string `json:"code,omitempty"`
	Portal     string `json:"portal,omitempty"`
	APIURL     string `json:"api_url,omitempty"`
	ConnectURL string `json:"connect_url,omitempty"`
	Expect     string `json:"expect,omitempty"` // fingerprint of the bank keys the person was shown
	Slug       string `json:"slug,omitempty"`
	Days       int    `json:"days,omitempty"`
	Port       int    `json:"port,omitempty"`
	Proxy      string `json:"proxy,omitempty"`
	On         bool   `json:"on,omitempty"`

	MSI  *msiRequest `json:"msi,omitempty"`
	Keep bool        `json:"keep,omitempty"` // the banks and keys stay on the PC

	Client *clientInstaller `json:"client,omitempty"`
}

// opResult is what every op returns: the setup as it is afterwards, and
// Text for the ops that read something.
type opResult struct {
	Report json.RawMessage `json:"report,omitempty"`
	Text   string          `json:"text,omitempty"`
	MSI    *msiResult      `json:"msi,omitempty"`
	Exit   uint32          `json:"exit,omitempty"` // of a Rapid client's installer
}

const (
	opStatus    = "status"     // read the setup while the bridge is stopped
	opAddBank   = "add-bank"   // Code, Portal, or APIURL and ConnectURL
	opBankKeys  = "bank-keys"  // Code, Expect: get the bank's keys again
	opAddApp    = "add-app"    // Slug
	opRenew     = "renew"      // Slug, Days
	opConfigure = "configure"  // Port, Proxy
	opStartup   = "startup"    // On
	opProxy     = "proxy"      // the proxy with its password, for the window's own downloads
	opLog       = "log"        // the end of the bridge's log
	opInstall   = "install"    // MSI
	opUninstall = "uninstall"  // Keep
	opSetupLog  = "setup-log"  // Windows Installer's log of the last of those two
	opRunClient = "run-client" // Client: a Rapid client's installer
	maxLogTail  = 512 << 10
)

// runOp does one op, with administrator rights. progress is for the ones
// that take a while, and may be nil.
func runOp(a *App, op string, in opArgs, progress progressFunc) (opResult, error) {
	var out opResult
	var err error
	switch op {
	case opStatus:
	case opInstall:
		return a.installMSI(in, progress)
	case opUninstall:
		return a.uninstallMSI(in, progress)
	case opRunClient:
		if in.Client == nil {
			return out, errors.New("no installer was given")
		}
		out.Exit, err = a.sys.RunClientInstaller(*in.Client)
		return out, err
	case opSetupLog:
		if a.setupLog == "" {
			return out, errors.New("There is no log.")
		}
		out.Text, err = readLog(a.setupLog, 4<<20)
		return out, err
	case opAddBank:
		if _, err = a.AddBank(in.Portal, in.Code, in.APIURL, in.ConnectURL); errors.Is(err, errAlreadyAdded) {
			err = nil
		}
	case opBankKeys:
		err = a.FetchBankKeys(in.Code, in.Expect)
	case opAddApp:
		if _, err = a.AddApplication(in.Slug, defaultKeyDays); errors.Is(err, errAppExists) {
			err = nil
		}
	case opRenew:
		_, err = a.RenewKeys(in.Slug, in.Days)
	case opConfigure:
		err = a.Configure(in.Port, in.Proxy)
	case opStartup:
		err = a.SetStartWithWindows(in.On)
	case opProxy:
		inst, ierr := a.sys.Install()
		if ierr != nil {
			return out, ierr
		}
		if p := envProxy(filepath.Join(inst.Home, ".env")); p != nil {
			out.Text = p.String()
		}
		return out, nil
	case opLog:
		inst, ierr := a.sys.Install()
		if ierr != nil {
			return out, ierr
		}
		out.Text, err = tailFile(filepath.Join(inst.Home, "logs", "bridge.log"), maxLogTail)
		return out, err
	default:
		return out, fmt.Errorf("unknown request %q", op)
	}
	if err != nil {
		return out, err
	}
	inst, err := a.sys.Install()
	if err != nil {
		return out, err
	}
	raw, err := a.sys.RunBridge(inst.Home, "status", "--json")
	if err != nil {
		return out, errors.New(bridgeError(raw, err))
	}
	if out.Report = lastJSON(raw); !json.Valid(out.Report) {
		return out, errors.New("The bridge's answer could not be read.")
	}
	return out, nil
}

// FetchBankKeys gets the public keys of a bank that is already added from
// its portal again, replacing the ones here. expect is the fingerprint the
// person agreed to, or "" when there was nothing to compare.
func (a *App) FetchBankKeys(code, expect string) error {
	inst, err := a.sys.Install()
	if err != nil {
		return err
	}
	r, err := a.readSetup(inst.Home)
	if err != nil {
		return err
	}
	for _, b := range r.Banks {
		if b.Slug != code {
			continue
		}
		if _, err := checkURL(b.RapidURL, "The bank's address in Rapid Bridge"); err != nil {
			return err
		}
		out, err := a.sys.RunBridge(inst.Home, "init", "bank", "--slug", b.Slug, "--rapidUrl", b.RapidURL, "--rapidAPIUrl", b.RapidAPIURL, "--fetch", "--overwrite", "--json")
		if err != nil {
			detail := bridgeError(out, err)
			return fmt.Errorf("%s\n\nTechnical detail: %s", friendlyFetchError(detail, portalHost(b.RapidURL)), detail)
		}
		if expect == "" {
			return nil
		}
		if r, err = a.readSetup(inst.Home); err != nil {
			return err
		}
		for _, b := range r.Banks {
			if b.Slug == code && b.PublicKeys != nil {
				if fp, _ := keyupload.BankFingerprint(b.PublicKeys.Ed25519, b.PublicKeys.RSA); fp != expect {
					return fmt.Errorf("The bank changed its keys again just now. The fingerprint is %s. Ask the bank to confirm it.", fp)
				}
			}
		}
		return nil
	}
	return errors.New("This bank isn't in Rapid Bridge.")
}

// tailFile is the end of a text file, from the start of a line.
func tailFile(path string, max int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	cut := false
	if fi, err := f.Stat(); err == nil && fi.Size() > max {
		f.Seek(-max, io.SeekEnd)
		cut = true
	}
	b, err := io.ReadAll(io.LimitReader(f, max))
	s := string(b)
	if i := strings.IndexByte(s, '\n'); cut && i >= 0 {
		s = s[i+1:]
	}
	return s, err
}

// helperRequest and helperReply are one line of JSON each on the pipe
// between the window and the helper.
type helperRequest struct {
	Op   string `json:"op"`
	Args opArgs `json:"args"`
}

type helperReply struct {
	Result opResult `json:"result"`
	Error  string   `json:"error,omitempty"`
	// Progress comes any number of times before the answer. The window
	// answers each with a helperAck, so the two still take turns on the
	// pipe, and says there whether to go on.
	Progress *helperProgress `json:"progress,omitempty"`
}

type helperProgress struct {
	Pct    int    `json:"pct"`
	Action string `json:"action"`
}

type helperAck struct {
	Go bool `json:"go"`
}

func askHelper(enc *json.Encoder, dec *json.Decoder, q helperRequest, progress progressFunc) (helperReply, error) {
	if err := enc.Encode(q); err != nil {
		return helperReply{}, err
	}
	for {
		var r helperReply
		if err := dec.Decode(&r); err != nil || r.Progress == nil {
			return r, err
		}
		if err := enc.Encode(helperAck{Go: progress == nil || progress(r.Progress.Pct, r.Progress.Action)}); err != nil {
			return r, err
		}
	}
}

// serveHelper answers requests until the window goes away.
func serveHelper(a *App, rw io.ReadWriter) error {
	dec, enc := json.NewDecoder(rw), json.NewEncoder(rw)
	for {
		var q helperRequest
		if err := dec.Decode(&q); err != nil {
			return err
		}
		var r helperReply
		gone := false
		res, err := runOp(a, q.Op, q.Args, func(pct int, action string) bool {
			var ack helperAck
			// Without its window, an install is undone.
			if gone || enc.Encode(helperReply{Progress: &helperProgress{pct, action}}) != nil || dec.Decode(&ack) != nil {
				gone = true
				return false
			}
			return ack.Go
		})
		if err != nil {
			r.Error = err.Error()
		} else {
			r.Result = res
		}
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
}
