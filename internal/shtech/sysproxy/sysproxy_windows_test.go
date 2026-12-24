//go:build windows

package sysproxy

import (
	"testing"
	"unsafe"
)

func TestWinINetStructSizes(t *testing.T) {
	// Win64 ABI sizes required by INTERNET_OPTION_PER_CONNECTION_OPTION.
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(internetPerConnOption{}); got != 16 {
			t.Fatalf("sizeof(internetPerConnOption) = %d, want 16", got)
		}
		if got := unsafe.Sizeof(internetPerConnOptionList{}); got != 32 {
			t.Fatalf("sizeof(internetPerConnOptionList) = %d, want 32", got)
		}
	}
}
