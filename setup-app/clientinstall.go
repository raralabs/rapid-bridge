package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rapid-bridge/pkg/directory"
)

// A Rapid client of kind installer: Setup downloads it, checks it against
// the directory (size and SHA-256), checks that Rara Labs signed it, and
// runs it with administrator rights.
//
// The window checks the signature so it can say what is wrong. The helper
// checks both again, on a copy in a folder only administrators can write
// to, and runs that copy: the download is in the person's own folder, where
// their other programs could change it.

// installerSigner is the organisation in the certificate that signs our
// installers, exactly as the certificate has it.
var installerSigner = "Rara Labs"

// allowUnsignedInstallers lets an installer with no signature at all run
// after the person is warned and agrees, until Rara Labs has a certificate.
// A broken signature, or another signer, is refused either way. Set it to
// false once our installers are signed.
var allowUnsignedInstallers = true

type signature struct {
	Signed bool   // it carries one, good or not
	Signer string // the organisation, when Windows trusts the signature
}

var errUnsigned = errors.New("This installer isn't signed, so Rapid Bridge can't tell who made it. It was not run.")

// checkSignature is whether an installer may run. err is why Windows
// doesn't trust its signature. unsignedOK is whether the person agreed to
// run it unsigned.
func checkSignature(sig signature, err error, unsignedOK bool) error {
	switch {
	case err != nil:
		return fmt.Errorf("Windows doesn't trust this installer's signature. It was not run.\n\nTechnical detail: %v", err)
	case !sig.Signed:
		if unsignedOK && allowUnsignedInstallers {
			return nil
		}
		return errUnsigned
	case sig.Signer != installerSigner:
		return fmt.Errorf("This installer isn't from Rara Labs. It was not run.\n\nTechnical detail: signed by %q", sig.Signer)
	}
	return nil
}

type clientInstaller struct {
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Unsigned bool   `json:"unsigned,omitempty"` // the person agreed to run it unsigned
}

// The exit codes that say how it went, the same as Windows Installer's.
// Any other is a failure.
const (
	clientDone      = 0
	clientCancelled = 1602
	clientReboot    = 3010
)

// pendingInstaller is a checked download that waits for the person to agree
// to run it unsigned.
type pendingInstaller struct{ slug, sha, path string }

// installerOutcome is installClient's answer: the state afterwards, or Ask
// when the person has to agree first.
type installerOutcome struct {
	Ask       bool       `json:"ask,omitempty"`
	Cancelled bool       `json:"cancelled,omitempty"`
	Reboot    bool       `json:"reboot,omitempty"`
	State     *viewState `json:"state,omitempty"`
}

func ranSetting(slug string) string { return "Installed-" + slug }

func (d *desk) installClient(slug string, agreed bool) (any, error) {
	d.mu.Lock()
	c, p := d.cat.client(slug), d.pending
	d.pending = nil
	d.mu.Unlock()
	if c == nil || c.Kind != directory.KindInstaller {
		d.deletePending(p)
		return nil, errors.New("This application has no installer.")
	}
	if p != nil && (!agreed || p.slug != slug || p.sha != c.Download.SHA256) {
		d.deletePending(p)
		p = nil
	}
	if p == nil {
		path, err := d.fetchInstaller(c)
		if err != nil {
			return nil, err
		}
		p = &pendingInstaller{slug, c.Download.SHA256, path}
	}
	sig, err := d.sys.Signature(p.path)
	if err := checkSignature(sig, err, agreed); err != nil {
		if errors.Is(err, errUnsigned) && allowUnsignedInstallers {
			d.mu.Lock()
			d.pending = p
			d.mu.Unlock()
			return installerOutcome{Ask: true}, nil
		}
		d.deletePending(p)
		return nil, err
	}
	defer d.deletePending(p)
	res, err := d.sys.Elevated(opRunClient, opArgs{Client: &clientInstaller{Path: p.path, SHA256: p.sha, Unsigned: agreed}}, nil)
	if err != nil {
		return nil, err
	}
	var out installerOutcome
	switch res.Exit {
	case clientDone, clientReboot:
		out.Reboot = res.Exit == clientReboot
		if err := d.sys.SetUserSetting(ranSetting(slug), c.Version); err != nil {
			return nil, err
		}
	case clientCancelled:
		out.Cancelled = true
	default:
		return nil, fmt.Errorf("%s was not set up. Its installer said what went wrong.\n\nTechnical detail: exit code %d", c.Name, res.Exit)
	}
	v := d.state()
	out.State = &v
	return out, nil
}

// fetchInstaller downloads the installer to a new folder of the window's
// own and checks its size and SHA-256.
func (d *desk) fetchInstaller(c *directory.RapidClient) (string, error) {
	if err := d.needProxyPassword(true); err != nil {
		return "", err
	}
	root := filepath.Join(d.sys.DataDir(), "installers")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(root, "")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	path, err := directory.Download(ctx, d.client(10*time.Minute), *c, dir)
	if err != nil {
		os.Remove(dir)
		return "", fmt.Errorf("%s could not be downloaded.\n\nTechnical detail: %v", c.Name, err)
	}
	return path, nil
}

func (d *desk) deletePending(p *pendingInstaller) {
	if p != nil && strings.HasPrefix(p.path, filepath.Join(d.sys.DataDir(), "installers")) {
		os.Remove(p.path)
		os.Remove(filepath.Dir(p.path))
	}
}

// dropPending deletes the download after the person said no.
func (d *desk) dropPending() {
	d.mu.Lock()
	p := d.pending
	d.pending = nil
	d.mu.Unlock()
	d.deletePending(p)
}
