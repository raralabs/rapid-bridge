package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestDrawIcon(t *testing.T) {
	dir := os.Getenv("RAPID_ICONS") // a folder to look at them in
	for _, kind := range []string{iconRunning, iconStopped, iconBusy, iconWarn, iconWarnOff} {
		for _, light := range []bool{false, true} {
			for _, px := range []int{16, 20, 24, 32, 48} {
				m := drawIcon(kind, light, px)
				at := func(x, y float64) [4]uint8 {
					c := m.NRGBAAt(int(x*float64(px)/16), int(y*float64(px)/16))
					return [4]uint8{c.R, c.G, c.B, c.A}
				}
				lines := [4]uint8{255, 255, 255, 255}
				if light {
					lines = [4]uint8{27, 27, 27, 255}
				}
				blue, none := [4]uint8{0x2f, 0x6b, 0xea, 255}, [4]uint8{}
				// the body, left of the hole, and the lower half
				body, low := none, none
				switch kind {
				case iconRunning, iconWarn:
					body, low = blue, blue
				case iconBusy:
					low = lines
				}
				if got := at(3.5, 5); got != body {
					t.Errorf("%s light=%v %d: body %v, want %v", kind, light, px, got, body)
				}
				if got := at(3.5, 11); got != low {
					t.Errorf("%s light=%v %d: lower half %v, want %v", kind, light, px, got, low)
				}
				warn := at(8, 15.2) == [4]uint8{0xf5, 0xb4, 0, 255}
				if warn != (kind == iconWarn || kind == iconWarnOff) {
					t.Errorf("%s light=%v %d: triangle = %v", kind, light, px, warn)
				}
				if dir != "" {
					name := kind + "-dark"
					if light {
						name = kind + "-light"
					}
					f, err := os.Create(filepath.Join(dir, name+"-"+string(rune('0'+px/10))+string(rune('0'+px%10))+".png"))
					if err != nil {
						t.Fatal(err)
					}
					png.Encode(f, m)
					f.Close()
				}
			}
		}
	}
}
