package plugin

import (
	"os"
	"path/filepath"
)

// CacheDir is where orc keeps downloaded plugins and compiled code:
// $ORC_CACHE_DIR, else $XDG_CACHE_HOME/orc, else ~/.cache/orc.
func CacheDir() (string, error) {
	if dir := os.Getenv("ORC_CACHE_DIR"); dir != "" {
		return dir, nil
	}

	if dir := os.Getenv("XDG_CACHE_HOME"); dir != "" {
		return filepath.Join(dir, "orc"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".cache", "orc"), nil
}

// ConfigDir is where orc reads user settings such as credentials:
// $XDG_CONFIG_HOME/orc, else ~/.config/orc.
func ConfigDir() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "orc"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".config", "orc"), nil
}
