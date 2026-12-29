package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		from, to string
		want     bool
	}{
		{"0.1.0", "0.1.1", true}, {"0.1.9", "0.1.10", true}, {"0.9.0", "1.0.0", true},
		{"0.1.0", "0.1.1b5", true}, {"0.1.1b5", "0.1.1b12", true}, {"0.1.1b5", "0.1.1", true},
		{"0.1.1", "0.1.1b5", false}, {"0.1.1", "0.1.1", false}, {"0.2.0", "0.1.9", false},
		{"dev", "0.1.1", false}, {"0.1.0", "", false}, {"0.1.0", "None", false},
		{"0.1.0", "../../x", false}, {"0.1.0", "1.0.0\n", false}, {"0.1.0", "99999999999999999999.0.0", false},
	} {
		if newer(c.from, c.to) != c.want {
			t.Errorf("%s to %s: not %v", c.from, c.to, c.want)
		}
	}
}

func zipped(t *testing.T, name, text string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte(text))
	w.Close()
	return b.Bytes()
}

func TestUnpack(t *testing.T) {
	good := zipped(t, "gpu-usage-agent", strings.Repeat("program", 100))
	if p, err := unpack(good); err != nil || len(p) != 700 {
		t.Error(len(p), err)
	}
	damaged := bytes.Clone(good)
	damaged[50] ^= 0xff
	for name, data := range map[string][]byte{"empty": nil, "html": []byte("<html>"), "cut": good[:len(good)/2], "damaged": damaged, "other": zipped(t, "../gpu-usage-agent", "x")} {
		if _, err := unpack(data); err == nil {
			t.Error("accepted", name)
		}
	}
}

func TestUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as programs")
	}
	script := func(version string) string { return "#!/bin/sh\necho " + version + "\n" }
	files := map[string][]byte{}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		data, ok := files[strings.Split(r.URL.Path, "/")[1]]
		if !ok || !strings.HasSuffix(r.URL.Path, releaseFile(runtime.GOOS, runtime.GOARCH)) {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	defer server.Close()
	defer func(old string) { releases = old }(releases)
	releases = server.URL
	files["v2.0.0"] = zipped(t, "gpu-usage-agent", script("2.0.0"))
	files["v2.0.1"] = zipped(t, "gpu-usage-agent", script("1.5.0"))
	files["v2.0.2"] = zipped(t, "gpu-usage-agent", "not a program")

	dir := t.TempDir()
	self, _ := os.Executable()
	program := filepath.Join(dir, "agent")
	read := func(path string) string { data, _ := os.ReadFile(path); return string(data) }
	fresh := func(current string) *updater {
		return &updater{program: program, state: filepath.Join(dir, "state/update.json"), current: current}
	}
	// The running test stands in for the installed program
	reset := func() {
		os.RemoveAll(filepath.Join(dir, "state"))
		os.Remove(program)
		if err := os.Link(self, program); err != nil {
			if err := os.Symlink(self, program); err != nil {
				t.Fatal(err)
			}
		}
	}
	ctx := context.Background()

	reset()
	for _, wanted := range []string{"2.0.1", "2.0.2", "2.0.3"} {
		if err := fresh("1.0.0").update(ctx, wanted); err == nil || errors.Is(err, errRestart) {
			t.Error(wanted, err)
		}
		if !sameFile(self, program) {
			t.Fatal("replaced by", wanted)
		}
	}
	u := fresh("1.0.0")
	u.update(ctx, "2.0.3")
	requests = 0
	if err := u.update(ctx, "2.0.0"); err != nil || requests != 0 {
		t.Error("didn't wait after a problem", err)
	}

	if err := fresh("1.0.0").update(ctx, "2.0.0"); !errors.Is(err, errRestart) || read(program) != script("2.0.0") {
		t.Fatal(err)
	}
	// It works
	n := fresh("2.0.0")
	if err := n.started(); err != nil {
		t.Error(err)
	}
	n.confirm()
	if _, err := os.Stat(n.old()); err == nil || n.load() != (updateState{}) {
		t.Error("left over", n.load())
	}
	for range 10 {
		if err := fresh("2.0.0").started(); err != nil {
			t.Error("confirmed version", err)
		}
	}

	// It keeps stopping
	reset()
	fresh("1.0.0").update(ctx, "2.0.0")
	for range maxStarts {
		if err := fresh("2.0.0").started(); err != nil {
			t.Error(err)
		}
	}
	if err := fresh("2.0.0").started(); !errors.Is(err, errRestart) || !sameFile(self, program) {
		t.Error("didn't go back", err)
	}
	back := fresh("1.0.0")
	if err := back.started(); err != nil {
		t.Error(err)
	}
	back.confirm()
	requests = 0
	if err := back.update(ctx, "2.0.0"); err != nil || requests != 0 {
		t.Error("tried the broken version again", err)
	}
	files["v2.0.4"] = zipped(t, "gpu-usage-agent", script("2.0.4"))
	if err := back.update(ctx, "2.0.4"); !errors.Is(err, errRestart) {
		t.Error("skipped the fixed version", err)
	}
}
