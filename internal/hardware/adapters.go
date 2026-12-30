package hardware

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// This file joins what the calls of Windows return (dxgi_windows.go, pdh_windows.go). It holds no call, so it is tested on
// every system.

// adapter is a card as DXGI describes it. Sizes in bytes.
type adapter struct {
	Name                               string
	VendorID, DeviceID, SubSys, Rev    uint32
	Dedicated, DedicatedSystem, Shared uint64
	LUID                               string // "0x00000000_0x0000d3b4", the number that DXGI and the counters have in common
	Flags                              uint32
	Integrated                         int // 1 yes, 0 no, -1 unknown (Windows before version 2004)
}

const adapterSoftware = 2 // DXGI_ADAPTER_FLAG_SOFTWARE

func luid(high int32, low uint32) string { return fmt.Sprintf("0x%08x_0x%08x", uint32(high), low) }

func (a adapter) String() string {
	return fmt.Sprintf("%s\n  vendor %04x, device %04x, subsystem %08x, revision %02x, flags %d, integrated %d, luid %s\n  dedicated %d, dedicated system %d, shared %d bytes",
		a.Name, a.VendorID, a.DeviceID, a.SubSys, a.Rev, a.Flags, a.Integrated, a.LUID, a.Dedicated, a.DedicatedSystem, a.Shared)
}

// kind tells an integrated card. Without the answer of Windows, a card with less than 1.5 GB of its own is called integrated:
// no useful model fits in it anyway.
func (a adapter) kind() string {
	if a.VendorID != pciNVIDIA && (a.Integrated == 1 || a.Integrated < 0 && a.Dedicated < 1500<<20) {
		return Shared
	}
	return Dedicated
}

// listed is false for a software adapter and for one that computes nothing.
func (a adapter) listed() bool {
	_, ok := vendorOf(a.VendorID)
	return ok && a.Flags&adapterSoftware == 0
}

// counters are the values Windows keeps for the whole PC, in bytes. A nil slice: the counter could not be read.
type counters struct {
	Dedicated, Shared         []instance // GPU Adapter Memory
	ProcDedicated, ProcShared []instance // GPU Process Memory
}

// instance is one value of a counter: "luid_0x00000000_0x0000d3b4_phys_0" or "pid_1234_luid_0x..._phys_0".
type instance struct {
	Name   string
	Value  int64
	Status uint32
}

var instanceName = regexp.MustCompile(`^(?:pid_(\d+)_)?luid_(0x[0-9a-f]+_0x[0-9a-f]+)_phys_\d+`)

// split reads the name of an instance. pid is 0 for a counter of the whole card.
func (i instance) split() (pid int, luid string, ok bool) {
	m := instanceName.FindStringSubmatch(strings.ToLower(i.Name))
	if m == nil || i.Status > 1 || i.Value < 0 { // 0 and 1 are PDH_CSTATUS_VALID_DATA and PDH_CSTATUS_NEW_DATA
		return 0, "", false
	}
	pid, _ = strconv.Atoi(m[1])
	return pid, m[2], true
}

// perCard adds the values of each card.
func perCard(list []instance) map[string]uint64 {
	out := map[string]uint64{}
	for _, i := range list {
		if _, l, ok := i.split(); ok {
			out[l] += uint64(i.Value)
		}
	}
	return out
}

