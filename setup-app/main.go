// The Rapid Bridge window: starts and stops the bridge installed on this
// PC, adds banks and applications to it and makes their keys. It is also
// the installer's window, and uninstalls. It runs the bridge's own commands
// (rapid-bridge.exe init bank / init app / installer configure / status).
//
// The window runs as the person signed in. Changes are made by a helper,
// this program again with administrator rights (ops.go).
//
//	RapidBridgeSetup.exe                       the window
//	RapidBridgeSetup.exe --settings            the window, on Settings
//	RapidBridgeSetup.exe --helper PIPE         the helper; started by the window
//	RapidBridgeSetup.exe --install MSI [--sha256 SUM] [--prop NAME=value ...] [--log FILE]
//	                     [--portal P] [--bank B] [--app A]
//	                                           the installer's window (the .exe runs this
//	                                           copy of it): installs the MSI, then the
//	                                           bank, an application and its keys
//	RapidBridgeSetup.exe --wizard [--portal P] [--bank B] [--app A]
//	                                           those steps alone, after the .msi's own
//	                                           screens
//	RapidBridgeSetup.exe --uninstall           asks what to remove, then uninstalls.
//	                     [--choice all|keep] [--files APP,...] [--wait PID]
//	                                           as the window's own temporary copy: at once
//	RapidBridgeSetup.exe --add-bank [--portal P] [--bank B]
//	                                           opens Add banks with this bank picked or
//	                                           filled in; Done closes the window
//	RapidBridgeSetup.exe --first-bank --portal P --bank B --app A
//	                                           no window: the installer's first-bank step
//	RapidBridgeSetup.exe --upload APP          opens Upload keys for APP; Done closes
//	                                           the window, back to the program that opened it
//	RapidBridgeSetup.exe --renew APP           opens Renew keys for APP, then Upload keys;
//	                                           Cancel or Done closes the window
//	RapidBridgeSetup.exe --start               the window, starting the bridge: Home
//	                                           says why when it can't
//	RapidBridgeSetup.exe --tray                the icon near the clock (tray.go)
//	RapidBridgeSetup.exe --close-icons         no window: the MSI closes everyone's icon
//	RapidBridgeSetup.exe --show-icons          before it changes files, and shows it again
//	                                           afterwards
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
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
	upload    string // application whose Upload keys page to open
	renew     string // application whose Renew keys page to open

	helper  string // the pipe of the window that started this helper
	install string
	props   map[string]string // --prop NAME=value
	log     string            // MSI log file
	sha256  string            // of that MSI

	settings  bool
	start     bool // open on Home and start the bridge
	uninstall bool
	choice    string // all or keep: chosen already, so start at once
	files     string // applications whose files go to the Recycle Bin, with commas
	wait      uint   // the process that must end first

	tray       bool
	closeIcons bool
	showIcons  bool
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
	fs.StringVar(&o.upload, "upload", "", "")
	fs.StringVar(&o.renew, "renew", "", "")
	fs.StringVar(&o.helper, "helper", "", "")
	fs.StringVar(&o.install, "install", "", "")
	fs.StringVar(&o.log, "log", "", "")
	fs.StringVar(&o.sha256, "sha256", "", "")
	fs.BoolVar(&o.settings, "settings", false, "")
	fs.BoolVar(&o.start, "start", false, "")
	fs.BoolVar(&o.tray, "tray", false, "")
	fs.BoolVar(&o.closeIcons, "close-icons", false, "")
	fs.BoolVar(&o.showIcons, "show-icons", false, "")
	fs.BoolVar(&o.uninstall, "uninstall", false, "")
	fs.StringVar(&o.choice, "choice", "", "")
	fs.StringVar(&o.files, "files", "", "")
	fs.UintVar(&o.wait, "wait", 0, "")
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
	if (len(o.props) > 0 || o.log != "" || o.sha256 != "") && o.install == "" {
		return o, errors.New("--prop, --log and --sha256 need --install")
	}
	if (o.choice != "" || o.files != "") && !o.uninstall || o.choice != "" && o.choice != "all" && o.choice != "keep" {
		return o, errors.New("--choice is all or keep, and goes with --uninstall as --files does")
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
	switch {
	case opts.helper != "":
		if err := runHelper(opts.helper, version); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case opts.tray:
		os.Exit(runTray(version))
	case opts.closeIcons, opts.showIcons:
		do := showIcons
		if opts.closeIcons {
			do = closeIcons
		}
		if err := do(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	default:
		os.Exit(runDesk(opts, version))
	}
}
