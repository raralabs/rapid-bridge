package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// The page is part of the program: nothing on it is loaded from elsewhere.
var (
	//go:embed ui/index.html
	pageHTML string
	//go:embed ui/app.css
	pageCSS string
	//go:embed ui/app.js
	pageJS string
	//go:embed ui/inter.woff2
	pageFont []byte
	//go:embed build/logo.png
	pageLogo []byte
	//go:embed build/icon.png
	pageIcon []byte
)

// pageCSP lets the page run its own script and show pictures it was given
// as data: addresses. It can't load or send anything.
const pageCSP = "default-src 'none'; script-src 'nonce-{{NONCE}}'; style-src 'unsafe-inline'; img-src data:; font-src data:; form-action 'none'; base-uri 'none'"

// buildPage is the page and the token its messages carry. send is the
// JavaScript function that passes a message to Go; csp is pageCSP, or more
// for the tests' preview.
func buildPage(send, csp string) (html, token string) {
	token, nonce := randomHex(), randomHex()
	script := "const TOKEN=" + quoteJS(token) + ",LOGO=" + quoteJS("data:image/png;base64,"+base64.StdEncoding.EncodeToString(pageLogo)) +
		",ICON=" + quoteJS("data:image/png;base64,"+base64.StdEncoding.EncodeToString(pageIcon)) + ",SEND=" + send + ";\n" + pageJS
	return strings.NewReplacer(
		"{{CSP}}", strings.ReplaceAll(csp, "{{NONCE}}", nonce),
		"{{NONCE}}", nonce,
		"{{CSS}}", strings.Replace(pageCSS, "{{FONT}}", base64.StdEncoding.EncodeToString(pageFont), 1),
		"{{SCRIPT}}", script,
	).Replace(pageHTML), token
}

func randomHex() string {
	b := make([]byte, 16)
	rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

// quoteJS is v as JavaScript. encoding/json escapes <, > and the line
// separators JavaScript doesn't allow, so it is safe inside a script.
func quoteJS(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

// pageMessage is one request from the page.
type pageMessage struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Args   json.RawMessage `json:"args"`
	Token  string          `json:"token"`
}

// readMessage is false for anything that didn't come from our page.
func readMessage(token, text string) (pageMessage, bool) {
	var m pageMessage
	if json.Unmarshal([]byte(text), &m) != nil || subtle.ConstantTimeCompare([]byte(m.Token), []byte(token)) != 1 {
		return m, false
	}
	return m, true
}

// replyJS is the JavaScript that gives the page its answer.
func replyJS(id int, value any, err error) string {
	text := ""
	if err != nil {
		text, value = err.Error(), nil
	}
	return "bridgeReply(" + quoteJS(id) + "," + quoteJS(text) + "," + quoteJS(value) + ")"
}
