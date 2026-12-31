package hardware

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// NoWindow keeps a console program from opening a window.
func NoWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

func smiFolders() []string {
	var out []string
	if dir, err := windows.GetSystemDirectory(); err == nil {
		out = append(out, filepath.Join(dir, "nvidia-smi.exe"))
	}
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0); err == nil {
		out = append(out, filepath.Join(dir, "NVIDIA Corporation", "NVSMI", "nvidia-smi.exe"))
	}
	return out
}

func systemCards(nvidia []Card, apps []process, ramFreeMiB int, all bool, t trace) ([]Card, []process, error) {
	adapters, unread := dxgiAdapters()
	text := ""
	for _, a := range adapters {
		text += a.String() + "\n"
	}
	t("dxgi adapters", text, unread)
	paths := []string{`\GPU Adapter Memory(*)\Dedicated Usage`, `\GPU Adapter Memory(*)\Shared Usage`}
	if all {
		paths = append(paths, `\GPU Process Memory(*)\Dedicated Usage`, `\GPU Process Memory(*)\Shared Usage`)
	}
	values, errs := pdhRead(paths)
	for i, p := range paths {
		text := ""
		for _, v := range values[i] {
			if v.Value != 0 || v.Status > 1 || i < 2 { // most processes hold nothing on the card
				text += fmt.Sprintf("%s = %d (status 0x%08X)\n", v.Name, v.Value, v.Status)
			}
		}
		t("pdh "+p, text, errs[i])
	}
	c := counters{Dedicated: values[0], Shared: values[1]}
	cards := joinCards(nvidia, adapters, c, ramFreeMiB)
	var procs []process
	if all {
		c.ProcDedicated, c.ProcShared = values[2], values[3]
		names, err := processNames()
		t("process list", fmt.Sprintf("%d processes", len(names)), err)
		procs = joinProcesses(cards, adapters, c, names, apps)
	}
	return cards, procs, unread
}

// memoryStatus is MEMORYSTATUSEX.
type memoryStatus struct {
	length, load                                                                                 uint32
	totalPhys, availPhys, totalPage, availPage, totalVirtual, availVirtual, availExtendedVirtual uint64
}

var procGlobalMemoryStatus = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func ram() (total, free uint64, err error) {
	m := memoryStatus{length: uint32(unsafe.Sizeof(memoryStatus{}))}
	if r, _, e := procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0, 0, fmt.Errorf("GlobalMemoryStatusEx: %w", e)
	}
	return m.totalPhys, m.availPhys, nil
}

func diskFree(dir string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free uint64 // for this user, quotas included
	if err := windows.GetDiskFreeSpaceEx(p, &free, nil, nil); err != nil {
		return 0, fmt.Errorf("GetDiskFreeSpaceEx: %w", err)
	}
	return free, nil
}

func cpuName() string {
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if s, _, err := k.GetStringValue("ProcessorNameString"); err == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return os.Getenv("PROCESSOR_IDENTIFIER")
}

func fastCores() int { return 0 }

func osVersion() string {
	v := windows.RtlGetVersion()
	const workstation = 1 // VER_NT_WORKSTATION
	return windowsName(v.MajorVersion, v.MinorVersion, v.BuildNumber, v.ProductType == workstation)
}

// processNames gives the file name of every process, by number.
func processNames() (map[int]string, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("CreateToolhelp32Snapshot: %w", err)
	}
	defer windows.CloseHandle(snap)
	out := map[int]string{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		out[int(entry.ProcessID)] = windows.UTF16ToString(entry.ExeFile[:])
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return out, fmt.Errorf("Process32Next: %w", err)
	}
	return out, nil
}
