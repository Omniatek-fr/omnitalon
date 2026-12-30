package hardware

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pdh                      = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQuery         = pdh.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounter = pdh.NewProc("PdhAddEnglishCounterW") // the other one wants the names in the language of Windows
	procPdhCollect           = pdh.NewProc("PdhCollectQueryData")
	procPdhArray             = pdh.NewProc("PdhGetFormattedCounterArrayW")
	procPdhCloseQuery        = pdh.NewProc("PdhCloseQuery")
)

const (
	pdhFmtLarge = 0x400 | 0x1000 // a 64-bit integer, without the scale made for graphs (PDH_FMT_NOSCALE)
	pdhMoreData = 0x800007D2
)

func pdhError(call string, status uintptr) error {
	if uint32(status) == 0 {
		return nil
	}
	return fmt.Errorf("%s: 0x%08X", call, uint32(status))
}

// pdhRead reads every instance of each counter. The values and the errors are in the order of the paths; one counter that
// is missing does not prevent the others.
func pdhRead(paths []string) ([][]instance, []error) {
	values, errs := make([][]instance, len(paths)), make([]error, len(paths))
	all := func(err error) ([][]instance, []error) {
		for i := range errs {
			errs[i] = errors.Join(errs[i], err)
		}
		return values, errs
	}
	if err := procPdhAddEnglishCounter.Find(); err != nil {
		return all(err)
	}
	var query uintptr
	r, _, _ := procPdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&query)))
	if err := pdhError("PdhOpenQueryW", r); err != nil {
		return all(err)
	}
	defer procPdhCloseQuery.Call(query) // closes its counters too
	handles := make([]uintptr, len(paths))
	for i, path := range paths {
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			errs[i] = err
			continue
		}
		r, _, _ := procPdhAddEnglishCounter.Call(query, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&handles[i])))
		errs[i] = pdhError("PdhAddEnglishCounterW", r)
	}
	r, _, _ = procPdhCollect.Call(query)
	if err := pdhError("PdhCollectQueryData", r); err != nil {
		return all(err)
	}
	for i := range paths {
		if errs[i] == nil {
			values[i], errs[i] = pdhArray(handles[i])
		}
	}
	return values, errs
}

// pdhArray asks for the size, then for the values. Programs start and stop in between: the size may have to be asked again.
func pdhArray(counter uintptr) ([]instance, error) {
	var buf []uint64 // items hold a pointer and a 64-bit value: the buffer must be aligned on 8 bytes
	for range 5 {
		size, count := uint32(len(buf)*8), uint32(0)
		var at unsafe.Pointer
		if len(buf) > 0 {
			at = unsafe.Pointer(&buf[0])
		}
		r, _, _ := procPdhArray.Call(counter, pdhFmtLarge, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(at))
		switch {
		case uint32(r) == pdhMoreData:
			buf = make([]uint64, (int(size)+7)/8+512) // 4 KiB more than asked, for a program that starts now
		case uint32(r) != 0:
			return nil, pdhError("PdhGetFormattedCounterArrayW", r)
		case at == nil:
			return []instance{}, nil // no instance
		default:
			out := parsePDH(unsafe.Slice((*byte)(at), len(buf)*8), uint64(uintptr(at)), int(count))
			runtime.KeepAlive(buf)
			return out, nil
		}
	}
	return nil, pdhError("PdhGetFormattedCounterArrayW", pdhMoreData)
}
