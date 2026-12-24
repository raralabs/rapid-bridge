//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tailscale/walk"
	"golang.org/x/sys/windows"
)

// TestCloseIcons runs copies of this test as an icon and as the installer's
// --close-icons.
func TestCloseIcons(t *testing.T) {
	switch os.Getenv("RAPID_ICON_TEST") {
	case "icon":
		h, err := closeEvent()
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(os.Getenv("RAPID_ICON_READY"), nil, 0o600)
		if r, _ := windows.WaitForSingleObject(h, 20000); r != windows.WAIT_OBJECT_0 {
			t.Fatal("nobody closed it")
		}
		return
	case "stuck":
		if _, err := closeEvent(); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(os.Getenv("RAPID_ICON_READY"), nil, 0o600)
		time.Sleep(30 * time.Second)
		return
	case "window":
		os.WriteFile(os.Getenv("RAPID_ICON_READY"), nil, 0o600)
		time.Sleep(8 * time.Second)
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type child struct {
		*exec.Cmd
		done chan error
	}
	run := func(kind string) child {
		ready := filepath.Join(t.TempDir(), "ready")
		c := child{exec.Command(self, "-test.run", "^TestCloseIcons$"), make(chan error, 1)}
		c.Env = append(os.Environ(), "RAPID_ICON_TEST="+kind, "RAPID_ICON_READY="+ready)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { c.done <- c.Wait() }()
		for i := 0; ; i++ {
			if _, err := os.Stat(ready); err == nil {
				return c
			}
			if i == 100 {
				t.Fatal(kind, "did not start")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	icon, stuck, window := run("icon"), run("stuck"), run("window")
	if err := closeIcons(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-icon.done:
		if err != nil {
			t.Error("the icon did not end by itself:", err)
		}
	case <-time.After(time.Second): // the news of its end can come a little later
		t.Error("the icon is still there")
	}
	select {
	case <-stuck.done:
	case <-time.After(time.Second):
		t.Error("the stuck icon is still there")
	}
	if err := <-window.done; err != nil {
		t.Error("closeIcons touched a program that isn't an icon:", err)
	}
}

func TestLightTaskbarAndService(t *testing.T) {
	state, bad := serviceEnd()
	t.Log("light taskbar:", lightTaskbar(), "service:", state, "ended with an error:", bad)
	if state == "" || state != "stopped" && bad {
		t.Errorf("service = %q, %v", state, bad)
	}
}

// previewTray shows each state of the icon for a few seconds, then a
// notification, on the real taskbar. walk works only on the first thread,
// so TestMain runs it, when asked for:
//
//	set RAPID_TRAY=1 & setup.test.exe
func previewTray() int {
	if _, err := walk.InitApp(); err != nil {
		panic(err)
	}
	ni, err := walk.NewNotifyIcon()
	if err != nil {
		panic(err)
	}
	defer ni.Dispose()
	tr := &tray{sys: &winDesk{}, exe: "none", ni: ni, icons: map[string]*walk.Icon{}, wake: make(chan struct{}, 1)}
	ni.ShowingContextMenu().Attach(func() bool { return tr.menu() == nil })
	due := []viewApp{{Slug: "a", Name: "Sample & Co", Until: "3 Jan 2027", Days: 12}}
	go func() {
		for _, l := range []trayLook{lookOf("running", false, nil), lookOf("stopped", false, nil), lookOf("starting", false, nil), lookOf("stopped", true, nil), lookOf("running", false, due)} {
			walk.App().Synchronize(func() {
				tr.apply(l, lightTaskbar())
				fmt.Println(ni.ToolTip(), "dpi", ni.DPI())
			})
			time.Sleep(4 * time.Second)
		}
		walk.App().Synchronize(func() { tr.say(*keyNote(due, trayTold{})) })
		time.Sleep(12 * time.Second)
		leaveTray()
	}()
	return walk.App().Run()
}
