//go:build windows && amd64

package neural

import (
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type dxgiGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// DXGI_ADAPTER_DESC1 on Windows amd64 (exact ABI layout, 312 bytes).
type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorID              uint32
	DeviceID              uint32
	SubSysID              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	AdapterLuidLow        uint32
	AdapterLuidHigh       int32
	Flags                 uint32
	_                     uint32
}

type dxgiAdapterInfo struct {
	DeviceID int
	Name     string
	VendorID uint32
	VRAMMB   uint64
	Discrete bool
}

var (
	iidIDXGIFactory1 = dxgiGUID{
		Data1: 0x770aae78,
		Data2: 0xf26f,
		Data3: 0x4dba,
		Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87},
	}
)

const (
	dxgiAdapterFlagSoftware = 2
	dxgiErrorNotFound       = 0x887A0002
	vendorMicrosoft         = 0x1414
	vendorNVIDIA            = 0x10DE
	vendorAMD               = 0x1002
)

// selectBestDirectMLAdapter enumerates hardware DXGI adapters and returns the
// adapter index & name of the best discrete GPU (preferring dedicated VRAM
// NVIDIA/AMD/Intel dGPUs over integrated GPUs and skipping software/WARP).
func selectBestDirectMLAdapter() (deviceID int, name string, vramMB uint64, ok bool) {
	dxgi := windows.NewLazySystemDLL("dxgi.dll")
	procCreate := dxgi.NewProc("CreateDXGIFactory1")
	if err := procCreate.Find(); err != nil {
		return 0, "", 0, false
	}

	var factory uintptr
	hr, _, _ := procCreate.Call(
		uintptr(unsafe.Pointer(&iidIDXGIFactory1)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if hr != 0 || factory == 0 {
		return 0, "", 0, false
	}
	defer comRelease(factory)

	// IDXGIFactory1 vtable: 12 = EnumAdapters1(UINT Adapter, IDXGIAdapter1 **ppAdapter)
	factoryVtbl := *(**[16]uintptr)(unsafe.Pointer(factory))
	enumAdapters1 := factoryVtbl[12]

	var best dxgiAdapterInfo
	found := false

	for idx := uint32(0); idx < 32; idx++ {
		var adapter uintptr
		r, _, _ := syscall.SyscallN(enumAdapters1, factory, uintptr(idx), uintptr(unsafe.Pointer(&adapter)))
		if uint32(r) == dxgiErrorNotFound {
			break
		}
		if r != 0 || adapter == 0 {
			continue
		}
		// IDXGIAdapter1 vtable: 10 = GetDesc1(DXGI_ADAPTER_DESC1 *pDesc)
		adapterVtbl := *(**[16]uintptr)(unsafe.Pointer(adapter))
		var desc dxgiAdapterDesc1
		dr, _, _ := syscall.SyscallN(adapterVtbl[10], adapter, uintptr(unsafe.Pointer(&desc)))
		comRelease(adapter)
		if dr != 0 {
			continue
		}
		// Skip Microsoft Basic Render Driver / software WARP adapters.
		if (desc.Flags&dxgiAdapterFlagSoftware) != 0 || desc.VendorID == vendorMicrosoft {
			continue
		}
		aName := strings.TrimSpace(windows.UTF16ToString(desc.Description[:]))
		lowName := strings.ToLower(aName)
		if strings.Contains(lowName, "basic render") || strings.Contains(lowName, "virtual") {
			continue
		}
		mb := uint64(desc.DedicatedVideoMemory) / (1024 * 1024)
		// Treat adapters with >= 1024 MB dedicated VRAM (or NVIDIA/AMD dGPUs with >= 512 MB) as discrete.
		isDiscrete := mb >= 1024 || ((desc.VendorID == vendorNVIDIA || desc.VendorID == vendorAMD) && mb >= 512 && !strings.Contains(lowName, "radeon(tm) graphics"))

		cand := dxgiAdapterInfo{
			DeviceID: int(idx),
			Name:     aName,
			VendorID: desc.VendorID,
			VRAMMB:   mb,
			Discrete: isDiscrete,
		}
		if !found || isBetterAdapter(cand, best) {
			best = cand
			found = true
		}
	}
	if !found {
		return 0, "", 0, false
	}
	return best.DeviceID, best.Name, best.VRAMMB, true
}

func isBetterAdapter(a, b dxgiAdapterInfo) bool {
	if a.Discrete != b.Discrete {
		return a.Discrete
	}
	if a.VRAMMB != b.VRAMMB {
		return a.VRAMMB > b.VRAMMB
	}
	aNVAMD := a.VendorID == vendorNVIDIA || a.VendorID == vendorAMD
	bNVAMD := b.VendorID == vendorNVIDIA || b.VendorID == vendorAMD
	if aNVAMD != bNVAMD {
		return aNVAMD
	}
	return a.DeviceID < b.DeviceID
}

func comRelease(obj uintptr) {
	if obj == 0 {
		return
	}
	vtbl := *(**[4]uintptr)(unsafe.Pointer(obj))
	_, _, _ = syscall.SyscallN(vtbl[2], obj)
}
