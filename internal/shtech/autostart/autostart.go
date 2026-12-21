package autostart

import "github.com/mythologyli/zju-connect/internal/shtech/config"

type Status struct {
	Enabled bool   `json:"enabled"`
	Target  string `json:"target,omitempty"`
	Command string `json:"command,omitempty"`
}

func Enable(exePath string, proxyMode config.ProxyMode) (Status, error) {
	return enableOS(exePath, proxyMode)
}

func Disable() (bool, error) {
	return disableOS()
}

func GetStatus() (Status, error) {
	return statusOS()
}
