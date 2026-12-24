package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"rapid-bridge/pkg/directory"
)

const (
	treasury = "rara-rapid-excel-treasury"
	tally    = "rara-rapid-tally"
)

var bankNames = strings.Fields("Amberwick Brindlemoor Cinderhay Driftwick Emberlow Fernlight Glasswend Hollowmere Inkmarsh Jadewater Kelpstone Lanternway Mossgate Nettlecombe Oakenfall Pebblewick Quillmere Rookhaven Saltfern Thornwick Umberline Velmora Willowhythe Yarrowgate Zephyrford Ashenbrook Birchmoor Copperlea Duskwater Foxhollow Marrowdale Tallowmere")

// sampleCatalog fills the directory with invented banks and applications.
func (p *fakePC) sampleCatalog() {
	directoryURL = "https://catalog.example"
	var all []directory.Offer
	for _, n := range bankNames {
		code := strings.ToLower(n)
		p.list(code, n+" Bank", n != "Fernlight" && n != "Driftwick")
		if n != "Fernlight" && n != "Quillmere" && n != "Birchmoor" {
			all = append(all, directory.Offer{Code: code, Since: "2026-01-01"})
		}
	}
	p.offer(treasury, "Rapid Treasury", "Rapid Treasury.xlsm", all, func(c *directory.RapidClient) {
		c.Summary, c.Requirements, c.InfoURL = "Balances and statements for your bank accounts in Excel.", "Needs 64-bit desktop Excel.", "https://rapid.example/treasury"
	})
	p.offer(tally, "Rapid for TallyPrime", "Rapid for TallyPrime.zip", []directory.Offer{{Code: "jadewater"}, {Code: "velmora"}, {Code: "amberwick"}, {Code: "ashenbrook"}, {Code: "kelpstone"}}, func(c *directory.RapidClient) {
		c.Summary, c.Requirements = "Your bank accounts in TallyPrime.", "Needs TallyPrime 7.0 or later."
		c.Instructions = "Extract RapidTally.tdl from the zip.\nIn TallyPrime press F1, choose TDLs & AddOns, press F4 and add the file."
	})
	p.offer("sample-payroll", "Rapid Payroll", "Rapid Payroll.xlsm", []directory.Offer{{Code: "ashenbrook"}, {Code: "glasswend"}}, func(c *directory.RapidClient) { c.Summary = "Pays salaries from your bank account." })
	p.offer("sample-reports", "Rapid Reports", "Rapid Reports.zip", []directory.Offer{}, func(c *directory.RapidClient) { c.Summary = "Prints monthly bank reports."; c.Logo = nil })
}

func (p *fakePC) client(slug string) *directory.RapidClient {
	for i := range p.cat.clients {
		if p.cat.clients[i].ClientID == slug {
			return &p.cat.clients[i]
		}
	}
	return nil
}

func (p *fakePC) own(codes ...string) {
	for _, c := range codes {
		p.addBank(c, true)
	}
}

