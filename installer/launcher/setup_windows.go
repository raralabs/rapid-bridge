//go:build windows && withmsi

package main

import _ "embed"

// RapidBridgeSetup.exe is copied here by installer/build.ps1 with
// package.msi (msi_windows.go): the installer's window is Setup's.
//
//go:embed RapidBridgeSetup.exe
var setupApp []byte
