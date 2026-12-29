package main

import (
	"strconv"
	"strings"
	"time"
)

// The Linux kernel reports GPU time per open device file in /proc/<pid>/fdinfo:
// https://docs.kernel.org/gpu/drm-usage-stats.html

type engine struct {
	busy     uint64 // nanoseconds, or cycles when total is set
	total    uint64
	cycles   bool
	hasTotal bool
	capacity uint64
}

type drmClient struct {
	driver, pdev, id string
	engines          map[string]*engine
}

func parseFdinfo(text string) drmClient {
	c := drmClient{engines: map[string]*engine{}}
	get := func(name string) *engine {
		if c.engines[name] == nil {
			c.engines[name] = &engine{capacity: 1}
		}
		return c.engines[name]
	}
	capacity := map[string]uint64{}
	for line := range strings.SplitSeq(text, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || !strings.HasPrefix(key, "drm-") {
			continue
		}
		value = strings.TrimSpace(value)
		number, _, _ := strings.Cut(value, " ")
		n, err := strconv.ParseUint(number, 10, 64)
		switch {
		case key == "drm-driver":
			c.driver = value
		case key == "drm-pdev":
			c.pdev = strings.ToLower(value)
		case key == "drm-client-id":
			c.id = value
		case err != nil:
		case strings.HasPrefix(key, "drm-engine-capacity-"):
			capacity[key[len("drm-engine-capacity-"):]] = n
		case strings.HasPrefix(key, "drm-engine-"):
			get(key[len("drm-engine-"):]).busy = n
		case strings.HasPrefix(key, "drm-total-cycles-"):
			e := get(key[len("drm-total-cycles-"):])
			e.total, e.hasTotal = n, true
		case strings.HasPrefix(key, "drm-cycles-"):
			name := key[len("drm-cycles-"):]
			// Some drivers report time as well, which needs no conversion
			if e := c.engines[name]; e == nil || e.hasTotal {
				e = get(name)
				e.busy, e.cycles = n, true
			}
		}
	}
	for name, e := range c.engines {
		if capacity[name] > 0 {
			e.capacity = capacity[name]
		}
		// Cycles mean nothing without the total to compare with
		if e.cycles != e.hasTotal {
			delete(c.engines, name)
		}
	}
	return c
}

type clientKey struct{ gpu, client string }

type engineKey struct{ gpu, engine string }

// drmTracker turns growing counters into the usage since the last update.
type drmTracker struct {
	last   time.Time
	ready  bool // there are two updates to compare
	busy   map[clientKey]map[string]uint64
	totals map[engineKey]uint64
}

// update takes what is open now, by GPU. GPUs whose clients report no engines
// are missing from the result, as is everything on the first call.
func (t *drmTracker) update(now time.Time, clients map[clientKey]drmClient) map[string]*float64 {
	busy := map[clientKey]map[string]uint64{}
	totals := map[engineKey]uint64{}
	share := map[engineKey]float64{}
	elapsed := float64(now.Sub(t.last).Nanoseconds())
	first := t.busy == nil || elapsed <= 0
	for key, c := range clients {
		busy[key] = map[string]uint64{}
		for name, e := range c.engines {
			busy[key][name] = e.busy
			ek := engineKey{key.gpu, name}
			if e.hasTotal {
				totals[ek] = max(totals[ek], e.total)
			}
			if first {
				continue
			}
			// A client that wasn't there last time started from zero
			before := t.busy[key][name]
			share[ek] += 0
			if e.busy <= before {
				continue
			}
			period := elapsed
			if e.hasTotal {
				last, ok := t.totals[ek]
				if !ok || e.total <= last {
					continue
				}
				period = float64(e.total - last)
			}
			share[ek] += min(float64(e.busy-before)/period/float64(e.capacity), 1)
		}
	}
	t.last, t.busy, t.totals, t.ready = now, busy, totals, !first
	usage := map[string]*float64{}
	for ek, s := range share {
		usage[ek.gpu] = higher(usage[ek.gpu], percent(s*100))
	}
	return usage
}
