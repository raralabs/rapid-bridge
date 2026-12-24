//go:build windows

package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The test program plays the helper too, started without the permission
// prompt: RAPID_TEST_HELPER says how it behaves.
func TestMain(m *testing.M) {
	if os.Getenv("RAPID_TRAY") != "" {
		os.Exit(previewTray())
	}
	switch os.Getenv("RAPID_TEST_HELPER") {
	case "":
		os.Exit(m.Run())
	case "helper":
		if err := runHelper(os.Args[2], "test"); err != nil {
			io.WriteString(os.Stderr, err.Error())
			os.Exit(1)
		}
	case "installs":
		p, err := dialPipe(os.Args[2])
		if err != nil {
			os.Exit(1)
		}
		serveHelper(NewApp(&fakePC{missing: true}, "test"), p)
	case "quits":
		os.Exit(3)
	}
}

func launch(mode string, kept **exec.Cmd) func([]string) (windows.Handle, error) {
	return func(args []string) (windows.Handle, error) {
		c := exec.Command(os.Args[0], args...)
		c.Env = append(os.Environ(), "RAPID_TEST_HELPER="+mode)
		if err := c.Start(); err != nil {
			return 0, err
		}
		*kept = c
		return windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(c.Process.Pid))
	}
}

func TestHelperPipe(t *testing.T) {
	var c *exec.Cmd
	p, err := startHelper(launch("helper", &c))
	if err != nil {
		t.Fatal(err)
	}
	enc, dec := json.NewEncoder(p), json.NewDecoder(p)
	// Longer than the pipe's buffer, both ways.
	for _, op := range []string{"no-such-op", strings.Repeat("x", 200<<10)} {
		var r helperReply
		if err := enc.Encode(helperRequest{Op: op}); err != nil {
			t.Fatal(err)
		}
		if err := dec.Decode(&r); err != nil || !strings.Contains(r.Error, op) {
			t.Fatalf("reply = %.80q, %v", r.Error, err)
		}
	}
	p.Close() // the window closed
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the helper ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		c.Process.Kill()
		t.Error("the helper outlives the window")
	}
}

func TestHelperThatQuits(t *testing.T) {
	var c *exec.Cmd
	if _, err := startHelper(launch("quits", &c)); err == nil {
		t.Error("no error")
	}
	c.Wait()
}

func TestHelperFromAnotherProgram(t *testing.T) {
	// A second process that connects first isn't the one that was started.
	var c, other *exec.Cmd
	_, err := startHelper(func(args []string) (windows.Handle, error) {
		if _, err := launch("helper", &other)(args); err != nil {
			return 0, err
		}
		time.Sleep(700 * time.Millisecond)
		return launch("helper", &c)(args)
	})
	if err == nil || !strings.Contains(err.Error(), "another program") {
		t.Errorf("error = %v", err)
	}
	other.Wait()
	c.Wait()
	if err := runHelper(`\\.\pipe\somebody-else`, "test"); err == nil {
		t.Error("any pipe is accepted")
	}
}
