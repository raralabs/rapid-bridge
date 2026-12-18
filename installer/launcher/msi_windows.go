//go:build windows && withmsi

package main

import _ "embed"

// package.msi is copied here by installer/build.ps1, which then builds with
// -tags withmsi. Without the tag the launcher builds from a fresh clone, with
// no MSI inside (msi_none_windows.go).
//
//go:embed package.msi
var msi []byte
