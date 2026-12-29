package main

import (
	"context"
	"encoding/csv"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type nvidiaGPU struct {
	GPU
	pci string
}

// normalPCI turns "00000000:0A:00.0" into "0000:0a:00.0".
func normalPCI(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if domain, rest, ok := strings.Cut(s, ":"); ok && len(domain) == 8 {
		return domain[4:] + ":" + rest
	}
	return s
}

// queryNvidia asks nvidia-smi about every GPU, or only those at the given addresses.
func queryNvidia(ctx context.Context, tool string, only []string) ([]nvidiaGPU, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args := []string{
		"--query-gpu=uuid,pci.bus_id,name,utilization.gpu,utilization.encoder,utilization.decoder",
		"--format=csv,noheader,nounits",
	}
	if len(only) > 0 {
		args = append(args, "--id="+strings.Join(only, ","))
	}
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		if msg, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); msg != "" {
			return nil, errors.New("nvidia-smi: " + msg)
		}
		return nil, errors.New("nvidia-smi: " + err.Error())
	}
	return parseNvidia(string(out))
}

func parseNvidia(out string) ([]nvidiaGPU, error) {
	r := csv.NewReader(strings.NewReader(out))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	var gpus []nvidiaGPU
	for _, row := range rows {
		if len(row) < 6 || !strings.HasPrefix(row[0], "GPU-") {
			continue
		}
		g := nvidiaGPU{GPU{ID: strings.TrimSpace(row[0]), Name: strings.TrimSpace(row[2])}, normalPCI(row[1])}
		// The busiest part counts, as in Windows Task Manager, so video work shows up too
		for _, field := range row[3:6] {
			if v, err := strconv.ParseFloat(strings.TrimSpace(field), 64); err == nil {
				g.Usage = higher(g.Usage, percent(v))
			}
		}
		if !strings.HasPrefix(strings.ToUpper(g.Name), "NVIDIA") {
			g.Name = "NVIDIA " + g.Name
		}
		gpus = append(gpus, g)
	}
	return gpus, nil
}
