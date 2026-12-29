package main

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func show(g *float64) string {
	if g == nil {
		return "nil"
	}
	return fmt.Sprint(*g)
}

func TestParseNvidia(t *testing.T) {
	out := "GPU-aaa, 00000000:0A:00.0, NVIDIA GeForce RTX 3080, 12, 0, 40\r\n" +
		"GPU-bbb, 00000000:0B:00.0, Tesla K80, [N/A], [Not Supported], [N/A]\n" +
		"No devices were found\n\nGPU-short, 1\n"
	gpus, err := parseNvidia(out)
	if err != nil || len(gpus) != 2 {
		t.Fatal(gpus, err)
	}
	if gpus[0].pci != "0000:0a:00.0" || show(gpus[0].Usage) != "40" || gpus[0].Name != "NVIDIA GeForce RTX 3080" {
		t.Error(gpus[0])
	}
	if gpus[1].Usage != nil || gpus[1].Name != "NVIDIA Tesla K80" {
		t.Error(gpus[1])
	}
}

func i915(id string, render, video uint64) drmClient {
	return parseFdinfo(fmt.Sprintf("pos:\t0\ndrm-driver:\ti915\ndrm-client-id:\t%s\ndrm-pdev:\t0000:00:02.0\n"+
		"drm-engine-render:\t%d ns\ndrm-engine-video:\t%d ns\ndrm-engine-capacity-video:\t2\n", id, render, video))
}

func xe(id string, cycles, total uint64) drmClient {
	return parseFdinfo(fmt.Sprintf("drm-driver:\txe\ndrm-client-id:\t%s\ndrm-pdev:\t0000:03:00.0\n"+
		"drm-cycles-rcs:\t%d\ndrm-total-cycles-rcs:\t%d\ndrm-engine-capacity-ccs:\t4\n", id, cycles, total))
}

func TestTracker(t *testing.T) {
	const s = uint64(time.Second)
	now := time.Now()
	a, b, c := clientKey{"igpu", "1"}, clientKey{"igpu", "2"}, clientKey{"arc", "1"}
	var tr drmTracker
	if u := tr.update(now, map[clientKey]drmClient{a: i915("1", 50*s, 0), c: xe("1", 100, 1000)}); len(u) != 0 {
		t.Error("first update has usage", u)
	}
	step := func(clients map[clientKey]drmClient) map[string]*float64 {
		now = now.Add(10 * time.Second)
		return tr.update(now, clients)
	}
	// Render: 2 s from one program and 1 s from a new one. Video: 8 s over two engines
	u := step(map[clientKey]drmClient{a: i915("1", 52*s, 8*s), b: i915("2", s, 0), c: xe("1", 350, 2000)})
	if show(u["igpu"]) != "40" || show(u["arc"]) != "25" {
		t.Error(show(u["igpu"]), show(u["arc"]))
	}
	// A program ended, and a counter went backwards
	u = step(map[clientKey]drmClient{a: i915("1", 51*s, 8*s), c: xe("1", 350, 2000)})
	if show(u["igpu"]) != "0" || show(u["arc"]) != "0" {
		t.Error(show(u["igpu"]), show(u["arc"]))
	}
	// More than possible is limited to 100
	u = step(map[clientKey]drmClient{a: i915("1", 500*s, 8*s), b: i915("2", 500*s, 0)})
	if show(u["igpu"]) != "100" || u["arc"] != nil {
		t.Error(show(u["igpu"]), show(u["arc"]))
	}
}

func TestFdinfoWithoutEngines(t *testing.T) {
	for _, text := range []string{"", "pos:\t0\nflags:\t02\n", "drm-driver:\tamdgpu\n", "drm-driver:\txe\ndrm-cycles-rcs:\t5\n", "drm-engine-render:\tjunk\n"} {
		if c := parseFdinfo(text); len(c.engines) != 0 {
			t.Errorf("%q: %v", text, c.engines)
		}
	}
	// Panfrost reports both time and cycles, without totals
	c := parseFdinfo("drm-driver:\tpanfrost\ndrm-engine-fragment:\t99 ns\ndrm-cycles-fragment:\t7\ndrm-maxfreq-fragment:\t8 Hz\n")
	if e := c.engines["fragment"]; e == nil || e.busy != 99 || e.cycles {
		t.Error(c.engines)
	}
}

