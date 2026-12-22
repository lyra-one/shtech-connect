package daemon

import "os/exec"

// SpawnDetached launches exePath with args completely detached from the
// caller's console/session (Unix Setsid; Windows DETACHED_PROCESS | CREATE_NO_WINDOW).
func SpawnDetached(exePath string, args []string, extraEnv []string) (int, error) {
	cmd := exec.Command(exePath, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.Env = append(cmd.Environ(), extraEnv...)
	configureDetached(cmd)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return pid, nil
}
