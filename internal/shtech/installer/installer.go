package installer

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mythologyli/zju-connect/internal/shtech/config"
)

const (
	unixBlockStart = "# >>> shtech-connect >>>"
	unixBlockEnd   = "# <<< shtech-connect <<<"
)

// PromptState records whether the user declined or already completed the first-run install prompt.
type PromptState struct {
	Declined      bool   `json:"declined,omitempty"`
	DeclinedAt    string `json:"declined_at,omitempty"`
	Installed     bool   `json:"installed,omitempty"`
	InstalledPath string `json:"installed_path,omitempty"`
	InstalledAt   string `json:"installed_at,omitempty"`
}

// Result reports the outcome of Install or Uninstall.
type Result struct {
	InstallDir       string
	Executable       string
	PathUpdated      bool
	AlreadyInstalled bool
	NeedsNewShell    bool
	Note             string
}

func PromptStateFile(stateDir string) string {
	return filepath.Join(stateDir, "install-prompt.json")
}

func readPromptState(stateDir string) PromptState {
	if stateDir == "" {
		return PromptState{}
	}
	raw, err := os.ReadFile(PromptStateFile(stateDir))
	if err != nil {
		return PromptState{}
	}
	var st PromptState
	if err := json.Unmarshal(raw, &st); err != nil {
		return PromptState{}
	}
	return st
}

func writePromptState(stateDir string, st PromptState) error {
	if stateDir == "" {
		return nil
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(PromptStateFile(stateDir), raw, 0o600)
}

func HasDeclinedPrompt(stateDir string) bool {
	return readPromptState(stateDir).Declined
}

func HasInstalledPrompt(stateDir string) bool {
	return readPromptState(stateDir).Installed
}

func MarkDeclined(stateDir string) error {
	st := readPromptState(stateDir)
	st.Declined = true
	st.DeclinedAt = time.Now().Format(time.RFC3339)
	return writePromptState(stateDir, st)
}

func MarkInstalled(stateDir, installedPath string) error {
	st := readPromptState(stateDir)
	st.Installed = true
	st.InstalledPath = installedPath
	st.InstalledAt = time.Now().Format(time.RFC3339)
	return writePromptState(stateDir, st)
}

func DefaultInstallDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			local = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(local, "Programs", "shtech-connect"), nil
	}
	return filepath.Join(home, ".local", "bin"), nil
}

func TargetExecutable(installDir, goos string) string {
	name := "shtech-connect"
	if goos == "windows" {
		name = "shtech-connect.exe"
	}
	return filepath.Join(installDir, name)
}

