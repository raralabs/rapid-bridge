package directory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// One mistake in the directory leaves out that entry, not the whole list.
func TestBadEntryIsLeftOut(t *testing.T) {
	second := strings.Replace(goodClient, `"id": "rapid-treasury"`, `"id": "other"`, 1)
	c := serve(t, map[string]string{
		"/api/v1/rapid-clients": `{"rapid_clients": [{"id": "BAD"}, 7, ` + goodClient + `, ` + goodClient + `, ` + second + `]}`,
		"/api/v1/banks":         `{"banks": [{"code": "x"}, ` + goodBank + `, ` + goodBank + `]}`,
	})
	list, err := c.RapidClients(context.Background())
	if err != nil || len(list) != 2 || list[0].ID != "rapid-treasury" || list[1].ID != "other" {
		t.Fatalf("RapidClients = %+v, %v", list, err)
	}
	banks, err := c.Banks(context.Background())
	if err != nil || len(banks) != 1 {
		t.Fatalf("Banks = %+v, %v", banks, err)
	}
}

func TestOffers(t *testing.T) {
	with := func(id, banks string) string {
		return strings.Replace(goodClient, `"id": "rapid-treasury"`, `"id": "`+id+`", "banks": `+banks, 1)
	}
	c := serve(t, map[string]string{"/api/v1/rapid-clients": `{"rapid_clients": [` + goodClient + `,` + with("none", `[]`) + `,` +
		with("some", `[{"code": "abcbank", "since": "2026-12-01", "until": "2027-01-01"}]`) + `,` + with("bad", `[{"code": "abcbank", "since": "2026-13-01"}]`) + `]}`})
	list, err := c.RapidClients(context.Background())
	if err != nil || len(list) != 3 {
		t.Fatalf("RapidClients = %+v, %v", list, err)
	}
	if list[0].Banks != nil {
		t.Error("banks that aren't stated must be nil")
	}
	if list[1].Banks == nil || len(list[1].Banks) != 0 {
		t.Error("an empty list must stay empty, not nil")
	}
	if len(list[2].Banks) != 1 || list[2].Banks[0].Until != "2027-01-01" {
		t.Errorf("Banks = %+v", list[2].Banks)
	}
}

func TestLogo(t *testing.T) {
	picture := func(w, h int) []byte {
		var b bytes.Buffer
		png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)))
		return b.Bytes()
	}
	files := map[string][]byte{"good": picture(128, 128), "wide": picture(256, 128), "small": picture(64, 64), "text": []byte("<svg/>")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(files[strings.TrimPrefix(r.URL.Path, "/")]) }))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Base: srv.URL}
	for name, data := range files {
		sum := sha256.Sum256(data)
		l := Logo{URL: srv.URL + "/" + name, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
		_, err := c.Logo(context.Background(), l)
		if (err == nil) != (name == "good") {
			t.Errorf("%s: %v", name, err)
		}
		l.SHA256 = fmt.Sprintf("%064d", 0)
		if _, err := c.Logo(context.Background(), l); err == nil {
			t.Errorf("%s: a changed picture was accepted", name)
		}
	}
	if _, err := c.Logo(context.Background(), Logo{URL: "http://elsewhere.example/x.png", Size: 1}); err == nil {
		t.Error("http was accepted")
	}
}
