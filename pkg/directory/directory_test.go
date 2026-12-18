package directory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func serve(t *testing.T, routes map[string]string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Errorf("Accept = %q", got)
		}
		body, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error": {"code": "not_found", "message": "No such thing."}}`)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return &Client{HTTP: srv.Client(), Base: srv.URL + "/", UserAgent: "test"}
}

const goodClient = `{"id": "rapid-treasury", "client_id": "rara-rapid-excel-treasury", "name": "Rapid Treasury", "summary": "s", "version": "1.4.0",
  "released": "2026-12-15", "extra": 1, "download": {"url": "https://x.example/f.xlsm",
  "file_name": "Rapid Treasury.xlsm", "size": 10, "sha256": "` + "0000000000000000000000000000000000000000000000000000000000000000" + `"}}`

const goodBank = `{"code": "abcbank", "name": "ABC Bank", "portal": "portal.bankabc.rapidlinks.io",
  "rapid_url": "https://portal.bankabc.rapidlinks.io/api/v1", "rapid_api_url": "https://portal.bankabc.rapidlinks.io/connect"}`

func TestLists(t *testing.T) {
	c := serve(t, map[string]string{
		"/api/v1/rapid-clients":                `{"rapid_clients": [` + goodClient + `]}`,
		"/api/v1/rapid-clients/rapid-treasury": goodClient,
		"/api/v1/banks":                        `{"banks": [` + goodBank + `]}`,
		"/api/v1/banks/abcbank":                goodBank,
	})
	ctx := context.Background()
	list, err := c.RapidClients(ctx)
	if err != nil || len(list) != 1 || list[0].Download.FileName != "Rapid Treasury.xlsm" || list[0].Kind != KindFile || !list[0].Supported() {
		t.Fatalf("RapidClients = %+v, %v", list, err)
	}
	if rc, err := c.RapidClient(ctx, "rapid-treasury"); err != nil || rc.Version != "1.4.0" || rc.ClientID != "rara-rapid-excel-treasury" {
		t.Fatalf("RapidClient = %+v, %v", rc, err)
	}
	banks, err := c.Banks(ctx)
	if err != nil || len(banks) != 1 || banks[0].RapidAPIURL != "https://portal.bankabc.rapidlinks.io/connect" {
		t.Fatalf("Banks = %+v, %v", banks, err)
	}
	if b, err := c.Bank(ctx, "abcbank"); err != nil || b.Name != "ABC Bank" {
		t.Fatalf("Bank = %+v, %v", b, err)
	}
	_, err = c.Bank(ctx, "nobank")
	if !IsNotFound(err) || err.Error() != "No such thing." {
		t.Fatalf("missing bank: %v", err)
	}
	if _, err := c.RapidClient(ctx, "../banks"); err == nil {
		t.Fatal("a path in the id was sent")
	}
}

func TestDetails(t *testing.T) {
	entry := strings.Replace(goodClient, `"name"`, `"publisher": "Rara Labs", "description": "Two sentences. Here.", "requirements": "64-bit Excel", "info_url": "https://rapidlinks.io/treasury", "name"`, 1)
	c := serve(t, map[string]string{"/api/v1/rapid-clients": `{"rapid_clients": [` + entry + `]}`})
	list, err := c.RapidClients(context.Background())
	if err != nil || list[0].Publisher != "Rara Labs" || list[0].Requirements != "64-bit Excel" || list[0].InfoURL == "" {
		t.Fatalf("RapidClients = %+v, %v", list, err)
	}
}

