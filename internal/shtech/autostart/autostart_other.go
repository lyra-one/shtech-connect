//go:build !windows && !darwin

package autostart

import (
	"errors"

	"github.com/mythologyli/zju-connect/internal/shtech/config"
)

func enableOS(_ string, _ config.ProxyMode) (Status, error) {
	return Status{}, errors.New("autostart not implemented on this OS (use systemd user unit)")
}

func disableOS() (bool, error) { return false, nil }
func statusOS() (Status, error) { return Status{Enabled: false}, nil }