func pathHasSegment(lowerPath string, segments ...string) bool {
	norm := strings.ReplaceAll(lowerPath, `\`, "/")
	for _, seg := range segments {
		if strings.Contains(norm, seg) {
			return true
		}
	}
	return false
}

// IsTransientOrNonLocalPath reports whether exePath lives in a temporary build
// directory, removable drive, network share, or mounted volume where prompting
// to register PATH would be unwanted.
func IsTransientOrNonLocalPath(goos, exePath string) (bool, string) {
	if strings.TrimSpace(exePath) == "" {
		return true, "empty executable path"
	}
	if goos == "windows" {
		if strings.HasPrefix(exePath, `\\`) {
			return true, "UNC network path"
		}
	}
	lower := strings.ToLower(exePath)
	if tmp := strings.ToLower(strings.TrimSpace(os.TempDir())); tmp != "" {
		if strings.HasPrefix(strings.ReplaceAll(lower, `\`, "/"), strings.TrimSuffix(strings.ReplaceAll(tmp, `\`, "/"), "/")+"/") {
			return true, "temporary directory"
		}
	}
	if pathHasSegment(lower, "/appdata/local/temp/", "/temp/", "/tmp/", "/var/tmp/", "/var/folders/", "go-build") {
		return true, "temporary or build directory"
	}
	if goos == "darwin" && strings.HasPrefix(lower, "/volumes/") {
		return true, "mounted external volume"
	}
	if runtime.GOOS == goos {
		if nonLocal, reason := isNonLocalDriveOS(exePath); nonLocal {
			return true, reason
		}
	}
	return false, ""
}

func samePath(goos, a, b string) bool {
	na := strings.TrimSuffix(strings.ReplaceAll(filepath.Clean(a), `\`, "/"), "/")
	nb := strings.TrimSuffix(strings.ReplaceAll(filepath.Clean(b), `\`, "/"), "/")
	if goos == "windows" {
		return strings.EqualFold(na, nb)
	}
	return na == nb
}

// ShouldOfferPrompt decides whether to display the one-time interactive
// install/PATH prompt on startup. It checks both install-prompt.json and the
// live user PATH store (e.g. HKCU\Environment\Path on Windows) so double-clicking
// a downloaded copy after installing never prompts repeatedly.
func ShouldOfferPrompt(stateDir string, inPath bool, exePath string) bool {
	return shouldOfferPromptWithCheck(stateDir, inPath, exePath, isDirInUserPathOS)
}

func shouldOfferPromptWithCheck(stateDir string, inPath bool, exePath string, dirInUserPath func(string) bool) bool {
	if inPath || exePath == "" || HasDeclinedPrompt(stateDir) {
		return false
	}
	if skip, _ := IsTransientOrNonLocalPath(runtime.GOOS, exePath); skip {
		return false
	}
	if dir, err := DefaultInstallDir(); err == nil {
		target := TargetExecutable(dir, runtime.GOOS)
		if samePath(runtime.GOOS, exePath, target) {
			return false
		}
		_, targetErr := os.Stat(target)
		targetExists := targetErr == nil
		if dirInUserPath != nil && dirInUserPath(dir) && targetExists {
			return false
		}
		if HasInstalledPrompt(stateDir) && targetExists {
			return false
		}
	}
	return true
}

func CopyExecutable(src, dst string) (alreadySame bool, err error) {
	if samePath(runtime.GOOS, src, dst) {
		return true, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	in, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer in.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".shtech-connect-install-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}

	if err := os.Rename(tmpName, dst); err != nil {
		// On Windows, a running target binary can be renamed aside before replacement.
		backup := dst + ".old"
		_ = os.Remove(backup)
		if rErr := os.Rename(dst, backup); rErr != nil {
			return false, fmt.Errorf("replace %s: %w", dst, err)
		}
		if rErr := os.Rename(tmpName, dst); rErr != nil {
			_ = os.Rename(backup, dst)
			return false, fmt.Errorf("move new binary into %s: %w", dst, rErr)
		}
		_ = os.Remove(backup)
	}
	cleanup = false
	return false, nil
}

// Install copies exePath into the standard per-user directory and registers
// that directory on the user's PATH without requiring administrator privileges.
func Install(exePath string) (Result, error) {
	installDir, err := DefaultInstallDir()
	if err != nil {
		return Result{}, fmt.Errorf("locate install directory: %w", err)
	}
	dst := TargetExecutable(installDir, runtime.GOOS)
	alreadySame, err := CopyExecutable(exePath, dst)
	if err != nil {
		return Result{}, fmt.Errorf("install binary to %s: %w", dst, err)
	}
	pathUpdated, note, err := addDirToUserPathOS(installDir)
	if err != nil {
		return Result{
			InstallDir:       installDir,
			Executable:       dst,
			AlreadyInstalled: alreadySame,
		}, fmt.Errorf("update user PATH: %w", err)
	}
	return Result{
		InstallDir:       installDir,
		Executable:       dst,
		PathUpdated:      pathUpdated,
		AlreadyInstalled: alreadySame,
		NeedsNewShell:    pathUpdated,
		Note:             note,
	}, nil
}

// Uninstall removes the per-user install directory from PATH and deletes the
// installed executable (leaving unrelated files and Unix ~/.local/bin intact).
func Uninstall() (Result, error) {
	installDir, err := DefaultInstallDir()
	if err != nil {
		return Result{}, fmt.Errorf("locate install directory: %w", err)
	}
	dst := TargetExecutable(installDir, runtime.GOOS)
	pathUpdated, note, err := removeDirFromUserPathOS(installDir)
	if err != nil {
		return Result{InstallDir: installDir, Executable: dst}, fmt.Errorf("remove from user PATH: %w", err)
	}
	if _, statErr := os.Stat(dst); statErr == nil {
		if rmErr := os.Remove(dst); rmErr != nil {
			backup := dst + ".old"
			_ = os.Remove(backup)
			if renErr := os.Rename(dst, backup); renErr != nil {
				return Result{InstallDir: installDir, Executable: dst, PathUpdated: pathUpdated}, fmt.Errorf("remove %s: %w", dst, rmErr)
			}
		}
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(installDir) // Only succeeds when empty.
	}
	return Result{
		InstallDir:    installDir,
		Executable:    dst,
		PathUpdated:   pathUpdated,
		NeedsNewShell: pathUpdated,
		Note:          note,
	}, nil
}

// MergeWindowsPath appends dir to a raw semicolon-delimited Windows Path value
// while preserving unexpanded entries such as %USERPROFILE%\.cargo\bin verbatim.
func MergeWindowsPath(raw, dir string) (string, bool) {
	target := strings.TrimRight(strings.TrimSpace(dir), `\`)
	if target == "" {
		return raw, false
	}
	var parts []string
	found := false
	for _, entry := range strings.Split(raw, ";") {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if strings.EqualFold(strings.TrimRight(trimmed, `\`), target) {
			found = true
		}
		parts = append(parts, trimmed)
	}
	if found {
		return raw, false
	}
	parts = append(parts, target)
	return strings.Join(parts, ";"), true
}

// RemoveWindowsPath strips dir from a raw Windows Path value, preserving other entries verbatim.
func RemoveWindowsPath(raw, dir string) (string, bool) {
	target := strings.TrimRight(strings.TrimSpace(dir), `\`)
	if target == "" || strings.TrimSpace(raw) == "" {
		return raw, false
	}
	var kept []string
	changed := false
	for _, entry := range strings.Split(raw, ";") {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if strings.EqualFold(strings.TrimRight(trimmed, `\`), target) {
			changed = true
			continue
		}
		kept = append(kept, trimmed)
	}
	if !changed {
		return raw, false
	}
	return strings.Join(kept, ";"), true
}

// UpdateUnixProfileBlock idempotently appends a marked PATH export block.
func UpdateUnixProfileBlock(content, exportExpr string) (string, bool) {
	if strings.Contains(content, unixBlockStart) {
		return content, false
	}
	block := fmt.Sprintf("\n%s\n%s\n%s\n", unixBlockStart, exportExpr, unixBlockEnd)
	if content == "" {
		return strings.TrimPrefix(block, "\n"), true
	}
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content + block, true
}

// RemoveUnixProfileBlock strips the marked shtech-connect PATH block cleanly.
func RemoveUnixProfileBlock(content string) (string, bool) {
	start := strings.Index(content, unixBlockStart)
	if start < 0 {
		return content, false
	}
	end := strings.Index(content[start:], unixBlockEnd)
	if end < 0 {
		return content, false
	}
	end += start + len(unixBlockEnd)
	if end < len(content) && content[end] == '\n' {
		end++
	}
	// Collapse one leading blank line introduced by UpdateUnixProfileBlock.
	if start > 0 && content[start-1] == '\n' {
		start--
	}
	return content[:start] + content[end:], true
}
