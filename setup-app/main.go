// Rapid Bridge Setup: adds banks and applications to the bridge installed
// on this PC and makes their keys. It runs the bridge's own commands
// (rapid-bridge.exe init bank / init app / installer configure / status).
//
//	RapidBridgeSetup.exe                       the window
//	RapidBridgeSetup.exe --install MSI [--prop NAME=value ...] [--log FILE]
//	                     [--handoff N --documents DIR] [--portal P] [--bank B] [--app A]
//	                                           the installer's window (the .exe runs this
//	                                           copy of Setup from inside it): installs or
//	                                           updates Rapid Bridge from MSI with a
//	                                           progress bar, then, after a new install,
//	                                           the wizard. Exits with the MSI's result
//	RapidBridgeSetup.exe --wizard [--portal P] [--bank B] [--app A] [--handoff N --documents DIR]
//	                                           the first-run wizard: programs, bank, keys,
//	                                           downloads, summary. With --handoff the
//	                                           downloads wait for the installer, which
//	                                           saves them into DIR as the person signed in
//	RapidBridgeSetup.exe --add-bank [--portal P] [--bank B] [--app A]
//	                                           opens Add a bank, filled in
//	RapidBridgeSetup.exe --first-bank --portal P --bank B --app A
//	                                           no window: the installer's first-bank step
//	RapidBridgeSetup.exe --upload APP          opens Upload keys for APP; Finish closes
//	                                           Setup, back to the program that opened it
//	RapidBridgeSetup.exe --renew APP           opens Renew keys for APP, then Upload keys;
//	                                           Cancel or Finish closes Setup, as --upload
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"rapid-bridge/pkg/handoff"
)

// installProps are the MSI properties --prop may set; the window shows
// them as its settings.
var installProps = []string{"PORT", "PROXY_URL", "START_WITH_WINDOWS"}

// version is set at build time: -ldflags "-X main.version=1.2.0".
var version = "dev"

type options struct {
	addBank   bool
	firstBank bool
	wizard    bool
	portal    string
	bank      string
	app       string
	handoff   string // the installer's nonce: it saves the downloads (App.Handoff)
	documents string // the Documents folder the installer saves them into
	upload    string // application whose Upload keys page to open
	renew     string // application whose Renew keys page to open

	install string            // the MSI to install (the installer's window)
	props   map[string]string // --prop NAME=value
	log     string            // MSI log file
}

func parseArgs(args []string) (options, error) {
	o := options{props: map[string]string{}}
	fs := flag.NewFlagSet("RapidBridgeSetup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.addBank, "add-bank", false, "")
	fs.BoolVar(&o.firstBank, "first-bank", false, "")
	fs.StringVar(&o.portal, "portal", "", "")
	fs.StringVar(&o.bank, "bank", "", "")
	fs.StringVar(&o.app, "app", "", "")
	fs.BoolVar(&o.wizard, "wizard", false, "")
	fs.StringVar(&o.handoff, "handoff", "", "")
	fs.StringVar(&o.upload, "upload", "", "")
	fs.StringVar(&o.renew, "renew", "", "")
	fs.StringVar(&o.documents, "documents", "", "")
	fs.StringVar(&o.install, "install", "", "")
	fs.StringVar(&o.log, "log", "", "")
	fs.Func("prop", "", func(v string) error {
		k, val, ok := strings.Cut(v, "=")
		k = strings.ToUpper(strings.TrimSpace(k))
		for _, name := range installProps {
			if ok && k == name {
				o.props[k] = val
				return nil
			}
		}
		return fmt.Errorf("--prop takes one of %s, as NAME=value", strings.Join(installProps, ", "))
	})
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.upload != "" && o.renew != "" {
		return o, errors.New("--upload and --renew can't be used together")
	}
	if o.firstBank && (o.portal == "" || o.bank == "" || o.app == "") {
		return o, errors.New("--first-bank needs --portal, --bank and --app")
	}
	if o.handoff != "" && (!(o.wizard || o.install != "") || !handoff.NonceRE.MatchString(o.handoff) || o.documents == "") {
		return o, errors.New("--handoff needs --wizard or --install, --documents and a nonce of 16 to 64 letters and digits")
	}
	if (len(o.props) > 0 || o.log != "") && o.install == "" {
		return o, errors.New("--prop and --log need --install")
	}
	return o, nil
}

func main() {
	opts, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if opts.firstBank {
		if err := NewApp(newSystem(), version).FirstBank(opts.portal, opts.bank, opts.app); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(runGUI(NewApp(newSystem(), version), opts))
}
