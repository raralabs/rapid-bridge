//go:build !windows

package main

// Setup is a Windows program; this lets its tests run elsewhere.

func newSystem() system { return nil }

func runDesk(options, string) int { return 1 }

func runHelper(string, string) error { return nil }

func runTray(string) int { return 1 }

func closeIcons() error { return nil }

func showIcons() error { return nil }

func elevated() bool { return true }
