package main

import (
	"context"
	"fmt"
	"math"
	"sort"
)

// GPU is one graphics processor. Usage is nil when it can't be read.
type GPU struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Usage *float64 `json:"usage"`
}

// Reader reads every GPU in this computer. Some systems only offer counters
// that grow over time, so the first read may have no usage yet.
type Reader interface {
	Read(ctx context.Context) ([]GPU, error)
}

// percent limits a value to 0-100 and rounds it to one decimal.
func percent(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	v = math.Round(math.Max(0, math.Min(100, v))*10) / 10
	return &v
}

func higher(a, b *float64) *float64 {
	if a == nil {
		return b
	}
	if b == nil || *a >= *b {
		return a
	}
	return b
}

// tidy puts the GPUs in a fixed order and numbers the ones with the same name.
func tidy(gpus []GPU) []GPU {
	out := append([]GPU{}, gpus...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	seen := map[string]int{}
	for i := range out {
		if out[i].Name == "" {
			out[i].Name = "GPU"
		}
		seen[out[i].Name]++
		if n := seen[out[i].Name]; n > 1 {
			out[i].Name = fmt.Sprintf("%s (%d)", out[i].Name, n)
		}
	}
	return out
}
