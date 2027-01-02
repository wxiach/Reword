//go:build !windows && !darwin

package audio

func systemOutputVolume() (float64, bool, bool) {
	return 1.0, false, false
}

func SetDuckStateDir(string) {}
func DuckOtherApps()         {}
func UnduckOtherApps()       {}
func RecoverDuckedApps()     {}
