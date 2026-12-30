package hardware

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// comObject is a COM object of Windows: its first field points to the table of its methods, which are called by position.
// The positions come from dxgi.idl and dxcore_interface.h. The first three are QueryInterface, AddRef and Release.
type comObject struct {
	methods *[16]uintptr
}

const (
	comRelease             = 2
	factoryEnumAdapters1   = 12 // IDXGIFactory1
	adapterGetDesc1        = 10 // IDXGIAdapter1
	dxcoreGetAdapterByLUID = 4  // IDXCoreAdapterFactory
	dxcoreGetProperty      = 6  // IDXCoreAdapter
	dxcorePropIsIntegrated = 12 // DXCoreAdapterProperty::IsIntegrated, a bool of one byte
	dxgiNotFound           = 0x887A0002
	maxAdapters            = 32 // a driver that never says "not found" does not hold the program
)

func (o *comObject) release() {
	syscall.SyscallN(o.methods[comRelease], uintptr(unsafe.Pointer(o)))
}

var (
	iidDXGIFactory1   = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	iidDXCoreFactory  = windows.GUID{Data1: 0x78ee5945, Data2: 0xc36e, Data3: 0x4b13, Data4: [8]byte{0xa6, 0x69, 0x00, 0x5d, 0xd1, 0x1c, 0x0f, 0x06}}
	iidDXCoreAdapter  = windows.GUID{Data1: 0xf0db4c7f, Data2: 0xfe5a, Data3: 0x42a2, Data4: [8]byte{0xbd, 0x62, 0xf2, 0xa6, 0xcf, 0x6f, 0xc8, 0x3e}}
	procDXGIFactory   = windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	procDXCoreFactory = windows.NewLazySystemDLL("dxcore.dll").NewProc("DXCoreCreateAdapterFactory")
)

// adapterDesc is DXGI_ADAPTER_DESC1 on a 64-bit Windows.
type adapterDesc struct {
	description                          [128]uint16
	vendorID, deviceID, subSys, rev      uint32
	dedicatedVideo, dedicatedSys, shared uintptr
	luid                                 windows.LUID
	flags                                uint32
}

// newFactory calls one of the two functions that create a factory: (interface wanted, where to put it).
func newFactory(proc *windows.LazyProc, iid *windows.GUID) (*comObject, error) {
	if err := proc.Find(); err != nil {
		return nil, err
	}
	var factory *comObject
	hr, _, _ := syscall.SyscallN(proc.Addr(), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&factory)))
	if failed(hr) || factory == nil {
		return nil, fmt.Errorf("%s: 0x%08X", proc.Name, uint32(hr))
	}
	return factory, nil
}

func failed(hr uintptr) bool { return int32(hr) < 0 }

// dxgiAdapters lists the cards Windows can draw with, the software ones included. With an error, it holds those read before.
func dxgiAdapters() ([]adapter, error) {
	factory, err := newFactory(procDXGIFactory, &iidDXGIFactory1)
	if err != nil {
		return nil, err
	}
	defer factory.release()
	core, coreErr := newFactory(procDXCoreFactory, &iidDXCoreFactory) // Windows 10 version 2004 and later
	if coreErr == nil {
		defer core.release()
	}
	var out []adapter
	for n := range uintptr(maxAdapters) {
		var item *comObject
		hr, _, _ := syscall.SyscallN(factory.methods[factoryEnumAdapters1], uintptr(unsafe.Pointer(factory)), n, uintptr(unsafe.Pointer(&item)))
		if uint32(hr) == dxgiNotFound {
			return out, coreErr
		}
		if failed(hr) || item == nil {
			return out, fmt.Errorf("EnumAdapters1(%d): 0x%08X", n, uint32(hr))
		}
		var d adapterDesc
		hr, _, _ = syscall.SyscallN(item.methods[adapterGetDesc1], uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(&d)))
		item.release()
		if failed(hr) {
			return out, fmt.Errorf("GetDesc1(%d): 0x%08X", n, uint32(hr))
		}
		a := adapter{Name: windows.UTF16ToString(d.description[:]), VendorID: d.vendorID, DeviceID: d.deviceID, SubSys: d.subSys, Rev: d.rev,
			Dedicated: uint64(d.dedicatedVideo), DedicatedSystem: uint64(d.dedicatedSys), Shared: uint64(d.shared),
			LUID: luid(d.luid.HighPart, d.luid.LowPart), Flags: d.flags, Integrated: -1}
		if core != nil {
			a.Integrated = integrated(core, d.luid)
		}
		out = append(out, a)
	}
	return out, coreErr
}

// integrated asks DXCore whether a card is integrated: 1 yes, 0 no, -1 no answer.
func integrated(core *comObject, id windows.LUID) int {
	var item *comObject
	hr, _, _ := syscall.SyscallN(core.methods[dxcoreGetAdapterByLUID], uintptr(unsafe.Pointer(core)), uintptr(unsafe.Pointer(&id)),
		uintptr(unsafe.Pointer(&iidDXCoreAdapter)), uintptr(unsafe.Pointer(&item)))
	if failed(hr) || item == nil {
		return -1
	}
	defer item.release()
	var yes byte
	hr, _, _ = syscall.SyscallN(item.methods[dxcoreGetProperty], uintptr(unsafe.Pointer(item)), dxcorePropIsIntegrated, unsafe.Sizeof(yes), uintptr(unsafe.Pointer(&yes)))
	if failed(hr) {
		return -1
	}
	return int(min(yes, 1))
}