const ioregSample = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><array>
<dict><key>IOClass</key><string>AGXAcceleratorG15X</string><key>model</key><string>Apple M3 Pro</string>
<key>AGCInfo</key><dict><key>fLastSubmissionPID</key><integer>411</integer></dict><key>Empty</key><dict/><key>On</key><true/>
<key>IORegistryEntryChildren</key><array><dict><key>model</key><string>no</string></dict></array>
<key>PerformanceStatistics</key><dict><key>Tiler Utilization %</key><integer>7</integer><key>Device Utilization %</key><integer>16</integer></dict></dict>
<dict><key>IOClass</key><string>IntelAccelerator</string><key>IOPCIPrimaryMatch</key><string>0x3E9B8086 0x3E9B8086&amp;0xffff</string>
<key>PerformanceStatistics</key><dict><key>Device Utilization %</key><integer>3</integer></dict></dict>
<dict><key>IOClass</key><string>AMDRadeonX6000</string><key>PerformanceStatistics</key><dict><key>GPU Activity(%)</key><integer>55</integer></dict></dict>
<dict><key>IOClass</key><string>NoStats</string></dict>
</array></plist>`

func TestAccelerators(t *testing.T) {
	names := parseDisplays([]byte(`{"SPDisplaysDataType":[{"sppci_model":"Intel UHD Graphics 630","spdisplays_device-id":"0x3e9b"},{"sppci_model":"Apple M1"}]}`))
	gpus, err := parseAccelerators(strings.NewReader(ioregSample), names)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, g := range gpus {
		got += g.ID + "|" + g.Name + "|" + show(g.Usage) + "\n"
	}
	want := "AGXAcceleratorG15X-1|Apple M3 Pro|16\nIntelAccelerator-1|Intel UHD Graphics 630|3\nAMDRadeonX6000-1|AMDRadeonX6000|55\n"
	if got != want {
		t.Error(got)
	}
	if gpus, err := parseAccelerators(strings.NewReader(""), nil); err != nil || gpus != nil {
		t.Error(gpus, err)
	}
	// Broken output gives an error or fewer GPUs, never a crash
	for i := range ioregSample {
		parseAccelerators(strings.NewReader(ioregSample[:i]), names)
	}
}

func TestEngineTotals(t *testing.T) {
	totals := engineTotals{}
	totals.add("pid_1_luid_0x00000000_0x0000C5E2_phys_0_eng_0_engtype_3D", 30)
	totals.add("pid_2_luid_0x00000000_0x0000C5E2_phys_0_eng_0_engtype_3D", 25.04)
	totals.add("pid_2_luid_0x00000000_0x0000C5E2_phys_0_eng_3_engtype_VideoDecode", 50)
	totals.add("pid_2_luid_0x00000001_0x0000C5E2_phys_0_eng_0_engtype_", 150)
	totals.add("pid_2_luid_0x00000001_0x0000C5E2_phys_0_eng_0_engtype_3D", -900)
	totals.add("_Total", 99)
	if len(totals) != 2 || show(totals.busiest(0xC5E2)) != "55" || show(totals.busiest(1<<32|0xC5E2)) != "100" || show(totals.busiest(5)) != "0" {
		t.Error(totals)
	}
}

func TestTidy(t *testing.T) {
	gpus := tidy([]GPU{{ID: "b", Name: "X"}, {ID: "c"}, {ID: "a", Name: "X"}})
	if gpus[0].ID != "a" || gpus[0].Name != "X" || gpus[1].Name != "X (2)" || gpus[2].Name != "GPU" {
		t.Error(gpus)
	}
}

func TestCheckAddress(t *testing.T) {
	if _, err := checkAddress(" http://homeassistant.local:8123/api/webhook/abc\n"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "homeassistant.local:8123/api/webhook/abc", "ftp://a/api/webhook/a", "http://a:8123", "http://a/api/webhook/", "http://[/api/webhook/a"} {
		if _, err := checkAddress(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func FuzzParsers(f *testing.F) {
	f.Add(ioregSample)
	f.Add("drm-engine-a:\t1 ns\ndrm-cycles-b: 2\ndrm-total-cycles-b: 9\ndrm-engine-capacity-b: 0")
	f.Fuzz(func(t *testing.T, s string) {
		parseNvidia(s)
		parseDisplays([]byte(s))
		parseAccelerators(strings.NewReader(s), nil)
		var tr drmTracker
		key := clientKey{"g", "1"}
		tr.update(time.Now(), map[clientKey]drmClient{key: parseFdinfo("drm-engine-a:\t0 ns\n")})
		for _, u := range tr.update(time.Now().Add(time.Second), map[clientKey]drmClient{key: parseFdinfo(s)}) {
			if u != nil && (*u < 0 || *u > 100) {
				t.Error(*u)
			}
		}
		engineTotals{}.add(s, rand.Float64())
	})
}
