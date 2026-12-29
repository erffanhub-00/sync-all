package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Config is saved in the OS config directory, never beside the exe and
// never containing credentials.
type Config struct {
	Workspace string `json:"workspace"`
}

func configDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "sync-all")
	return dir, os.MkdirAll(dir, 0o755)
}

// LoadConfig returns the saved config, or a default suggesting the exe
// folder as the workspace.
func LoadConfig() (*Config, error) {
	dir, err := configDir()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err == nil {
		var c Config
		if json.Unmarshal(data, &c) == nil && c.Workspace != "" {
			return &c, nil
		}
	}
	exe, _ := os.Executable()
	return &Config{Workspace: filepath.Dir(exe)}, nil
}

func (c *Config) Save() error {
	dir, err := configDir()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "config.json"), append(data, '\n'), 0o644)
}

// ValidateWorkspace refuses system folders and non-writable targets.
func ValidateWorkspace(path string) error {
	abs, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil || abs == "" {
		return fmt.Errorf("enter a folder path")
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("folder does not exist: %s", abs)
	}
	lower := strings.ToLower(abs)
	if runtime.GOOS == "windows" {
		for _, bad := range []string{`\windows`, `\program files`, `\program files (x86)`, `\programdata`} {
			if strings.Contains(lower, bad) {
				return fmt.Errorf("refusing to use a system folder: %s", abs)
			}
		}
		if len(abs) <= 3 {
			return fmt.Errorf("pick the projects folder itself, not a drive root")
		}
	} else {
		for _, bad := range []string{"/", "/usr", "/etc", "/bin", "/sbin", "/var", "/system"} {
			if lower == bad || strings.HasPrefix(lower, bad+"/") && bad != "/" {
				return fmt.Errorf("refusing to use a system folder: %s", abs)
			}
		}
	}
	probe, err := os.CreateTemp(abs, ".sync-all-write-test-*")
	if err != nil {
		return fmt.Errorf("folder is not writable: %s", abs)
	}
	name := probe.Name()
	probe.Close()
	os.Remove(name)
	return nil
}
