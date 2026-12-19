package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Config is ~/.config/pocketdeskmkd/config.json (mode 0600).
type Config struct {
	BotToken    string `json:"bot_token"`
	ProjectsDir string `json:"projects_dir"`
	OwnerID     int64  `json:"owner_id"`
	Cols        int    `json:"cols,omitempty"`
	Rows        int    `json:"rows,omitempty"`

	projectsReal string // ProjectsDir with symlinks resolved
}

var errNoToken = errors.New("bot_token is empty")

func configDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "pocketdeskmkd"), nil
}

func loadConfig(path string) (*Config, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &Config{}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.BotToken == "" {
		return c, errNoToken // setup asks for one
	}
	if !filepath.IsAbs(c.ProjectsDir) {
		return nil, fmt.Errorf("%s: projects_dir must be an absolute path", path)
	}
	c.projectsReal, err = filepath.EvalSymlinks(c.ProjectsDir)
	if err != nil {
		return nil, fmt.Errorf("projects_dir: %w", err)
	}
	if c.Cols <= 0 {
		c.Cols = 80
	}
	if c.Rows <= 0 {
		c.Rows = 40
	}
	return c, nil
}

func saveConfig(path string, c *Config) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
