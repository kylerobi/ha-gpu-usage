package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dxgi               = windows.NewLazySystemDLL("dxgi.dll")
	createDXGIFactory1 = dxgi.NewProc("CreateDXGIFactory1")

	gdi32            = windows.NewLazySystemDLL("gdi32.dll")
	openAdapter      = gdi32.NewProc("D3DKMTOpenAdapterFromLuid")
	queryAdapterInfo = gdi32.NewProc("D3DKMTQueryAdapterInfo")
	closeAdapter     = gdi32.NewProc("D3DKMTCloseAdapter")

	pdh                  = windows.NewLazySystemDLL("pdh.dll")
	pdhOpenQuery         = pdh.NewProc("PdhOpenQueryW")
	pdhAddEnglishCounter = pdh.NewProc("PdhAddEnglishCounterW")
	pdhCollectQueryData  = pdh.NewProc("PdhCollectQueryData")
	pdhGetArray          = pdh.NewProc("PdhGetFormattedCounterArrayW")
	pdhCloseQuery        = pdh.NewProc("PdhCloseQuery")
)

const (
	pdhFmtDouble   = 0x200
	pdhFmtNoCap100 = 0x8000
	pdhMoreData    = 0x800007D2
)

type adapter struct {
	id, name string
	luids    []uint64
}

type windowsReader struct {
	query, counter uintptr
	adapters       []adapter
	seen           map[uint64]bool // every LUID that was looked up, GPU or not
	listed         time.Time
}

func newReader() Reader { return &windowsReader{} }

func (r *windowsReader) Read(ctx context.Context) ([]GPU, error) {
	totals, err := r.collect()
	unknown := false
	for luid := range totals {
		unknown = unknown || !r.seen[luid]
	}
	// GPUs get a new LUID when their driver restarts
	if r.listed.IsZero() || unknown || time.Since(r.listed) > 5*time.Minute {
		adapters, seen, listErr := listAdapters()
		if listErr != nil {
			err = errors.Join(err, listErr)
		} else {
			r.adapters, r.listed, r.seen = adapters, time.Now(), seen
		}
		if r.seen == nil {
			r.seen = map[uint64]bool{}
		}
		for luid := range totals {
			r.seen[luid] = true
		}
	}
	var gpus []GPU
	for _, a := range r.adapters {
		g := GPU{ID: a.id, Name: a.name}
		if totals != nil {
			for _, luid := range a.luids {
				g.Usage = higher(g.Usage, totals.busiest(luid))
			}
		}
		gpus = append(gpus, g)
	}
	return tidy(gpus), err
}

func (r *windowsReader) open() error {
	if err := pdh.Load(); err != nil {
		return err
	}
	if status, _, _ := pdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&r.query))); status != 0 {
		r.query = 0
		return fmt.Errorf("performance counters: error 0x%X", uint32(status))
	}
	path, _ := windows.UTF16PtrFromString(`\GPU Engine(*)\Utilization Percentage`)
	if status, _, _ := pdhAddEnglishCounter.Call(r.query, uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&r.counter))); status != 0 {
		r.close()
		return fmt.Errorf("Windows has no GPU performance counters (error 0x%X). They need Windows 10 1709 or newer and a WDDM 2.0 driver", uint32(status))
	}
	return nil
}

func (r *windowsReader) close() {
	pdhCloseQuery.Call(r.query)
	r.query = 0
}

type counterItem struct {
	name   *uint16
	status uint32
	value  float64
}

// collect returns nil totals on the first call, because usage needs two samples.
func (r *windowsReader) collect() (engineTotals, error) {
	first := r.query == 0
	if first {
		if err := r.open(); err != nil {
			return nil, err
		}
	}
	if status, _, _ := pdhCollectQueryData.Call(r.query); status != 0 {
		r.close()
		return nil, fmt.Errorf("performance counters: error 0x%X", uint32(status))
	}
	if first {
		return nil, nil
	}
	// The list can grow between asking for its size and reading it
	size := uint32(0)
	var buffer []uint64
	for range 10 {
		var count uint32
		var data uintptr
		if len(buffer) > 0 {
			data = uintptr(unsafe.Pointer(&buffer[0]))
		}
		status, _, _ := pdhGetArray.Call(r.counter, pdhFmtDouble|pdhFmtNoCap100,
			uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), data)
		if uint32(status) == pdhMoreData {
			size += 4096
			buffer = make([]uint64, size/8+1)
			size = uint32(len(buffer) * 8)
			continue
		}
		if status != 0 {
			r.close()
			return nil, fmt.Errorf("performance counters: error 0x%X", uint32(status))
		}
		totals := engineTotals{}
		if count > 0 && len(buffer) > 0 {
			for _, item := range unsafe.Slice((*counterItem)(unsafe.Pointer(&buffer[0])), count) {
				// 0 and 1 mean the value is good, anything else is a program that just started or ended
				if item.status <= 1 {
					totals.add(windows.UTF16PtrToString(item.name), item.value)
				}
			}
		}
		return totals, nil
	}
	return nil, errors.New("performance counters kept changing size")
}

