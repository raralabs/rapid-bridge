//go:build !windows

package main

// Setup is a Windows program; this lets its tests run elsewhere.

func runGUI(*App, options) int { return 1 }

func newSystem() system { return nil }