func TestBadEntriesRefused(t *testing.T) {
	cases := map[string]string{
		"http download":           strings.Replace(goodClient, "https://x.example", "http://x.example", 1),
		"exe":                     strings.Replace(goodClient, "Rapid Treasury.xlsm", "setup.exe", 1),
		"bad kind":                strings.Replace(goodClient, `"name"`, `"kind": "Add On", "name"`, 1),
		"workbook installer":      strings.Replace(goodClient, `"name"`, `"kind": "installer", "name"`, 1),
		"long instructions":       strings.Replace(goodClient, `"name"`, `"instructions": "`+strings.Repeat("x", MaxInstructions+1)+`", "name"`, 1),
		"control in instructions": strings.Replace(goodClient, `"name"`, `"instructions": "a\u0007b", "name"`, 1),
		"path in name":            strings.Replace(goodClient, "Rapid Treasury.xlsm", `..\\evil.xlsm`, 1),
		"short sha":               strings.Replace(goodClient, `"0000000000`, `"00`, 1),
		"listed twice":            goodClient + "," + goodClient,
		"too large":               strings.Replace(goodClient, `"size": 10`, `"size": 999999999999`, 1),
		"bad id":                  strings.Replace(goodClient, `"rapid-treasury"`, `"Rapid Treasury"`, 1),
		"no client_id":            strings.Replace(goodClient, `"client_id": "rara-rapid-excel-treasury", `, ``, 1),
		"bad client_id":           strings.Replace(goodClient, `"rara-rapid-excel-treasury"`, `"rapid excel/client"`, 1),
		"control in name":         strings.Replace(goodClient, `"Rapid Treasury", "summary"`, `"Rapid\u0007", "summary"`, 1),
		"long description":        strings.Replace(goodClient, `"name"`, `"description": "`+strings.Repeat("x", MaxDescription+1)+`", "name"`, 1),
		"newline in publisher":    strings.Replace(goodClient, `"name"`, `"publisher": "Rara\nLabs", "name"`, 1),
		"http info_url":           strings.Replace(goodClient, `"name"`, `"info_url": "http://rapidlinks.io/treasury", "name"`, 1),
	}
	for name, entry := range cases {
		c := serve(t, map[string]string{"/api/v1/rapid-clients": `{"rapid_clients": [` + entry + `]}`})
		if _, err := c.RapidClients(context.Background()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	banks := map[string]string{
		"scheme in portal": strings.Replace(goodBank, `"portal": "portal`, `"portal": "https://portal`, 1),
		"http rapid_url":   strings.Replace(goodBank, `"rapid_url": "https`, `"rapid_url": "http`, 1),
		"bad code":         strings.Replace(goodBank, `"abcbank"`, `"abc/bank"`, 1),
	}
	for name, entry := range banks {
		c := serve(t, map[string]string{"/api/v1/banks": `{"banks": [` + entry + `]}`})
		if _, err := c.Banks(context.Background()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDownload(t *testing.T) {
	data := []byte("workbook bytes")
	sum := sha256.Sum256(data)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
	defer srv.Close()
	rc := RapidClient{ID: "rapid-treasury", ClientID: "rara-rapid-excel-treasury", Name: "Rapid Treasury", Download: File{
		URL: srv.URL + "/f", FileName: "Rapid Treasury.xlsm", Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
	}}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "Rapid Treasury.xlsm"), []byte("mine"), 0o644)
	path, err := Download(context.Background(), srv.Client(), rc, dir)
	if err != nil || filepath.Base(path) != "Rapid Treasury (2).xlsm" {
		t.Fatalf("Download = %q, %v", path, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "Rapid Treasury.xlsm")); string(b) != "mine" {
		t.Fatal("an existing file was replaced")
	}
	rc.Download.SHA256 = strings.Repeat("0", 64)
	if _, err := Download(context.Background(), srv.Client(), rc, dir); err == nil {
		t.Fatal("a file with the wrong hash was saved")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("left behind: %v", entries)
	}
	if got := FreeName(dir, "Rapid Treasury.xlsm"); filepath.Base(got) != "Rapid Treasury (3).xlsm" {
		t.Errorf("FreeName = %q", got)
	}
}

// Save is how the installer copies a file Setup downloaded: checked again,
// never under another folder.
func TestSave(t *testing.T) {
	data := []byte("workbook bytes")
	sum := sha256.Sum256(data)
	f := File{FileName: "Rapid Treasury.xlsm", Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	dir := t.TempDir()
	path, err := Save(strings.NewReader(string(data)), f, dir)
	if err != nil || path != filepath.Join(dir, "Rapid Treasury.xlsm") {
		t.Fatalf("Save = %q, %v", path, err)
	}
	if _, err := Save(strings.NewReader("changed bytes!"), f, dir); err == nil {
		t.Error("a changed file was saved")
	}
	for _, name := range []string{"../x.xlsm", "sub/x.xlsm", ".."} {
		g := f
		g.FileName = name
		if _, err := Save(strings.NewReader(string(data)), g, dir); err == nil {
			t.Errorf("%q saved", name)
		}
	}
}

// Kinds Setup can't handle are listed, marked unsupported, and never
// downloaded.
func TestKinds(t *testing.T) {
	installer := strings.Replace(strings.Replace(goodClient, `"rapid-treasury"`, `"tally-addon"`, 1),
		`"name"`, `"kind": "installer", "instructions": "Restart Tally.\nThen open Rapid.", "name"`, 1)
	installer = strings.Replace(installer, "Rapid Treasury.xlsm", "RapidTally.msi", 1)
	future := `{"id": "later", "client_id": "later-client", "name": "Later", "kind": "browser-extension"}`
	c := serve(t, map[string]string{"/api/v1/rapid-clients": `{"rapid_clients": [` + installer + `,` + future + `]}`})
	list, err := c.RapidClients(context.Background())
	if err != nil || len(list) != 2 {
		t.Fatalf("RapidClients = %+v, %v", list, err)
	}
	if list[0].Kind != KindInstaller || list[0].Supported() || list[0].Instructions != "Restart Tally.\nThen open Rapid." {
		t.Fatalf("installer = %+v", list[0])
	}
	if list[1].Kind != "browser-extension" || list[1].Supported() {
		t.Fatalf("future kind = %+v", list[1])
	}
	hits := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	for _, rc := range list {
		rc.Download.URL = srv.URL + "/f"
		if _, err := Download(context.Background(), srv.Client(), rc, t.TempDir()); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: Download = %v, want ErrUnsupported", rc.ID, err)
		}
	}
	if hits != 0 {
		t.Fatalf("%d downloads of an unsupported kind", hits)
	}
}
