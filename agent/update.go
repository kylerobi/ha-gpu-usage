package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Home Assistant answers each report with the integration's version. An older
// agent then downloads that version from this repository's releases.
var releases = "https://github.com/kylerobi/ha-gpu-usage/releases/download"

const (
	updateRetry   = time.Hour
	maxStarts     = 3
	maxUpdateSize = 100 << 20
)

// errRestart ends the agent, so that the system starts the new version.
var errRestart = errors.New("restarting to finish an update")

var versionFormat = regexp.MustCompile(`^(\d{1,6})\.(\d{1,6})\.(\d{1,6})(?:b(\d{1,6}))?$`)

func parseVersion(s string) ([4]int, bool) {
	var v [4]int
	m := versionFormat.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	if m[4] == "" {
		v[3] = 1 << 30 // a release is newer than its betas
	}
	return v, true
}

// newer reports whether an update from one version to another makes sense.
// It never goes back, and never replaces a version somebody built themselves.
func newer(from, to string) bool {
	a, ok1 := parseVersion(from)
	b, ok2 := parseVersion(to)
	if !ok1 || !ok2 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return b[i] > a[i]
		}
	}
	return false
}

// releaseFile is the name scripts/build.sh gives this system's download.
func releaseFile(system, arch string) string {
	name := system
	switch {
	case system == "darwin" && arch == "arm64":
		name = "mac-apple-silicon"
	case system == "darwin":
		name = "mac-intel"
	case arch == "arm64":
		name += "-arm"
	}
	return "gpu-usage-agent-" + name + ".zip"
}

func download(ctx context.Context, address string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", address, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxUpdateSize+1))
	if err == nil && len(data) > maxUpdateSize {
		err = errors.New("the download is too big")
	}
	return data, err
}

// unpack returns the program in a release's zip file. Reading it to the end
// also checks that it isn't damaged.
func unpack(data []byte) ([]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, f := range archive.File {
		if f.Name != "gpu-usage-agent" && f.Name != "gpu-usage-agent.exe" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		program, err := io.ReadAll(io.LimitReader(r, maxUpdateSize+1))
		if err == nil && len(program) > maxUpdateSize {
			err = errors.New("the program is too big")
		}
		return program, err
	}
	return nil, errors.New("the download has no agent in it")
}

// updateState is kept while a new version hasn't proven itself yet.
type updateState struct {
	Version string `json:"version"`          // the version being tried
	Starts  int    `json:"starts"`           // how often it started
	Failed  string `json:"failed,omitempty"` // a version that kept stopping
}

type updater struct {
	program, state string
	current        string
	next           time.Time
	confirmed      bool
}

func newUpdater() *updater {
	return &updater{program: binaryPath(), state: statePath(), current: version}
}

func (u *updater) load() updateState {
	var s updateState
	if data, err := os.ReadFile(u.state); err == nil {
		json.Unmarshal(data, &s)
	}
	return s
}

func (u *updater) save(s updateState) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(u.state), 0o755); err != nil {
		return err
	}
	return os.WriteFile(u.state, data, 0o600)
}

func (u *updater) old() string { return u.program + ".old" }

// started counts the starts of a new version. If it keeps stopping, it puts the
// previous version back.
func (u *updater) started() error {
	s := u.load()
	if s.Version == "" || s.Version != u.current {
		return nil
	}
	if s.Starts++; s.Starts <= maxStarts {
		return u.save(s)
	}
	if _, err := os.Stat(u.old()); err != nil {
		return u.save(updateState{})
	}
	log.Printf("Version %s keeps stopping, going back to the previous one", u.current)
	if err := u.save(updateState{Failed: u.current}); err != nil {
		return err
	}
	bad := u.program + ".bad"
	os.Remove(bad)
	if err := os.Rename(u.program, bad); err != nil {
		return err
	}
	if err := os.Rename(u.old(), u.program); err != nil {
		return errors.Join(err, os.Rename(bad, u.program))
	}
	return errRestart
}

// confirm accepts the running version, after it has worked for a while.
func (u *updater) confirm() {
	if u.confirmed {
		return
	}
	u.confirmed = true
	os.Remove(u.old())
	os.Remove(u.program + ".bad")
	if s := u.load(); s.Version != "" {
		u.save(updateState{Failed: s.Failed})
	}
}

// update installs the wanted version. It returns errRestart when that worked.
func (u *updater) update(ctx context.Context, wanted string) error {
	if !newer(u.current, wanted) || time.Now().Before(u.next) || u.load().Failed == wanted {
		return nil
	}
	u.next = time.Now().Add(updateRetry)
	if self, err := os.Executable(); err != nil || !sameFile(self, u.program) {
		return nil // started by hand from another folder
	}
	log.Printf("Updating from %s to %s", u.current, wanted)
	data, err := download(ctx, releases+"/v"+wanted+"/"+releaseFile(runtime.GOOS, runtime.GOARCH))
	if err != nil {
		return err
	}
	program, err := unpack(data)
	if err != nil {
		return err
	}
	if err := u.replace(ctx, program, wanted); err != nil {
		return err
	}
	return errRestart
}

// replace swaps the program, after checking that the new one runs here.
func (u *updater) replace(ctx context.Context, program []byte, wanted string) error {
	fresh := u.program + ".new"
	if runtime.GOOS == "windows" {
		fresh = strings.TrimSuffix(u.program, ".exe") + ".new.exe"
	}
	os.Remove(fresh)
	if err := os.WriteFile(fresh, program, 0o755); err != nil {
		return err
	}
	defer os.Remove(fresh)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, fresh, "version").Output()
	if err != nil {
		return fmt.Errorf("the new version doesn't run here: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != wanted {
		return fmt.Errorf("the download is version %q instead of %s", got, wanted)
	}
	if err := u.save(updateState{Version: wanted}); err != nil {
		return err
	}
	// Windows can't overwrite a running program, but it can rename it
	os.Remove(u.old())
	if err := os.Rename(u.program, u.old()); err != nil {
		return err
	}
	if err := os.Rename(fresh, u.program); err != nil {
		return errors.Join(err, os.Rename(u.old(), u.program))
	}
	return nil
}

func sameFile(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

// updateFiles lists what an update can leave behind.
func updateFiles() []string {
	return []string{statePath(), binaryPath() + ".old", binaryPath() + ".bad"}
}