// previews are the situations the page is looked at in.
var previews = map[string]func(p *fakePC) startPage{
	"four": func(p *fakePC) startPage {
		p.own("jadewater", "cinderhay", "fernlight", "velmora")
		p.addApp(treasury, 365)
		p.addApp(tally, 365)
		return startPage{Route: "home"}
	},
	"busy": func(p *fakePC) startPage {
		p.own("jadewater", "cinderhay", "velmora")
		p.addBank("fernlight", false)
		p.addApp(treasury, 365)
		p.addApp(tally, 12)
		return startPage{Route: "home"}
	},
	"expired": func(p *fakePC) startPage {
		p.own("jadewater", "velmora")
		p.addApp(treasury, 12)
		p.addApp(tally, -2)
		return startPage{Route: "home"}
	},
	"many": func(p *fakePC) startPage {
		for i, n := range bankNames {
			if i < 27 {
				p.own(strings.ToLower(n))
			}
		}
		p.addApp(treasury, 365)
		p.addApp(tally, 365)
		p.addApp("acme-erp", 200)
		return startPage{Route: "home"}
	},
	"changed": func(p *fakePC) startPage {
		p.own("jadewater", "cinderhay", "velmora")
		p.addApp(treasury, 365)
		p.addApp(tally, 365)
		c := p.client(tally)
		c.Banks = append(c.Banks, directory.Offer{Code: "cinderhay", Since: "2026-12-20"})
		c = p.client(treasury)
		for i := range c.Banks {
			if c.Banks[i].Code == "cinderhay" {
				c.Banks[i].Until = "2026-12-20"
			}
		}
		return startPage{Route: "home"}
	},
	"empty": func(p *fakePC) startPage { return startPage{Route: "home"} },
	"offline": func(p *fakePC) startPage {
		p.own("jadewater")
		p.addApp(treasury, 365)
		p.offline = true
		return startPage{Route: "home"}
	},
	"unseen": func(p *fakePC) startPage {
		p.own("jadewater")
		p.addApp(treasury, 365)
		p.service = "stopped"
		return startPage{Route: "home"}
	},
	"missing": func(p *fakePC) startPage { p.missing = true; return startPage{Route: "home"} },
	"refuse":  func(p *fakePC) startPage { p.own("jadewater"); p.refuse = true; return startPage{Route: "home"} },
	"port": func(p *fakePC) startPage {
		p.own("jadewater")
		p.service, p.startErr = "stopped", fmt.Errorf("it stopped again; see the log")
		return startPage{Route: "home"}
	},
	"why": func(p *fakePC) startPage { // "See why it couldn't start" at the icon
		p.own("jadewater")
		p.service, p.startErr = "stopped", fmt.Errorf("it stopped again; see the log")
		return startPageOf(options{start: true})
	},
	"upload": func(p *fakePC) startPage {
		p.own("jadewater", "velmora")
		p.addApp(tally, 365)
		return startPageOf(options{upload: tally})
	},
	"renew": func(p *fakePC) startPage {
		p.own("jadewater")
		p.addApp(tally, 5)
		return startPageOf(options{renew: tally})
	},
	"notyet": func(p *fakePC) startPage { p.own("jadewater"); return startPageOf(options{upload: "acme-erp"}) },
	// Names that try to be markup: they must show as text.
	"hostile": func(p *fakePC) startPage {
		bad := `"><img src=x onerror="window.pwned=1"><b>`
		p.own("jadewater")
		p.addApp(tally, 365)
		p.cat.banks[9].Name = "Jade " + bad
		c := p.client(tally)
		c.Name, c.Summary, c.Instructions = "T"+bad, bad, "<script>window.pwned=1</script>"+bad
		return startPage{Route: "home"}
	},
	"addbank": func(p *fakePC) startPage { return startPageOf(options{addBank: true, bank: "jadewater"}) },

	"install": func(p *fakePC) startPage { p.missing = true; return p.installer("PORT", ownPort()) },
	"installfor": func(p *fakePC) startPage {
		p.missing = true
		p.installer("PORT", ownPort(), "START_WITH_WINDOWS", "1", "PROXY_URL", "http://me:secret@proxy.example:8080")
		p.opts.bank, p.opts.portal, p.opts.app = "jadewater", "portal.jadewater.example", tally
		return startPageOf(p.opts)
	},
	"installno": func(p *fakePC) startPage { p.missing, p.refuse = true, true; return p.installer("PORT", ownPort()) },
	"installfail": func(p *fakePC) startPage {
		p.missing = true
		p.msi = msiResult{Code: 1603, Problem: "Windows could not start the Rapid Bridge service.", Log: p.msi.Log}
		return p.installer("PORT", ownPort())
	},
	"update": func(p *fakePC) startPage { p.usual(); p.version = "1.7.0"; return p.installer() },
	"updatereboot": func(p *fakePC) startPage {
		p.usual()
		p.version, p.msi.Code = "1.7.0", msiNeedsReboot
		return p.installer()
	},
	"same":  func(p *fakePC) startPage { p.usual(); return p.installer() },
	"newer": func(p *fakePC) startPage { p.usual(); p.version = "1.9.0"; return p.installer() },
	"guide": func(p *fakePC) startPage { p.service = "stopped"; p.opts.wizard = true; return startPageOf(p.opts) },
	"settings": func(p *fakePC) startPage {
		p.usual()
		p.installed = true
		return startPageOf(options{settings: true})
	},
	"uninstall": func(p *fakePC) startPage { p.usual(); p.opts.uninstall = true; return startPageOf(p.opts) },
	"uninstallnow": func(p *fakePC) startPage { // the temporary copy
		p.usual()
		p.opts.uninstall, p.opts.choice, p.opts.files = true, "keep", treasury
		return startPageOf(p.opts)
	},
	"uninstallfail": func(p *fakePC) startPage {
		p.usual()
		p.msi = msiResult{Code: 1603, Problem: "Another program is using the Rapid Bridge service.", Log: p.msi.Log}
		p.opts.uninstall = true
		return startPageOf(p.opts)
	},
	"uninstallleft": func(p *fakePC) startPage {
		p.usual()
		p.homeStuck, p.inUse = true, filepath.Join(p.docs(), "Rapid Treasury.xlsm")
		p.opts.uninstall = true
		return startPageOf(p.opts)
	},
}

