package main

import "testing"

func TestSizeText(t *testing.T) {
	for n, want := range map[int64]string{1: "1 KB", 163260: "160 KB", 5 << 20: "5.0 MB"} {
		if s := sizeText(n); s != want {
			t.Errorf("sizeText(%d) = %q, want %q", n, s, want)
		}
	}
}

func TestInfoURLOK(t *testing.T) {
	for u, ok := range map[string]bool{
		"https://rapidlinks.io/treasury": true,
		"http://rapidlinks.io":           false,
		`https://x.io/"a`:                false,
		"https://x.io/a b":               false,
		"":                               false,
	} {
		if infoURLOK(u) != ok {
			t.Errorf("infoURLOK(%q) = %v", u, !ok)
		}
	}
}
