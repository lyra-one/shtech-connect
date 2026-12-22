//go:build !windows

package main

func installConsoleCloseHandler(_ func()) {}
