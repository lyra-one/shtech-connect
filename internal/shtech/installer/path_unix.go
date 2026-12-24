//go:build !windows

package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func isNonLocalDriveOS(path string) (bool, string) {
	if runtime.GOOS == "darwin" && strings.HasPrefix(strings.ToLower(path), "/volumes/") {
		return true, "external volume"
	}
	return false, ""
}

func preferredUnixProfile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	shell := filepath.Base(os.Getenv("SHELL"))
	switch shell {
	case "zsh":
		return filepath.Join(home, ".zshrc"), nil
	case "bash":
		bashRC := filepath.Join(home, ".bashrc")
		bashProfile := filepath.Join(home, ".bash_profile")
		if runtime.GOOS == "darwin" {
			if _, err := os.Stat(bashRC); os.IsNotExist(err) {
				if _, pErr := os.Stat(bashProfile); pErr == nil {
					return bashProfile, nil
				}
			}
		}
		return bashRC, nil
	default:
		return filepath.Join(home, ".profile"), nil
	}
}

func isDirInUserPathOS(dir string) bool {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if samePath(runtime.GOOS, p, dir) {
			return true
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	for _, name := range []string{".zshrc", ".bashrc", ".bash_profile", ".profile"} {
		if rawBytes, err := os.ReadFile(filepath.Join(home, name)); err == nil {
			if strings.Contains(string(rawBytes), unixBlockStart) {
				return true
			}
		}
	}
	return false
}

func addDirToUserPathOS(dir string) (bool, string, error) {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if samePath(runtime.GOOS, p, dir) {
			return false, "目录已在 PATH 中", nil
		}
	}
	profile, err := preferredUnixProfile()
	if err != nil {
		return false, "", err
	}
	rawBytes, err := os.ReadFile(profile)
	if err != nil && !os.IsNotExist(err) {
		return false, "", err
	}
	exportExpr := `export PATH="$HOME/.local/bin:$PATH"`
	if home, hErr := os.UserHomeDir(); hErr == nil && !samePath(runtime.GOOS, dir, filepath.Join(home, ".local", "bin")) {
		exportExpr = fmt.Sprintf(`export PATH=%q:"$PATH"`, dir)
	}
	updated, changed := UpdateUnixProfileBlock(string(rawBytes), exportExpr)
	if !changed {
		return false, fmt.Sprintf("已在 %s 配置 PATH，新开终端生效", profile), nil
	}
	if err := os.WriteFile(profile, []byte(updated), 0o644); err != nil {
		return false, "", err
	}
	return true, fmt.Sprintf("已写入 %s，新开终端或执行 source %s 后生效", profile, profile), nil
}

func removeDirFromUserPathOS(_ string) (bool, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, "", err
	}
	anyChanged := false
	for _, name := range []string{".zshrc", ".bashrc", ".bash_profile", ".profile"} {
		profile := filepath.Join(home, name)
		rawBytes, err := os.ReadFile(profile)
		if err != nil {
			continue
		}
		updated, changed := RemoveUnixProfileBlock(string(rawBytes))
		if !changed {
			continue
		}
		if err := os.WriteFile(profile, []byte(updated), 0o644); err != nil {
			return anyChanged, "", err
		}
		anyChanged = true
	}
	if anyChanged {
		return true, "已从 shell 启动配置移除 PATH 条目，新开终端生效", nil
	}
	return false, "", nil
}
