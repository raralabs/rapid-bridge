package main

import "fmt"

// The installer's window (--install): Setup installs or updates Rapid
// Bridge itself, then goes on to the wizard after a new install. These are
// its pages before the wizard.

type installMode int

const (
	installNew    installMode = iota
	installUpdate             // an older version is installed
	installSame               // this version is installed
	installNewer              // a newer version is installed
)

type installView struct {
	Mode     installMode
	Old, New string // installed version, this installer's version
	Msg      string
	MsgColor colorKind

	// installing
	Action  string
	Stopped bool // Cancel was clicked

	// after
	Problem string // Windows Installer's error, when it failed
	Log     string
	Reboot  bool
}

const startHint = "Otherwise it runs only when someone starts it: from a program that uses it, or here in Rapid Bridge Setup."

func installWelcomePageSpec(v installView) pageSpec {
	switch v.Mode {
	case installSame:
		return pageSpec{
			Heading: "Rapid Bridge is installed",
			Sub:     "There is nothing to install.",
			Body: []block{
				row(0, wrap("inst.text", fmt.Sprintf("Rapid Bridge %s is already installed on this PC. Open Rapid Bridge Setup to add a bank or a program.", v.New), colorText)),
			},
			FootRight: []item{button("inst.open", "Open Rapid Bridge Setup"), button("inst.close", "Close")},
		}
	case installNewer:
		return pageSpec{
			Heading: "A newer Rapid Bridge is installed",
			Sub:     "There is nothing to install.",
			Body: []block{
				row(0, wrap("inst.text", fmt.Sprintf("Rapid Bridge %s is installed on this PC, which is newer than this installer's %s. Open Rapid Bridge Setup from the Start menu to add a bank or a program.", v.Old, v.New), colorText)),
			},
			FootRight: []item{button("inst.close", "Close")},
		}
	}
	heading, text, action := "Install Rapid Bridge",
		fmt.Sprintf("Setup installs Rapid Bridge %s. Then you choose the programs that will use it and add your bank.", v.New),
		"Install"
	if v.Mode == installUpdate {
		heading, text, action = "Update Rapid Bridge",
			fmt.Sprintf("Rapid Bridge %s is installed on this PC. Setup updates it to %s. Its banks, keys and settings stay as they are.", v.Old, v.New),
			"Update"
	}
	return pageSpec{
		Heading: heading,
		Sub:     "Rapid Bridge connects programs on this PC to your bank's Rapid API.",
		Body: []block{
			row(0, wrap("inst.text", text, colorText)),
			row(16, item{ID: "inst.start", Kind: kCheck, Text: "Start Rapid Bridge when Windows starts"}),
			{Indent: 20, Gap: 2, Left: []item{wrap("inst.startHint", startHint, colorGrey)}},
			row(14, wrap("inst.msg", v.Msg, v.MsgColor)),
		},
		FootLeft:  []item{button("inst.advanced", "Advanced…")},
		FootRight: []item{button("inst.go", action), button("inst.cancel", "Cancel")},
	}
}

func installingPageSpec(v installView) pageSpec {
	heading := "Installing Rapid Bridge"
	if v.Mode == installUpdate {
		heading = "Updating Rapid Bridge"
	}
	action := v.Action
	if action == "" {
		action = "Getting ready…"
	}
	cancel := button("inst.stop", "Cancel")
	if v.Stopped {
		action = "Cancelling and putting things back as they were…"
	}
	return pageSpec{
		Heading: heading,
		Sub:     "This takes a minute or two.",
		Body: []block{
			row(0, wrap("inst.action", action, colorText)),
			row(10, item{ID: "inst.progress", Kind: kProgress}),
		},
		FootRight: []item{cancel},
	}
}

// installEndPageSpec is the last page when there is no wizard: after an
// update, a failure or Cancel.
func installEndPageSpec(v installView, code uint32) pageSpec {
	reboot := ""
	if v.Reboot {
		reboot = "Restart Windows to finish."
	}
	switch {
	case code == 0 || code == exitReboot:
		return pageSpec{
			Heading: "Rapid Bridge is updated",
			Sub:     "Programs on this PC use it as before.",
			Body: []block{
				row(0, wrap("inst.text", fmt.Sprintf("Rapid Bridge %s is installed. Its banks, keys and settings are as they were.", v.New), colorText)),
				row(10, wrap("inst.reboot", reboot, colorWarn)),
			},
			FootRight: []item{button("inst.open", "Open Rapid Bridge Setup"), button("inst.close", "Finish")},
		}
	case code == exitCancelled:
		return pageSpec{
			Heading: "Cancelled",
			Sub:     "Rapid Bridge was not " + installVerb(v.Mode) + ".",
			Body: []block{
				row(0, wrap("inst.text", "Nothing on this PC was changed. Run the installer again when you're ready.", colorText)),
			},
			FootRight: []item{button("inst.close", "Close")},
		}
	}
	problem := v.Problem
	if problem == "" {
		problem = fmt.Sprintf("Windows Installer stopped with error %d.", code)
	}
	body := []block{
		row(0, wrap("inst.problem", problem, colorBad)),
		row(10, wrap("inst.text", "Nothing on this PC was changed. If you send the installer's log to your IT team or to Rara Labs, they can see what went wrong.", colorText)),
		row(10, wrap("inst.log", "Log: "+v.Log, colorGrey)),
	}
	doing := "installing"
	if v.Mode == installUpdate {
		doing = "updating"
	}
	return pageSpec{
		Heading:   "Rapid Bridge was not " + installVerb(v.Mode),
		Sub:       "Something went wrong while " + doing + " it.",
		Body:      body,
		FootLeft:  []item{button("inst.openLog", "Open the log")},
		FootRight: []item{button("inst.close", "Close")},
	}
}

func installVerb(m installMode) string {
	if m == installUpdate {
		return "updated"
	}
	return "installed"
}

func installAdvancedSpec(passwordHint, msg string, msgColor colorKind) dialogSpec {
	body := append(connectionBlocks(passwordHint), row(10, wrap("adv.msg", msg, msgColor)))
	return dialogSpec{
		Title: "Advanced", Width: 520, Body: body,
		FootRight: []item{button("adv.ok", "OK"), button("adv.cancel", "Cancel")},
	}
}

// Windows Installer's results the window acts on.
const (
	exitCancelled = 1602
	exitReboot    = 3010
)
