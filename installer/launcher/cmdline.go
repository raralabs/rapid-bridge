package main

import (
	"errors"
	"fmt"
	"strings"

	"rapid-bridge/pkg/handoff"
)

const usage = `Usage:
  RapidBridge-<version>-x64.exe                     install in the installer's window
  RapidBridge-<version>-x64.exe /quiet [NAME=value ...] [/log FILE]
                                                    install with no screens
  RapidBridge-<version>-x64.exe /extract FOLDER     write the .msi into FOLDER

NAME is one of PORT, PROXY_URL, START_WITH_WINDOWS, PORTAL, BANK, APP.
PORTAL, BANK and APP together add the first bank and application on a
silent install; in the window, they fill in its bank and program pages.`

// properties are the MSI properties the installer accepts (Package.wxs).
var properties = []string{"PORT", "PROXY_URL", "START_WITH_WINDOWS", "PORTAL", "BANK", "APP"}

// errUsage is an argument the installer doesn't know; it exits with 87,
// Windows' "the parameter is incorrect".
var errUsage = errors.New("usage")

type plan struct {
	help    bool
	extract string // folder to write the .msi into; nothing is installed
	quiet   bool
	log     string
	props   [][2]string // in the order given
	// elevated is the nonce given with /elevated: this is the part of the
	// installer that runs with administrator rights, started by the part
	// that runs as the signed-in user (main_windows.go). documents is that
	// person's Documents folder.
	elevated, documents string
}

// parseArgs reads the installer's arguments. Switches start with / or -
// and are not case-sensitive.
func parseArgs(args []string) (plan, error) {
	var p plan
	bad := func(format string, a ...any) (plan, error) {
		return plan{}, fmt.Errorf("%w: "+format, append([]any{errUsage}, a...)...)
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "" {
			continue
		}
		if a[0] == '/' || a[0] == '-' {
			name := strings.ToLower(strings.TrimLeft(a, "/-"))
			switch name {
			case "?", "h", "help":
				p.help = true
			case "quiet", "q", "qn", "silent", "s":
				p.quiet = true
			case "elevated":
				if i+1 >= len(args) || !handoff.NonceRE.MatchString(args[i+1]) {
					return bad("%s needs a nonce", a)
				}
				i++
				p.elevated = args[i]
			case "documents":
				if i+1 >= len(args) || args[i+1] == "" {
					return bad("%s needs a folder", a)
				}
				i++
				p.documents = args[i]
			case "log", "l", "extract", "x":
				if i+1 >= len(args) || args[i+1] == "" {
					return bad("%s needs a file or folder after it", a)
				}
				i++
				if name[0] == 'l' {
					p.log = args[i]
				} else {
					p.extract = args[i]
				}
			default:
				return bad("unknown switch %s", a)
			}
			continue
		}
		k, v, ok := strings.Cut(a, "=")
		if !ok {
			return bad("unexpected %q", a)
		}
		k = strings.ToUpper(strings.TrimSpace(k))
		known := false
		for _, n := range properties {
			known = known || n == k
		}
		if !known {
			return bad("unknown setting %s", k)
		}
		p.props = append(p.props, [2]string{k, v})
	}
	if p.extract != "" && (p.quiet || p.log != "" || len(p.props) > 0 || p.elevated != "") {
		return bad("/extract only writes the .msi; use it on its own")
	}
	if (p.elevated == "") != (p.documents == "") {
		return bad("/elevated and /documents go together")
	}
	return p, nil
}

// askedQuiet is whether any argument asks for no screens, even when the
// others don't make sense: the installer then shows no message either.
func askedQuiet(args []string) bool {
	for _, a := range args {
		switch strings.ToLower(strings.TrimLeft(a, "/-")) {
		case "quiet", "q", "qn", "silent", "s":
			return a != "" && (a[0] == '/' || a[0] == '-')
		}
	}
	return false
}

// msiexecLine is the msiexec command line for a silent install.
func msiexecLine(msiexec, msi string, p plan) string {
	var b strings.Builder
	b.WriteString(quote(msiexec) + " /i " + quote(msi))
	if p.quiet {
		b.WriteString(" /qn")
	}
	if p.log != "" {
		b.WriteString(" /l*v " + quote(p.log))
	}
	for _, kv := range p.props {
		b.WriteString(" " + kv[0] + "=" + quote(kv[1]))
	}
	return b.String()
}

// prop is the value of an MSI property given on the command line, or "".
func (p plan) prop(name string) string {
	v := ""
	for _, kv := range p.props {
		if kv[0] == name {
			v = kv[1]
		}
	}
	return v
}

// setupArgs are Rapid Bridge Setup's arguments for the installer's window:
// the MSI, the settings from the command line and, when the first part of
// the installer saves the programs, its nonce and Documents folder.
func setupArgs(p plan, msi, nonce, docs string) []string {
	args := []string{"--install", msi}
	for _, kv := range p.props {
		switch kv[0] {
		case "PORT", "PROXY_URL", "START_WITH_WINDOWS":
			args = append(args, "--prop", kv[0]+"="+kv[1])
		}
	}
	if p.log != "" {
		args = append(args, "--log", p.log)
	}
	for _, kv := range [][2]string{{"--portal", "PORTAL"}, {"--bank", "BANK"}, {"--app", "APP"}} {
		if v := strings.TrimSpace(p.prop(kv[1])); v != "" {
			args = append(args, kv[0], v)
		}
	}
	if nonce != "" {
		args = append(args, "--handoff", nonce, "--documents", docs)
	}
	return args
}

// quote wraps a value as msiexec reads it: in double quotes, with any
// double quote inside doubled.
func quote(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