var lastPort atomic.Int32

// ownPort is a free port no other invented PC checks at the same moment.
func ownPort() string {
	for {
		if n := 21000 + int(lastPort.Add(1))%2000; portFree(n) {
			return strconv.Itoa(n)
		}
	}
}

// usual is a PC in use: banks, applications and one downloaded file.
func (p *fakePC) usual() {
	p.own("jadewater", "velmora")
	p.addApp(treasury, 365)
	p.addApp(tally, 365)
	os.WriteFile(filepath.Join(p.docs(), "Rapid Treasury.xlsm"), []byte("file"), 0o600)
}

// installer is the window of the installer's .exe, given these properties.
func (p *fakePC) installer(props ...string) startPage {
	p.opts.install, p.opts.sha256, p.opts.props = `C:\Temp\RapidBridge.msi`, "ab12", map[string]string{}
	for i := 0; i < len(props); i += 2 {
		p.opts.props[props[i]] = props[i+1]
	}
	return startPageOf(p.opts)
}

// TestPreview shows the page in a browser, on an invented PC, until it is
// stopped. It runs only when asked for:
//
//	RAPID_PREVIEW=127.0.0.1:8123 go test -run TestPreview -timeout 0 .
//
// then http://127.0.0.1:8123/?s=busy (see previews).
func TestPreview(t *testing.T) {
	addr := os.Getenv("RAPID_PREVIEW")
	if addr == "" {
		t.Skip("RAPID_PREVIEW is not set")
	}
	var mu sync.Mutex
	type open struct {
		d     *desk
		token string
	}
	pages := []open{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		set, ok := previews[r.URL.Query().Get("s")]
		if !ok {
			set = previews["four"]
		}
		p := newFakePC(t)
		p.now = time.Now()
		p.msiStep = 250 * time.Millisecond
		p.sampleCatalog()
		d := p.desk(set(p))
		mu.Lock()
		defer mu.Unlock()
		n := len(pages)
		html, token := buildPage(fmt.Sprintf(`m=>fetch("/call?d=%d",{method:"POST",body:m}).then(r=>r.json()).then(r=>window.bridgeReply(r.id,r.error,r.value))`, n), pageCSP+"; connect-src 'self'")
		pages = append(pages, open{d, token})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, html)
	})
	mux.HandleFunc("POST /call", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("d"))
		mu.Lock()
		var p open
		if n >= 0 && n < len(pages) { // else a tab from before a restart
			p = pages[n]
		}
		mu.Unlock()
		if p.d == nil {
			http.Error(w, "reload the page", http.StatusGone)
			return
		}
		b, _ := io.ReadAll(r.Body)
		m, ok := readMessage(p.token, string(b))
		if !ok {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		time.Sleep(80 * time.Millisecond)
		v, err := p.d.call(m.Method, m.Args)
		text := ""
		if err != nil {
			text = err.Error()
		}
		io.WriteString(w, quoteJS(map[string]any{"id": m.ID, "error": text, "value": v}))
	})
	t.Log("http://" + addr)
	t.Fatal(http.ListenAndServe(addr, mux))
}
