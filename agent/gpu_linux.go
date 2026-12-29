package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var pciAddress = regexp.MustCompile(`^[0-9a-f]{4,}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)

type drmGPU struct {
	id, name, driver, dir string
}

type linuxReader struct {
	sys, proc string
	pciIDs    []string
	nvidiaSMI string

	names   map[string]string
	nvidia  map[string]nvidiaGPU // by PCI address
	tracker drmTracker
}

func newReader() Reader {
	r := &linuxReader{
		sys:    "/sys",
		proc:   "/proc",
		pciIDs: []string{"/usr/share/hwdata/pci.ids", "/usr/share/misc/pci.ids", "/usr/share/pci.ids", "/var/lib/pciutils/pci.ids"},
	}
	r.nvidiaSMI = findNvidiaSMI()
	return r
}

func findNvidiaSMI() string {
	if path, err := exec.LookPath("nvidia-smi"); err == nil {
		return path
	}
	for _, path := range []string{"/usr/bin/nvidia-smi", "/usr/lib/wsl/lib/nvidia-smi", "/run/current-system/sw/bin/nvidia-smi", "/opt/bin/nvidia-smi"} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func readText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func suspended(device string) bool {
	return readText(filepath.Join(device, "power/runtime_status")) == "suspended"
}

func (r *linuxReader) Read(ctx context.Context) ([]GPU, error) {
	gpus, err := r.readNvidia(ctx)
	drm, nodes := r.findDRM()
	if len(drm) == 0 {
		return tidy(gpus), err
	}
	usage, unreadable := r.readClients(drm, nodes)
	for _, d := range drm {
		g := GPU{ID: d.id, Name: d.name, Usage: usage[d.id]}
		if suspended(d.dir) {
			// Reading a sleeping GPU would wake it up
			g.Usage = percent(0)
		} else if v, err := strconv.ParseFloat(readText(filepath.Join(d.dir, "gpu_busy_percent")), 64); err == nil {
			g.Usage = higher(g.Usage, percent(v))
		} else if g.Usage == nil && r.tracker.ready && !unreadable[d.id] {
			g.Usage = percent(0) // nothing has it open
		}
		gpus = append(gpus, g)
	}
	return tidy(gpus), err
}

func (r *linuxReader) readNvidia(ctx context.Context) ([]GPU, error) {
	if r.nvidiaSMI == "" {
		return nil, nil
	}
	devices, _ := filepath.Glob(filepath.Join(r.sys, "bus/pci/drivers/nvidia/*:*"))
	var awake []string
	asleep := map[string]bool{}
	for _, dir := range devices {
		if !strings.HasPrefix(readText(filepath.Join(dir, "class")), "0x03") {
			continue
		}
		address := filepath.Base(dir)
		if _, known := r.nvidia[address]; known && suspended(dir) {
			asleep[address] = true
		} else {
			awake = append(awake, address)
		}
	}
	var gpus []GPU
	for address := range asleep {
		g := r.nvidia[address].GPU
		g.Usage = percent(0)
		gpus = append(gpus, g)
	}
	if len(asleep) > 0 && len(awake) == 0 {
		return gpus, nil
	}
	if len(asleep) == 0 {
		awake = nil // ask about all of them
	}
	found, err := queryNvidia(ctx, r.nvidiaSMI, awake)
	if err != nil {
		for address, g := range r.nvidia {
			if !asleep[address] {
				g.Usage = nil
				gpus = append(gpus, g.GPU)
			}
		}
		return gpus, err
	}
	known := map[string]nvidiaGPU{}
	for address := range asleep {
		known[address] = r.nvidia[address]
	}
	for _, g := range found {
		known[g.pci] = g
		gpus = append(gpus, g.GPU)
	}
	r.nvidia = known
	return gpus, nil
}

// findDRM lists the GPUs that can render, and which GPU each /dev/dri node belongs to.
func (r *linuxReader) findDRM() ([]drmGPU, map[string]string) {
	var gpus []drmGPU
	byDir := map[string]string{}
	renders, _ := filepath.Glob(filepath.Join(r.sys, "class/drm/renderD*"))
	for _, node := range renders {
		dir, err := filepath.EvalSymlinks(filepath.Join(node, "device"))
		if err != nil || byDir[dir] != "" {
			continue
		}
		link, _ := os.Readlink(filepath.Join(dir, "driver"))
		driver := filepath.Base(link)
		if driver == "nvidia" && r.nvidiaSMI != "" {
			continue
		}
		g := drmGPU{driver: driver, dir: dir}
		if base := filepath.Base(dir); pciAddress.MatchString(base) {
			g.id = "pci-" + base
			g.name = r.pciName(readText(filepath.Join(dir, "vendor")), readText(filepath.Join(dir, "device")))
		} else {
			g.id = "platform-" + base
			g.name = strings.TrimSpace(driver + " GPU")
		}
		byDir[dir] = g.id
		gpus = append(gpus, g)
	}
	nodes := map[string]string{}
	all, _ := filepath.Glob(filepath.Join(r.sys, "class/drm/*"))
	for _, node := range all {
		if dir, err := filepath.EvalSymlinks(filepath.Join(node, "device")); err == nil && byDir[dir] != "" {
			nodes[filepath.Base(node)] = byDir[dir]
		}
	}
	return gpus, nodes
}

// readClients adds up what every program uses. unreadable has the GPUs whose
// driver doesn't say.
func (r *linuxReader) readClients(gpus []drmGPU, nodes map[string]string) (map[string]*float64, map[string]bool) {
	ids := map[string]bool{}
	for _, g := range gpus {
		ids[g.id] = true
	}
	clients := map[clientKey]drmClient{}
	unreadable := map[string]bool{}
	readable := map[string]bool{}
	processes, _ := os.ReadDir(r.proc)
	for _, p := range processes {
		if name := p.Name(); name[0] < '0' || name[0] > '9' {
			continue
		}
		dir := filepath.Join(r.proc, p.Name(), "fd")
		files, err := readNames(dir)
		if err != nil {
			continue
		}
		for _, fd := range files {
			target, err := os.Readlink(dir + "/" + fd)
			if err != nil || !strings.HasPrefix(target, "/dev/dri/") {
				continue
			}
			c := parseFdinfo(readText(filepath.Join(r.proc, p.Name(), "fdinfo", fd)))
			gpu := "pci-" + c.pdev
			if !ids[gpu] {
				gpu = nodes[filepath.Base(target)]
			}
			if gpu == "" {
				continue
			}
			if len(c.engines) == 0 {
				unreadable[gpu] = true
				continue
			}
			readable[gpu] = true
			id := c.id
			if id == "" {
				id = p.Name() + "/" + fd
			}
			clients[clientKey{gpu, id}] = c
		}
	}
	for gpu := range readable {
		delete(unreadable, gpu)
	}
	return r.tracker.update(time.Now(), clients), unreadable
}

func readNames(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

var vendors = map[string]string{"8086": "Intel", "1002": "AMD", "10de": "NVIDIA"}

func (r *linuxReader) pciName(vendor, device string) string {
	vendor, device = strings.TrimPrefix(vendor, "0x"), strings.TrimPrefix(device, "0x")
	key := vendor + ":" + device
	if name, ok := r.names[key]; ok {
		return name
	}
	name := "GPU " + key
	if brand := vendors[vendor]; brand != "" {
		name = brand + " GPU"
	}
	for _, path := range r.pciIDs {
		if model := lookupPCI(path, vendor, device); model != "" {
			name = strings.TrimSpace(vendors[vendor] + " " + model)
			break
		}
	}
	if r.names == nil {
		r.names = map[string]string{}
	}
	r.names[key] = name
	return name
}

// lookupPCI finds a model name, preferring the product name in brackets.
func lookupPCI(path, vendor, device string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	inVendor := false
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		line := lines.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] != '\t' {
			if inVendor {
				return ""
			}
			inVendor = strings.HasPrefix(line, vendor+" ")
			continue
		}
		if inVendor && strings.HasPrefix(line, "\t"+device+" ") {
			name := strings.TrimSpace(line[len(device)+1:])
			if open, end := strings.LastIndex(name, "["), strings.LastIndex(name, "]"); open >= 0 && end > open+1 {
				name = name[open+1 : end]
			}
			return name
		}
	}
	return ""
}

func readerNote() string {
	if os.Geteuid() != 0 {
		return "Not running as root: programs of other users aren't counted on Intel and AMD GPUs."
	}
	return ""
}
