package main

import (
	"errors"
	"os"
	"path/filepath"
)

const unitPath = "/etc/systemd/system/gpu-usage-agent.service"

// Runs as root to see how much every user's programs use the GPU.
const unit = `[Unit]
Description=GPU Usage agent for Home Assistant
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=` + programPath + ` run
Restart=always
RestartSec=10
NoNewPrivileges=yes
ProtectSystem=full
ReadWritePaths=/usr/local/bin
StateDirectory=gpu-usage-agent
ProtectHome=yes
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
`

func configPath() string { return "/etc/gpu-usage-agent/config.json" }
func statePath() string  { return "/var/lib/gpu-usage-agent/update.json" }

func installService(c Config) error {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return errors.New("this system doesn't use systemd, so the agent can't be set up to start by itself")
	}
	if err := saveConfig(c); err != nil {
		return err
	}
	if err := copyBinary(); err != nil {
		return err
	}
	if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
		return err
	}
	if err := command("systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := command("systemctl", "enable", "gpu-usage-agent"); err != nil {
		return err
	}
	return command("systemctl", "restart", "gpu-usage-agent")
}

func removeService() error {
	if _, err := os.Stat(unitPath); err == nil {
		if err := command("systemctl", "disable", "--now", "gpu-usage-agent"); err != nil {
			return err
		}
	}
	if err := removeFiles(append(updateFiles(), unitPath, configPath(), programPath)...); err != nil {
		return err
	}
	os.Remove(filepath.Dir(configPath()))
	os.Remove(filepath.Dir(statePath()))
	command("systemctl", "daemon-reload")
	return nil
}
