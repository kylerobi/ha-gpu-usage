package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Config is what "install" saves.
type Config struct {
	URL      string `json:"url"`
	HostID   string `json:"host_id"`
	Interval int    `json:"interval"`
	NoUpdate bool   `json:"no_update,omitempty"`
}

func loadConfig() (Config, error) {
	var c Config
	data, err := os.ReadFile(configPath())
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, errors.New("the settings file is damaged. Run install again")
	}
	if _, err := checkAddress(c.URL); err != nil || c.HostID == "" {
		return c, errors.New("the settings file is incomplete. Run install again")
	}
	c.Interval = min(max(c.Interval, minInterval), maxInterval)
	return c, nil
}

func saveConfig(c Config) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(configPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := protect(dir); err != nil {
		return err
	}
	// Written next to the old one first, so it's never half a file
	temp := configPath() + ".new"
	os.Remove(temp)
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, configPath())
}

func newHostID() string {
	id := make([]byte, 16)
	rand.Read(id)
	return hex.EncodeToString(id)
}
