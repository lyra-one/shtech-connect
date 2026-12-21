//go:build !windows

package ui

import "os"

func enableVT(_ *os.File) bool {
	return true
}
