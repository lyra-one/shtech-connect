package cred

import (
	"errors"
	"os"
	"strings"
)

const ServiceName = "io.github.meng-one.shtech-connect"

var ErrNotFound = errors.New("CREDENTIALS_NOT_FOUND")

type Credentials struct {
	Username string
	Password string
	Source   string
}

func Load(stateDir string) (Credentials, error) {
	if u := strings.TrimSpace(os.Getenv("SHTECH_USERNAME")); u != "" {
		if p := os.Getenv("SHTECH_PASSWORD"); p != "" {
			return Credentials{Username: u, Password: p, Source: "env"}, nil
		}
	}
	return loadOS(stateDir)
}

func Save(stateDir, username, password string) (string, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return "", errors.New("username and password must be non-empty")
	}
	return saveOS(stateDir, username, password)
}

func Delete(stateDir string) (bool, error) {
	return deleteOS(stateDir)
}

func Exists(stateDir string) bool {
	_, err := Load(stateDir)
	return err == nil
}
