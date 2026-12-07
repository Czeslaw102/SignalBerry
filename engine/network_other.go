//go:build !qnx

package main

// Assume a local wired or wireless network in the host test build.
func onWiFi() bool { return true }
