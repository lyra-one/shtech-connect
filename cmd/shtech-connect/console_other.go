//go:build !windows

package main

func ownsStandaloneConsole() bool {
	return false
}
