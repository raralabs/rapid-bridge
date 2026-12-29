module rapid-bridge-setup

go 1.26.12

require (
	github.com/tailscale/walk v0.0.0-20260702185836-28b80ea70d3b
	github.com/wailsapp/go-webview2 v1.0.23
	golang.org/x/sys v0.51.0
)

require github.com/jchv/go-winloader v0.0.0-20210711035445-715c2860da7e // indirect

require (
	github.com/dblohm7/wingoes v0.0.0-20231019175336-f6e33aa7cc34 // indirect
	github.com/tailscale/win v0.0.0-20260619195133-2d76c33a64c1
	golang.org/x/exp v0.0.0-20230425010034-47ecfdc1ba53 // indirect
	gopkg.in/Knetic/govaluate.v3 v3.0.0 // indirect
	rapid-bridge v0.0.0-00010101000000-000000000000
)

replace rapid-bridge => ../
