package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeSystem struct {
	t    *testing.T
	root string
}

func (f fakeSystem) write(path, text string) {
	path = filepath.Join(f.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f fakeSystem) link(target, path string) {
	path = filepath.Join(f.root, path)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		f.t.Fatal(err)
	}
}

func (f fakeSystem) card(n int, address, driver, vendor, device string) {
	dir := "sys/devices/" + address
	f.write(dir+"/vendor", vendor+"\n")
	f.write(dir+"/device", device+"\n")
	f.write(dir+"/class", "0x030000\n")
	f.write(dir+"/power/runtime_status", "active\n")
	f.link("/x/drivers/"+driver, dir+"/driver")
	f.link(filepath.Join(f.root, dir), fmt.Sprintf("sys/class/drm/card%d/device", n))
	f.link(filepath.Join(f.root, dir), fmt.Sprintf("sys/class/drm/renderD%d/device", 128+n))
	f.link(filepath.Join(f.root, dir), "sys/bus/pci/drivers/"+driver+"/"+address)
}

func (f fakeSystem) open(pid, fd int, node, info string) {
	f.link("/dev/dri/"+node, fmt.Sprintf("proc/%d/fd/%d", pid, fd))
	f.write(fmt.Sprintf("proc/%d/fdinfo/%d", pid, fd), info)
}

func TestLinuxReader(t *testing.T) {
	f := fakeSystem{t, t.TempDir()}
	f.card(0, "0000:00:02.0", "i915", "0x8086", "0x3e92")
	f.card(1, "0000:03:00.0", "amdgpu", "0x1002", "0x73bf")
	f.card(2, "0000:0a:00.0", "nvidia", "0x10de", "0x2206")
	f.card(3, "0000:0b:00.0", "nvidia", "0x10de", "0x2206")
	f.card(4, "0000:0c:00.0", "nouveau", "0x10de", "0x1234")
	f.card(5, "fec00000.v3d", "v3d", "", "")
	f.write("sys/devices/0000:03:00.0/gpu_busy_percent", "37\n")
	f.write("pci.ids", "# x\n1002  AMD\n\t73bf  Navi 21 [Radeon RX 6800]\n\t\t1002 0e3a  no\n8086  Intel\n\t3e92  CoffeeLake-S GT2 [UHD Graphics 630]\n")
	f.write("calls", "")
	f.write("nvidia-smi", `#!/bin/sh
echo "$*" >> `+f.root+`/calls
[ -e `+f.root+`/fail ] && { echo "NVIDIA-SMI has failed"; exit 9; }
case "$*" in *--id=0000:0b*) ;; *) echo "GPU-a, 00000000:0A:00.0, NVIDIA RTX 3080, 5, 0, 0";; esac
echo "GPU-b, 00000000:0B:00.0, NVIDIA RTX 3080, 80, 0, 0"
`)
	info := func(ns uint64) string {
		return fmt.Sprintf("drm-driver:\ti915\ndrm-client-id:\t4\ndrm-pdev:\t0000:00:02.0\ndrm-engine-render:\t%d ns\n", ns)
	}
	// The same client opened twice counts once
	f.open(10, 3, "renderD128", info(0))
	f.open(11, 9, "renderD128", info(0))
	f.open(12, 1, "renderD132", "drm-driver:\tnouveau\n")
	f.write("proc/self/x", "")
	f.write("proc/13/x", "")
	r := &linuxReader{sys: f.root + "/sys", proc: f.root + "/proc", pciIDs: []string{f.root + "/none", f.root + "/pci.ids"}, nvidiaSMI: f.root + "/nvidia-smi"}
	read := func() map[string]string {
		gpus, _ := r.Read(context.Background())
		out := map[string]string{}
		for _, g := range gpus {
			out[g.Name] = show(g.Usage)
		}
		return out
	}
	expect := func(what string, want map[string]string) {
		t.Helper()
		if got := read(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s:\n got %v\nwant %v", what, got, want)
		}
	}
	base := func(changes map[string]string) map[string]string {
		want := map[string]string{"Intel UHD Graphics 630": "0", "AMD Radeon RX 6800": "37", "NVIDIA RTX 3080": "5", "NVIDIA RTX 3080 (2)": "80", "NVIDIA GPU": "nil", "v3d GPU": "0"}
		for k, v := range changes {
			want[k] = v
		}
		return want
	}
	expect("first read", base(map[string]string{"Intel UHD Graphics 630": "nil", "v3d GPU": "nil"}))
	// Half of the time since the first read, whatever that was
	time.Sleep(100 * time.Millisecond)
	busy := uint64(time.Hour)
	f.open(10, 3, "renderD128", info(busy))
	f.open(11, 9, "renderD128", info(busy))
	expect("busy", base(map[string]string{"Intel UHD Graphics 630": "100"}))

	f.write("sys/devices/0000:0a:00.0/power/runtime_status", "suspended\n")
	f.write("sys/devices/0000:03:00.0/power/runtime_status", "suspended\n")
	expect("one asleep", base(map[string]string{"NVIDIA RTX 3080": "0", "AMD Radeon RX 6800": "0"}))
	f.write("sys/devices/0000:0b:00.0/power/runtime_status", "suspended\n")
	before := readText(f.root + "/calls")
	expect("all asleep", base(map[string]string{"NVIDIA RTX 3080": "0", "NVIDIA RTX 3080 (2)": "0", "AMD Radeon RX 6800": "0"}))
	if readText(f.root+"/calls") != before {
		t.Error("woke up a sleeping GPU")
	}
	f.write("sys/devices/0000:0b:00.0/power/runtime_status", "active\n")
	f.write("fail", "")
	expect("nvidia-smi fails", base(map[string]string{"NVIDIA RTX 3080": "0", "NVIDIA RTX 3080 (2)": "nil", "AMD Radeon RX 6800": "0"}))
	os.Remove(f.root + "/fail")
	expect("nvidia-smi is back", base(map[string]string{"NVIDIA RTX 3080": "0", "AMD Radeon RX 6800": "0"}))
}

func BenchmarkBusyServer(b *testing.B) {
	// 1,000 programs with 50 open files each, 200 of them using the GPU
	f := fakeSystem{&testing.T{}, b.TempDir()}
	f.card(0, "0000:00:02.0", "i915", "0x8086", "0x3e92")
	for pid := 1; pid <= 1000; pid++ {
		for fd := range 50 {
			f.link("/dev/null", fmt.Sprintf("proc/%d/fd/%d", pid, fd))
		}
		if pid%5 == 0 {
			f.open(pid, 60, "renderD128", fmt.Sprintf("drm-driver:\ti915\ndrm-client-id:\t%d\ndrm-pdev:\t0000:00:02.0\ndrm-engine-render:\t1 ns\n", pid))
		}
	}
	r := &linuxReader{sys: f.root + "/sys", proc: f.root + "/proc"}
	for b.Loop() {
		r.Read(context.Background())
	}
}
