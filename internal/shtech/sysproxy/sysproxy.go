package sysproxy

type State struct {
	Enabled       bool   `json:"enabled"`
	Server        string `json:"server,omitempty"`
	Override      string `json:"override,omitempty"`
	AutoConfigURL string `json:"auto_config_url,omitempty"`
	Service       string `json:"service,omitempty"`
}

func Current() (State, error) {
	return currentOS()
}

func Apply(prevFile, httpBind, bypass string) (changed bool, prev State, err error) {
	return applyOS(prevFile, httpBind, bypass)
}

func ApplyPAC(prevFile, pacURL string) (changed bool, prev State, err error) {
	return applyPACOS(prevFile, pacURL)
}

func Restore(prevFile string) (restored bool, err error) {
	return restoreOS(prevFile)
}

// DisableIfMatches turns off the system HTTP/HTTPS proxy only when it is still
// pointing at httpBind, ensuring stuck proxies can be cleared even if prev-proxy.json
// is missing or corrupted after a hard crash.
func DisableIfMatches(httpBind string) (disabled bool, err error) {
	return disableTargetIfMatchesOS(httpBind, "")
}

// DisableTargetIfMatches clears either a stuck global HTTP proxy matching httpBind
// or a stuck PAC AutoConfigURL matching pacURL without touching external proxies.
func DisableTargetIfMatches(httpBind, pacURL string) (disabled bool, err error) {
	return disableTargetIfMatchesOS(httpBind, pacURL)
}
