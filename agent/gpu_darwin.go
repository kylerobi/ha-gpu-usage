package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"runtime"
	"time"
)

type macReader struct {
	names map[string]string
}

func newReader() Reader { return &macReader{} }

func (r *macReader) Read(ctx context.Context) ([]GPU, error) {
	if r.names == nil {
		r.names = map[string]string{}
		if runtime.GOARCH == "amd64" {
			out, _ := run(ctx, "/usr/sbin/system_profiler", "SPDisplaysDataType", "-json")
			r.names = parseDisplays(out)
		}
	}
	out, err := run(ctx, "/usr/sbin/ioreg", "-a", "-r", "-d", "1", "-c", "IOAccelerator")
	if err != nil {
		return nil, errors.New("ioreg: " + err.Error())
	}
	gpus, err := parseAccelerators(bytes.NewReader(out), r.names)
	return tidy(gpus), err
}

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

func readerNote() string { return "" }
