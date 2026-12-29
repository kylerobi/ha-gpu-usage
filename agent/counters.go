package main

import (
	"regexp"
	"strconv"
)

// Windows names its counters like
// pid_1234_luid_0x00000000_0x0000C5E2_phys_0_eng_3_engtype_VideoDecode
var gpuEngine = regexp.MustCompile(`(?i)^pid_\d+_luid_0x([0-9a-f]+)_0x([0-9a-f]+)_phys_(\d+)_eng_(\d+)`)

type engineTotals map[uint64]map[string]float64

// add counts one program's use of one engine.
func (t engineTotals) add(instance string, value float64) {
	m := gpuEngine.FindStringSubmatch(instance)
	if m == nil {
		return
	}
	high, err1 := strconv.ParseUint(m[1], 16, 32)
	low, err2 := strconv.ParseUint(m[2], 16, 32)
	if err1 != nil || err2 != nil {
		return
	}
	luid := high<<32 | low
	if t[luid] == nil {
		t[luid] = map[string]float64{}
	}
	t[luid][m[3]+"/"+m[4]] += max(value, 0)
}

// busiest returns the busiest engine's usage, which is what Task Manager shows.
func (t engineTotals) busiest(luid uint64) *float64 {
	usage := percent(0)
	for _, v := range t[luid] {
		usage = higher(usage, percent(v))
	}
	return usage
}
