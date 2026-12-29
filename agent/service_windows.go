package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const serviceName = "GPUUsageAgent"

func dataDir() string    { return filepath.Join(os.Getenv("ProgramData"), "GPU Usage Agent") }
func configPath() string { return filepath.Join(dataDir(), "config.json") }
func statePath() string  { return filepath.Join(dataDir(), "update.json") }
func logPath() string    { return filepath.Join(dataDir(), "agent.log") }
func binaryPath() string {
	return filepath.Join(os.Getenv("ProgramFiles"), "GPU Usage Agent", "gpu-usage-agent.exe")
}

func needAdmin() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("open PowerShell or Terminal as administrator and run this again")
	}
	return nil
}

// protect lets only administrators and the system read the settings.
func protect(dir string) error {
	out, err := exec.Command("icacls", dir, "/inheritance:r", "/grant:r",
		"*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F").CombinedOutput()
	if err != nil {
		return fmt.Errorf("protecting the settings: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func stopService(s *mgr.Service) error {
	status, err := s.Query()
	if err != nil || status.State == svc.Stopped {
		return err
	}
	s.Control(svc.Stop)
	for range 40 {
		if status, err = s.Query(); err != nil || status.State == svc.Stopped {
			return err
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("the old agent doesn't stop. Restart the computer and try again")
}

func copyBinary() error {
	self, err := os.Executable()
	if err != nil || strings.EqualFold(self, binaryPath()) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(binaryPath()), 0o755); err != nil {
		return err
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(binaryPath())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func installService(c Config) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err == nil {
		if err := stopService(s); err != nil {
			s.Close()
			return err
		}
	}
	if err := errors.Join(saveConfig(c), copyBinary()); err != nil {
		if s != nil {
			s.Close()
		}
		return err
	}
	if s == nil {
		s, err = m.CreateService(serviceName, binaryPath(), mgr.Config{
			StartType:   mgr.StartAutomatic,
			DisplayName: "GPU Usage agent",
			Description: "Sends how busy each GPU is to Home Assistant.",
		}, "run", "service")
		if err != nil {
			return err
		}
	}
	defer s.Close()
	restart := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: 10 * time.Second}
	if err := errors.Join(
		s.SetRecoveryActions([]mgr.RecoveryAction{restart, restart, restart}, 86400),
		s.SetRecoveryActionsOnNonCrashFailures(true),
	); err != nil {
		fmt.Println("Warning: the agent won't restart by itself after a problem:", err)
	}
	return s.Start()
}

func removeService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if s, err := m.OpenService(serviceName); err == nil {
		defer s.Close()
		if err := errors.Join(stopService(s), s.Delete()); err != nil {
			return err
		}
	}
	for _, path := range append(updateFiles(), configPath(), logPath(), dataDir()) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// Windows can't delete a program while it runs. The service takes a moment
	// to end, and this may be the installed program itself.
	for range 10 {
		if err := os.Remove(binaryPath()); err == nil || errors.Is(err, os.ErrNotExist) {
			os.Remove(filepath.Dir(binaryPath()))
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Println("You can delete this folder now:", filepath.Dir(binaryPath()))
	return nil
}

type service struct {
	run func(context.Context) error
}

func (s *service) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.run(ctx) }()
	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- running
	for {
		select {
		case err := <-done:
			if err != nil {
				log.Print(err)
				return false, 1
			}
			return false, 0
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				status <- running
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
			}
		}
	}
}

func runService(run func(context.Context) error) error {
	if len(os.Args) < 3 || os.Args[2] != "service" {
		return runInForeground(run)
	}
	// Only the last run's problems matter, so each start begins a new file
	if f, err := os.Create(logPath()); err == nil {
		defer f.Close()
		log.SetOutput(f)
	}
	return svc.Run(serviceName, &service{run})
}
