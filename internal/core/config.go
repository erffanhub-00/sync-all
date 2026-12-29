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
		return fmt.Errorf("please type the path of your projects folder, for example E:\\projects")
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("that folder does not exist: %s — check the path and try again", abs)
	}
	lower := strings.ToLower(abs)
	if runtime.GOOS == "windows" {
		for _, bad := range []string{`\windows`, `\program files`, `\program files (x86)`, `\programdata`} {
			if strings.Contains(lower, bad) {
				return fmt.Errorf("that is a Windows system folder, so sync-all will not use it: %s — pick your projects folder instead", abs)
			}
		}
		if len(abs) <= 3 {
			return fmt.Errorf("that is the root of a drive; pick the projects folder itself instead")
		}
	} else {
		for _, bad := range []string{"/", "/usr", "/etc", "/bin", "/sbin", "/var", "/system"} {
			if lower == bad || strings.HasPrefix(lower, bad+"/") && bad != "/" {
				return fmt.Errorf("that is a system folder, so sync-all will not use it: %s — pick your projects folder instead", abs)
			}
		}
	}
	probe, err := os.CreateTemp(abs, ".sync-all-write-test-*")
	if err != nil {
		return fmt.Errorf("sync-all cannot write in that folder: %s — pick a folder you own", abs)
	}
	name := probe.Name()
	probe.Close()
	os.Remove(name)
	return nil
}