type comObject struct{ vtable *[32]uintptr }

func (o *comObject) call(method int, args ...uintptr) uint32 {
	status, _, _ := syscall.SyscallN(o.vtable[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return uint32(status)
}

const (
	comRelease        = 2
	adapterGetDesc1   = 10
	factoryEnum1      = 12
	dxgiErrorNotFound = 0x887A0002
	softwareAdapter   = 2
)

type adapterDesc1 struct {
	description                       [128]uint16
	vendor, device, subsys, revision  uint32
	videoMemory, systemMemory, shared uintptr
	luidLow, luidHigh                 uint32
	flags                             uint32
}

func listAdapters() ([]adapter, map[uint64]bool, error) {
	if err := createDXGIFactory1.Find(); err != nil {
		return nil, nil, err
	}
	iid := windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	var factory *comObject
	if status, _, _ := createDXGIFactory1.Call(uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&factory))); int32(status) < 0 {
		return nil, nil, fmt.Errorf("listing GPUs: error 0x%X", uint32(status))
	}
	defer factory.call(comRelease)
	seen := map[uint64]bool{}
	var found []adapter
	byID := map[string]int{}
	same := map[string]int{}
	for i := range 64 {
		var a *comObject
		if status := factory.call(factoryEnum1, uintptr(i), uintptr(unsafe.Pointer(&a))); int32(status) < 0 {
			if status != dxgiErrorNotFound {
				return nil, nil, fmt.Errorf("listing GPUs: error 0x%X", status)
			}
			break
		}
		var desc adapterDesc1
		status := a.call(adapterGetDesc1, uintptr(unsafe.Pointer(&desc)))
		a.call(comRelease)
		if int32(status) < 0 {
			continue
		}
		luid := uint64(desc.luidHigh)<<32 | uint64(desc.luidLow)
		seen[luid] = true
		if desc.flags&softwareAdapter != 0 || desc.vendor == 0x1414 {
			continue // Microsoft's software renderers
		}
		id := adapterAddress(luid)
		if id == "" {
			model := fmt.Sprintf("id-%04x-%04x-%08x", desc.vendor, desc.device, desc.subsys)
			same[model]++
			id = fmt.Sprintf("%s-%d", model, same[model])
		}
		// Virtual displays can list the same GPU twice
		if at, ok := byID[id]; ok {
			found[at].luids = append(found[at].luids, luid)
			continue
		}
		byID[id] = len(found)
		name := strings.TrimSpace(windows.UTF16ToString(desc.description[:]))
		found = append(found, adapter{id: id, name: name, luids: []uint64{luid}})
	}
	return found, seen, nil
}

// adapterAddress returns where the GPU is plugged in, which stays the same
// after a restart, unlike the LUID.
func adapterAddress(luid uint64) string {
	if openAdapter.Find() != nil || queryAdapterInfo.Find() != nil || closeAdapter.Find() != nil {
		return ""
	}
	open := struct{ luidLow, luidHigh, handle uint32 }{uint32(luid), uint32(luid >> 32), 0}
	if status, _, _ := openAdapter.Call(uintptr(unsafe.Pointer(&open))); int32(status) < 0 {
		return ""
	}
	defer closeAdapter.Call(uintptr(unsafe.Pointer(&open.handle)))
	var address struct{ bus, device, function uint32 }
	query := struct {
		handle, kind uint32
		data         unsafe.Pointer
		size         uint32
	}{open.handle, 6 /* KMTQAITYPE_ADAPTERADDRESS */, unsafe.Pointer(&address), uint32(unsafe.Sizeof(address))}
	if status, _, _ := queryAdapterInfo.Call(uintptr(unsafe.Pointer(&query))); int32(status) < 0 {
		return ""
	}
	if address.bus > 0xffff || address == (struct{ bus, device, function uint32 }{}) {
		return ""
	}
	return fmt.Sprintf("pci-%02x:%02x.%x", address.bus, address.device, address.function)
}

func readerNote() string { return "" }
