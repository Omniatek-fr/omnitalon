package hardware

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The Intel drivers give the memory of a card by a call on its device file. Values from include/uapi/drm/xe_drm.h and
// i915_drm.h.
const (
	xeDeviceQuery       = 0xC0286440 // DRM_IOCTL_XE_DEVICE_QUERY
	xeQueryMemory       = 1          // DRM_XE_DEVICE_QUERY_MEM_REGIONS
	xeHeader            = 8
	i915Query           = 0xC0106479 // DRM_IOCTL_I915_QUERY
	i915QueryMemory     = 4          // DRM_I915_QUERY_MEMORY_REGIONS
	i915Header          = 16
	regionSize          = 88 // the same in both drivers
	maxAnswer       int = 1 << 16
)

type xeQuery struct { // struct drm_xe_device_query
	extensions  uint64
	query, size uint32
	data        uint64
	_           [2]uint64
}

type i915QueryItem struct { // struct drm_i915_query_item
	id     uint64
	length int32
	flags  uint32
	data   uint64
}

type i915QueryList struct { // struct drm_i915_query
	count, flags uint32
	items        uint64
}

// intel reads the memory of an Intel card that has its own. The total is open to every user who may use the card. What is
// used is told only to some, by some versions of Linux: then the card is not monitored.
func intel(c *Card, dir, driver string) (raw string, err error) {
	nodes, _ := filepath.Glob(filepath.Join(dir, "drm", "renderD*"))
	if len(nodes) == 0 {
		return "", errors.New("no render device")
	}
	f, err := os.OpenFile(filepath.Join("/dev/dri", filepath.Base(nodes[0])), os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var total, other uint64
	free := -1
	if driver == "xe" {
		b, err := xeRegions(f.Fd())
		if err != nil {
			return "", err
		}
		total, other = cardMemory(b, xeHeader)
		if other > 0 { // used memory: 0 is what the driver answers when it does not want to say
			free = minus(total, other)
		}
	} else {
		b, err := i915Regions(f.Fd())
		if err != nil {
			return "", err
		}
		total, other = cardMemory(b, i915Header)
		if other < total { // free memory: the total is what the driver answers when it does not want to say
			free = int(other >> 20)
		}
	}
	if total > 0 {
		c.TotalMiB, c.FreeMiB, c.Source = int(total>>20), free, driver
	}
	return fmt.Sprintf("%s regions: total %d, second value %d\n", driver, total, other), nil
}

// cardMemory adds the regions that are on the card: a class (1: card), the total 8 bytes further, then the used memory (xe)
// or the free memory (i915).
func cardMemory(b []byte, header int) (total, other uint64) {
	if len(b) < header {
		return 0, 0
	}
	n := int(binary.LittleEndian.Uint32(b))
	for b = b[header:]; n > 0 && len(b) >= regionSize; b, n = b[regionSize:], n-1 {
		if binary.LittleEndian.Uint16(b) == 1 {
			total += binary.LittleEndian.Uint64(b[8:])
			other += binary.LittleEndian.Uint64(b[16:])
		}
	}
	return total, other
}

// xeRegions asks for the size of the answer, then for the answer.
func xeRegions(fd uintptr) ([]byte, error) {
	q := xeQuery{query: xeQueryMemory}
	if err := ioctl(fd, xeDeviceQuery, unsafe.Pointer(&q)); err != nil {
		return nil, fmt.Errorf("xe query: %w", err)
	}
	if q.size == 0 || int(q.size) > maxAnswer {
		return nil, fmt.Errorf("xe query: %d bytes announced", q.size)
	}
	b := make([]byte, q.size)
	var pin runtime.Pinner // the driver writes at an address that Go does not see as a pointer
	pin.Pin(&b[0])
	defer pin.Unpin()
	q.data = uint64(uintptr(unsafe.Pointer(&b[0])))
	if err := ioctl(fd, xeDeviceQuery, unsafe.Pointer(&q)); err != nil {
		return nil, fmt.Errorf("xe query: %w", err)
	}
	return b, nil
}

func i915Regions(fd uintptr) ([]byte, error) {
	item := &i915QueryItem{id: i915QueryMemory}
	var pin runtime.Pinner
	pin.Pin(item)
	defer pin.Unpin()
	ask := func() error {
		q := i915QueryList{count: 1, items: uint64(uintptr(unsafe.Pointer(item)))}
		if err := ioctl(fd, i915Query, unsafe.Pointer(&q)); err != nil {
			return fmt.Errorf("i915 query: %w", err)
		}
		if item.length <= 0 || int(item.length) > maxAnswer { // below 0: the error of this item
			return fmt.Errorf("i915 query: length %d", item.length)
		}
		return nil
	}
	if err := ask(); err != nil {
		return nil, err
	}
	b := make([]byte, item.length)
	pin.Pin(&b[0])
	item.data = uint64(uintptr(unsafe.Pointer(&b[0])))
	if err := ask(); err != nil {
		return nil, err
	}
	return b, nil
}

func ioctl(fd, request uintptr, arg unsafe.Pointer) error {
	for {
		_, _, e := unix.Syscall(unix.SYS_IOCTL, fd, request, uintptr(arg))
		if e == 0 {
			return nil
		}
		if e != unix.EINTR {
			return e
		}
	}
}
