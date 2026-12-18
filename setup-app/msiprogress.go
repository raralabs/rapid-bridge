package main

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The installer's window runs the MSI itself (msi_windows.go), with no
// screens of its own, and follows its messages here: Windows Installer
// sends progress as "1: 2 2: 25 3: 0 4: 0" and the like. This follows
// "Parsing Windows Installer Messages" in Microsoft's documentation.

// Message types (INSTALLMESSAGE_*), in the top byte of the type.
const (
	msiFatalExit    = 0x00000000
	msiError        = 0x01000000
	msiWarning      = 0x02000000
	msiFilesInUse   = 0x05000000
	msiActionStart  = 0x08000000
	msiActionData   = 0x09000000
	msiProgress     = 0x0A000000
	msiRMFilesInUse = 0x19000000
)

// msiProgressState is the progress bar's state.
type msiProgressState struct {
	total, done   int
	forward       bool
	script        bool // writing the install script: no progress to show yet
	perActionData int  // ticks per ActionData message; 0: none
	action        string
}

var fieldRE = regexp.MustCompile(`(\d+):\s*(-?\d+)`)

func msiFields(s string) map[int]int {
	f := map[int]int{}
	for _, m := range fieldRE.FindAllStringSubmatch(s, -1) {
		k, _ := strconv.Atoi(m[1])
		v, _ := strconv.Atoi(m[2])
		f[k] = v
	}
	return f
}

// message follows one message; it reports whether what is shown changed.
func (p *msiProgressState) message(kind uint32, text string) bool {
	switch kind {
	case msiProgress:
		f := msiFields(text)
		switch f[1] {
		case 0: // reset: f[2] ticks in all
			p.total, p.forward, p.script, p.perActionData = f[2], f[3] == 0, f[4] == 1, 0
			p.done = 0
			if !p.forward {
				p.done = p.total
			}
		case 1: // ticks for each ActionData message of this action
			p.perActionData = 0
			if f[3] == 1 {
				p.perActionData = f[2]
			}
			return false
		case 2: // moved by f[2] ticks
			p.move(f[2])
		case 3: // f[2] more ticks to go
			p.total += f[2]
		}
		return true
	case msiActionData:
		if p.perActionData == 0 {
			return false
		}
		p.move(p.perActionData)
		return true
	case msiActionStart:
		if a := actionText(text); a != "" && a != p.action {
			p.action = a
			return true
		}
	}
	return false
}

func (p *msiProgressState) move(ticks int) {
	if p.total == 0 {
		return
	}
	if p.forward {
		p.done += ticks
	} else {
		p.done -= ticks
	}
}

// percent is how far the install is, 0 to 100; -1 while there is nothing to
// measure (the script is being written), when the bar should just move.
func (p *msiProgressState) percent() int {
	if p.script || p.total <= 0 {
		return -1
	}
	n := p.done * 100 / p.total
	switch {
	case n < 0:
		return 0
	case n > 100:
		return 100
	}
	return n
}

// actionText is the description in an ActionStart message,
// "Action 12:34:56: InstallFiles. Copying new files", or "" when it has
// none.
func actionText(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	_, desc, ok := strings.Cut(s, ". ")
	if !ok {
		return ""
	}
	desc = strings.TrimSpace(strings.TrimSuffix(desc, "."))
	if desc == "" {
		return ""
	}
	return desc
}

// msiCommandLine is the properties for MsiInstallProduct, in a fixed order.
func msiCommandLine(props map[string]string) string {
	names := make([]string, 0, len(props))
	for k := range props {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, k := range names {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(k + `="` + strings.ReplaceAll(props[k], `"`, `""`) + `"`)
	}
	return b.String()
}

// compareVersions compares versions such as 1.4.0 and 1.10.0 part by part;
// a part that isn't a number counts as 0.
func compareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
	}
	return 0
}