// joinCards makes the list of cards: those of nvidia-smi, then those that only DXGI sees. DXGI gives no PCI address, but
// nvidia-smi lists every NVIDIA card of its driver: when it answers, the NVIDIA adapters are the same cards.
func joinCards(nvidia []Card, adapters []adapter, c counters, ramFreeMiB int) []Card {
	out := slices.Clone(nvidia)
	dedicated, shared := perCard(c.Dedicated), perCard(c.Shared)
	for _, a := range adapters {
		if !a.listed() || a.VendorID == pciNVIDIA && len(nvidia) > 0 {
			continue
		}
		vendor, _ := vendorOf(a.VendorID)
		card := Card{ID: "luid_" + a.LUID, Name: a.Name, Vendor: vendor, Kind: a.kind(), Source: "dxgi", TotalMiB: -1, FreeMiB: -1, UtilPct: -1, TempC: -1}
		own, ownOK := dedicated[a.LUID]
		pc, pcOK := shared[a.LUID]
		if card.Kind == Shared {
			total, free := sharedMemory(a.Dedicated, own, a.Shared, pc, ramFreeMiB) // without memory of its own, a card has no dedicated counter
			card.TotalMiB = total
			if pcOK {
				card.FreeMiB, card.Source = free, "dxgi+pdh"
			}
		} else if a.Dedicated > 0 {
			card.TotalMiB = int(a.Dedicated >> 20)
			if ownOK {
				card.FreeMiB, card.Source = minus(a.Dedicated, own), "dxgi+pdh"
			}
		}
		out = append(out, card)
	}
	return out
}

// joinProcesses names the processes of the counters. Those only nvidia-smi sees are added. A program does not say which card
// it is on: when cards holds a dedicated one, what runs on the integrated card is left out, because it takes nothing from
// the card that a measure uses.
func joinProcesses(cards []Card, adapters []adapter, c counters, names map[int]string, apps []process) []process {
	kind, lists := Shared, [][]instance{c.ProcDedicated, c.ProcShared}
	if slices.ContainsFunc(cards, func(c Card) bool { return c.Kind == Dedicated }) {
		kind, lists = Dedicated, lists[:1] // on a card with its own memory, the shared part is only passing through
	}
	byLUID := map[string]adapter{}
	for _, a := range adapters {
		if a.listed() && a.kind() == kind {
			byLUID[a.LUID] = a
		}
	}
	var out []process
	for _, i := range slices.Concat(lists...) {
		pid, l, ok := i.split()
		a, known := byLUID[l]
		if !ok || !known || pid <= 4 || names[pid] == "" { // 0 and 4 are Windows
			continue
		}
		mib := int(i.Value >> 20)
		if kind == Dedicated && uint64(i.Value) > a.Dedicated {
			mib = -1 // some versions of Windows 10 let the counters of processes swell
		}
		out = append(out, process{PID: pid, Name: names[pid], UsedMiB: mib})
	}
	for _, a := range apps {
		if !slices.ContainsFunc(out, func(p process) bool { return p.PID == a.PID }) {
			out = append(out, a)
		}
	}
	return out
}

const pdhItemSize = 24 // PDH_FMT_COUNTERVALUE_ITEM_W: a pointer to the name, a status, 4 bytes of padding, the value

// parsePDH reads the buffer of PdhGetFormattedCounterArrayW: count items, then the names they point to. base is the address
// of the buffer. A name outside the buffer leaves its item out.
func parsePDH(buf []byte, base uint64, count int) []instance {
	out := []instance{}
	for i := 0; i < count && (i+1)*pdhItemSize <= len(buf); i++ {
		item := buf[i*pdhItemSize:]
		at := binary.LittleEndian.Uint64(item) - base
		if at >= uint64(len(buf)) {
			continue
		}
		var name []uint16
		for rest := buf[at:]; len(rest) >= 2; rest = rest[2:] {
			c := binary.LittleEndian.Uint16(rest)
			if c == 0 {
				break
			}
			name = append(name, c)
		}
		out = append(out, instance{Name: string(utf16.Decode(name)), Status: binary.LittleEndian.Uint32(item[8:]), Value: int64(binary.LittleEndian.Uint64(item[16:]))})
	}
	return out
}

// windowsName: Windows 11 still calls itself version 10.
func windowsName(major, minor, build uint32, workstation bool) string {
	name := "Windows " + strconv.Itoa(int(major))
	switch {
	case !workstation:
		name = "Windows Server"
	case major == 10 && build >= 22000:
		name = "Windows 11"
	}
	return fmt.Sprintf("%s (%d.%d.%d)", name, major, minor, build)
}
