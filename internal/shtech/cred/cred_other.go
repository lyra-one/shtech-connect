//go:build !windows && !darwin

package cred

import "errors"

func saveOS(_, _, _ string) (string, error) {
	return "", errors.New("OS keyring storage not implemented on this platform; set SHTECH_USERNAME and SHTECH_PASSWORD")
}

func loadOS(_ string) (Credentials, error) {
	return Credentials{}, ErrNotFound
}

func deleteOS(_ string) (bool, error) {
	return false, nil
}
