package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Report is what Home Assistant receives.
type Report struct {
	Version  int    `json:"version"`
	Agent    string `json:"agent"`
	HostID   string `json:"host_id"`
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Interval int    `json:"interval"`
	GPUs     []GPU  `json:"gpus"`
}

var client = &http.Client{
	Timeout: 10 * time.Second,
	// Following a redirect would turn the report into an empty request
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// send never puts the address in an error, because it works like a password.
// It returns the version that Home Assistant wants the agent to have, if it says.
func send(ctx context.Context, address string, report Report) (string, error) {
	body, err := json.Marshal(report)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("the address isn't valid")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return "", fmt.Errorf("can't reach Home Assistant: %w", err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return "", errors.New("the address redirects somewhere else. If Home Assistant uses HTTPS, start the address with https://")
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Home Assistant answered with %s", resp.Status)
	}
	// Home Assistant also answers 200 to addresses it doesn't know
	var result struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if json.Unmarshal(answer, &result) != nil || !result.OK {
		return "", errors.New("Home Assistant doesn't accept this address. Check that GPU Usage is set up there, that the address is complete, and that this computer is on the same network")
	}
	return result.Version, nil
}

func checkAddress(address string) (string, error) {
	address = strings.TrimSpace(address)
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("the address must start with http:// or https://")
	}
	if _, id, ok := strings.Cut(u.Path, "/api/webhook/"); !ok || id == "" {
		return "", errors.New("that isn't the address from the GPU Usage integration. It contains /api/webhook/")
	}
	return address, nil
}
