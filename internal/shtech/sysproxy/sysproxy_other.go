//go:build !windows && !darwin

package sysproxy

import "errors"

func currentOS() (State, error) {
	return State{}, nil
}

func applyOS(_, _, _ string) (bool, State, error) {
	return false, State{}, errors.New("automatic system proxy is unsupported on this OS")
}

func applyPACOS(_, _ string) (bool, State, error) {
	return false, State{}, errors.New("automatic system PAC proxy is unsupported on this OS")
}

func restoreOS(_ string) (bool, error) {
	return false, nil
}

func disableTargetIfMatchesOS(_, _ string) (bool, error) {
	return false, nil
}
