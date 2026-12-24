package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"rapid-bridge/pkg/directory"
)

// catalog is the directory's lists as last read, kept in the person's own
// AppData so the window has them without internet.
type catalog struct {
	Read    time.Time               `json:"read"`
	Clients []directory.RapidClient `json:"rapid_clients"`
	Banks   []directory.Bank        `json:"banks"`
}

// newFor is how long a bank that starts offering an application is marked
// New.
const newFor = 30 * 24 * time.Hour

// offer is one bank that offers an application today, or has stopped.
type offer struct {
	Code string `json:"code"`
	New  bool   `json:"new,omitempty"`
	// Ended is the day it stopped offering it, e.g. "20 Dec 2026"; "" while
	// it still does.
	Ended string `json:"ended,omitempty"`
}

const dayText = "2 Jan 2006"

// offersOn works out the offers on a day. nil stays nil: the catalog
// doesn't say. An offer that hasn't started yet is left out.
func offersOn(list []directory.Offer, now time.Time) []offer {
	if list == nil {
		return nil
	}
	today := now.Format(time.DateOnly)
	out := []offer{}
	for _, o := range list {
		if o.Since > today {
			continue
		}
		f := offer{Code: o.Code}
		if o.Until != "" && o.Until <= today {
			if t, err := time.Parse(time.DateOnly, o.Until); err == nil {
				f.Ended = t.Format(dayText)
			}
		} else if t, err := time.ParseInLocation(time.DateOnly, o.Since, now.Location()); err == nil {
			f.New = now.Sub(t) < newFor
		}
		out = append(out, f)
	}
	return out
}

func (c *catalog) client(slug string) *directory.RapidClient {
	if c == nil {
		return nil
	}
	for i := range c.Clients {
		if c.Clients[i].ClientID == slug {
			return &c.Clients[i]
		}
	}
	return nil
}

func (c *catalog) bank(code string) *directory.Bank {
	if c == nil {
		return nil
	}
	for i := range c.Banks {
		if strings.EqualFold(c.Banks[i].Code, code) {
			return &c.Banks[i]
		}
	}
	return nil
}

func (c *catalog) logos() []directory.Logo {
	var out []directory.Logo
	seen := map[string]bool{}
	add := func(l *directory.Logo) {
		if l != nil && !seen[l.SHA256] {
			seen[l.SHA256] = true
			out = append(out, *l)
		}
	}
	for _, b := range c.Banks {
		add(b.Logo)
	}
	for _, rc := range c.Clients {
		add(rc.Logo)
	}
	return out
}

func readCatalog(ctx context.Context, c *directory.Client, now time.Time) (*catalog, error) {
	cat := &catalog{Read: now}
	var wg sync.WaitGroup
	var cerr, berr error
	wg.Add(2)
	go func() { defer wg.Done(); cat.Clients, cerr = c.RapidClients(ctx) }()
	go func() { defer wg.Done(); cat.Banks, berr = c.Banks(ctx) }()
	wg.Wait()
	if cerr != nil {
		return nil, cerr
	}
	return cat, berr
}

func loadCatalog(dir string) *catalog {
	b, err := os.ReadFile(filepath.Join(dir, "catalog.json"))
	if err != nil {
		return nil
	}
	var c catalog
	if json.Unmarshal(b, &c) != nil || c.Read.IsZero() {
		return nil
	}
	return &c
}

func saveJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return saveFile(path, b)
}

// saveFile replaces a file in one step, so a reader never sees half of it.
func saveFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// logoData is a logo as a data: address, from the copy on this PC or, with
// a client, from the directory. "" if there is none that passes its check:
// the page then shows initials.
func logoData(ctx context.Context, dir string, l directory.Logo, c *directory.Client) string {
	name := strings.ToLower(l.SHA256)
	if len(name) != 64 || strings.Trim(name, "0123456789abcdef") != "" {
		return ""
	}
	path := filepath.Join(dir, "logos", name+".png")
	b, err := os.ReadFile(path)
	if err != nil || directory.CheckLogo(l, b) != nil {
		if c == nil {
			return ""
		}
		if b, err = c.Logo(ctx, l); err != nil {
			return ""
		}
		saveFile(path, b)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)
}

func directoryClient(hc *http.Client, version string) *directory.Client {
	return &directory.Client{HTTP: hc, Base: directoryURL, UserAgent: "RapidBridgeSetup/" + version + " (Windows)"}
}
