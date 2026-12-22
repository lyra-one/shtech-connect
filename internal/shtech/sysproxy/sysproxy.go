package sysproxy

type State struct {
	Enabled  bool   `json:"enabled"`
	Server   string `json:"server,omitempty"`
	Override string `json:"override,omitempty"`
	Service  string `json:"service,omitempty"`
}

func Current() (State, error) {
	return currentOS()
}

func Apply(prevFile, httpBind, bypass string) (changed bool, prev State, err error) {
	return applyOS(prevFile, httpBind, bypass)
}

func Restore(prevFile string) (restored bool, err error) {
	return restoreOS(prevFile)
}

// DisableIfMatches turns off the system HTTP/HTTPS proxy only when it is still
// pointing at httpBind, ensuring stuck proxies can be cleared even if prev-proxy.json
// is missing or corrupted after a hard crash.
func DisableIfMatches(httpBind string) (disabled bool, err error) {
	return disableIfMatchesOS(httpBind)
}
