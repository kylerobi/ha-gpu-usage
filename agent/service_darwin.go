package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	label     = "io.github.gpu-usage-agent"
	plistPath = "/Library/LaunchDaemons/" + label + ".plist"
	logPath   = "/var/log/gpu-usage-agent.log"
)

const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + label + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + programPath + `</string>
		<string>run</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>10</integer>
	<key>StandardErrorPath</key>
	<string>` + logPath + `</string>
</dict>
</plist>
`

func configPath() string { return "/usr/local/etc/gpu-usage-agent/config.json" }
func statePath() string  { return "/usr/local/etc/gpu-usage-agent/update.json" }

func installService(c Config) error {
	if err := saveConfig(c); err != nil {
		return err
	}
	if err := copyBinary(); err != nil {
		return err
	}
	// Downloads are marked, and macOS won't start a marked program by itself
	exec.Command("/usr/bin/xattr", "-d", "com.apple.quarantine", programPath).Run()
	if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
		return err
	}
	command("/bin/launchctl", "bootout", "system/"+label)
	// Stopping the old one can take a moment, and starting fails until then
	var err error
	for range 10 {
		if err = command("/bin/launchctl", "bootstrap", "system", plistPath); err == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return err
}

func removeService() error {
	command("/bin/launchctl", "bootout", "system/"+label)
	if err := removeFiles(append(updateFiles(), plistPath, configPath(), programPath, logPath)...); err != nil {
		return err
	}
	os.Remove(filepath.Dir(configPath()))
	return nil
}
