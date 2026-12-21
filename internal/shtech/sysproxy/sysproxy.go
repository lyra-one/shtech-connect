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
