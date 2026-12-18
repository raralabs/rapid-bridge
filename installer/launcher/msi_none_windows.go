//go:build windows && !withmsi

package main

// Built without -tags withmsi: no MSI or Setup inside. See msi_windows.go.
var msi, setupApp []byte
