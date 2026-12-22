//go:build darwin

package sysproxy

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"

	"github.com/mythologyli/zju-connect/internal/shtech/config"
)

func activeService() (string, error) {
	out, err := exec.Command("networksetup", "-listallnetworkservices").Output()
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n")[1:] {
		svc := strings.TrimSpace(line)
		if svc != "" && !strings.HasPrefix(svc, "*") {
			if svc == "Wi-Fi" || svc == "Ethernet" {
				return svc, nil
			}
		}
	}
	for _, line := range strings.Split(string(out), "\n")[1:] {
		svc := strings.TrimSpace(line)
		if svc != "" && !strings.HasPrefix(svc, "*") {
			return svc, nil
		}
	}
	return "", fmt.Errorf("no active macOS network service found")
}

func queryService(svc string) State {
	st := State{Service: svc}
	if out, err := exec.Command("networksetup", "-getwebproxy", svc).Output(); err == nil {
		var server, port string
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "Enabled: Yes") {
				st.Enabled = true
			} else if strings.HasPrefix(line, "Server: ") {
				server = strings.TrimSpace(strings.TrimPrefix(line, "Server: "))
			} else if strings.HasPrefix(line, "Port: ") {
				port = strings.TrimSpace(strings.TrimPrefix(line, "Port: "))
			}
		}
		if server != "" && port != "" {
			st.Server = net.JoinHostPort(server, port)
		}
	}
	if out, err := exec.Command("networksetup", "-getproxybypassdomains", svc).Output(); err == nil {
		domains := strings.Fields(string(out))
		st.Override = strings.Join(domains, ";")
	}
	if out, err := exec.Command("networksetup", "-getautoproxyurl", svc).Output(); err == nil {
		var autoURL string
		autoEnabled := false
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "URL: ") {
				autoURL = strings.TrimSpace(strings.TrimPrefix(line, "URL: "))
			} else if strings.HasPrefix(line, "Enabled: Yes") {
				autoEnabled = true
			}
		}
		if autoEnabled && autoURL != "" && autoURL != "(null)" {
			st.AutoConfigURL = autoURL
		}
	}
	return st
}

func currentOS() (State, error) {
	svc, err := activeService()
	if err != nil {
		return State{}, err
	}
	return queryService(svc), nil
}

func applyOS(prevFile, httpBind, bypass string) (bool, State, error) {
	svc, err := activeService()
	if err != nil {
		return false, State{}, err
	}
	prev := queryService(svc)
	if _, err := os.Stat(prevFile); os.IsNotExist(err) {
		raw, _ := json.Marshal(prev)
		_ = config.WriteFileAtomic(prevFile, raw, 0o600)
	}
	host, port, err := net.SplitHostPort(httpBind)
	if err != nil {
		return false, prev, err
	}
	if err := exec.Command("networksetup", "-setwebproxy", svc, host, port).Run(); err != nil {
		return false, prev, err
	}
	_ = exec.Command("networksetup", "-setsecurewebproxy", svc, host, port).Run()
	_ = exec.Command("networksetup", "-setwebproxystate", svc, "on").Run()
	_ = exec.Command("networksetup", "-setsecurewebproxystate", svc, "on").Run()
	_ = exec.Command("networksetup", "-setautoproxystate", svc, "off").Run()
	bypassArgs := []string{"-setproxybypassdomains", svc}
	for _, item := range strings.Split(bypass, ";") {
		item = strings.TrimSpace(item)
		if item != "" && item != "<local>" {
			bypassArgs = append(bypassArgs, item)
		}
	}
	_ = exec.Command("networksetup", bypassArgs...).Run()
	return true, prev, nil
}

func applyPACOS(prevFile, pacURL string) (bool, State, error) {
	svc, err := activeService()
	if err != nil {
		return false, State{}, err
	}
	prev := queryService(svc)
	if _, err := os.Stat(prevFile); os.IsNotExist(err) {
		raw, _ := json.Marshal(prev)
		_ = config.WriteFileAtomic(prevFile, raw, 0o600)
	}
	if !prev.Enabled && prev.AutoConfigURL == pacURL {
		return false, prev, nil
	}
	if err := exec.Command("networksetup", "-setautoproxyurl", svc, pacURL).Run(); err != nil {
		return false, prev, err
	}
	_ = exec.Command("networksetup", "-setautoproxystate", svc, "on").Run()
	_ = exec.Command("networksetup", "-setwebproxystate", svc, "off").Run()
	_ = exec.Command("networksetup", "-setsecurewebproxystate", svc, "off").Run()
	return true, prev, nil
}

func restoreOS(prevFile string) (bool, error) {
	raw, err := os.ReadFile(prevFile)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	var prev State
	if err := json.Unmarshal(raw, &prev); err != nil {
		backup := config.MoveAsideCorrupt(prevFile)
		return false, fmt.Errorf("corrupt prev-proxy backup moved aside (%s): %w", backup, err)
	}
	svc := prev.Service
	if svc == "" {
		svc, err = activeService()
		if err != nil {
			return false, err
		}
	}
	if prev.Enabled && prev.Server != "" {
		if host, port, err := net.SplitHostPort(prev.Server); err == nil {
			_ = exec.Command("networksetup", "-setwebproxy", svc, host, port).Run()
			_ = exec.Command("networksetup", "-setsecurewebproxy", svc, host, port).Run()
			_ = exec.Command("networksetup", "-setwebproxystate", svc, "on").Run()
			_ = exec.Command("networksetup", "-setsecurewebproxystate", svc, "on").Run()
		}
	} else {
		_ = exec.Command("networksetup", "-setwebproxystate", svc, "off").Run()
		_ = exec.Command("networksetup", "-setsecurewebproxystate", svc, "off").Run()
	}
	if prev.AutoConfigURL != "" {
		_ = exec.Command("networksetup", "-setautoproxyurl", svc, prev.AutoConfigURL).Run()
		_ = exec.Command("networksetup", "-setautoproxystate", svc, "on").Run()
	} else {
		_ = exec.Command("networksetup", "-setautoproxystate", svc, "off").Run()
	}
	_ = os.Remove(prevFile)
	return true, nil
}

func disableTargetIfMatchesOS(httpBind, pacURL string) (bool, error) {
	svc, err := activeService()
	if err != nil {
		return false, err
	}
	cur := queryService(svc)
	matchGlobal := httpBind != "" && cur.Enabled && cur.Server == httpBind
	matchPAC := pacURL != "" && cur.AutoConfigURL == pacURL
	if !matchGlobal && !matchPAC {
		return false, nil
	}
	if matchGlobal {
		_ = exec.Command("networksetup", "-setwebproxystate", svc, "off").Run()
		_ = exec.Command("networksetup", "-setsecurewebproxystate", svc, "off").Run()
	}
	if matchPAC {
		_ = exec.Command("networksetup", "-setautoproxystate", svc, "off").Run()
	}
	return true, nil
}
