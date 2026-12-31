package llamacpp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const cpuLog = `0.00 I load_tensors: loading model tensors, this can take a while...
0.00 I load_tensors: offloaded 49/49 layers to GPU
0.00 I load_tensors:   CPU_Mapped model buffer size =   787.52 MiB
0.00 I load_tensors:   CPU_REPACK model buffer size =  5847.00 MiB
`

const gpuLog = `0.00 I load_tensors: loading model tensors, this can take a while...
0.00 I load_tensors:        CUDA0 model buffer size =     0.00 MiB
0.00 I load_tensors:        CUDA1 model buffer size =  6400.10 MiB
0.00 I load_tensors:    CUDA_Host model buffer size =   100.00 MiB
`

func TestAllOnTheProcessorIsSaid(t *testing.T) {
	if got := WrongPlace(cpuLog, nil); !strings.Contains(got, "processor") {
		t.Fatal(got)
	}
	if got := WrongPlace(gpuLog, []string{"-sm", "none", "-mg", "1"}); got != "" {
		t.Fatal(got)
	}
	if got := WrongPlace(gpuLog, []string{"-sm", "none", "-mg", "0"}); !strings.Contains(got, "CUDA1") {
		t.Fatal(got)
	}
	if got := WrongPlace("rien d'utile", nil); got != "" {
		t.Fatal("un journal muet ne prouve rien :", got)
	}
	cards, cpu, _ := Placed(gpuLog)
	if cards["CUDA1"] != 6400.10 || cpu != 100 {
		t.Fatal(cards, cpu)
	}
}

// The lines of a real M1 Max (llama.cpp issue 22800), then the same with every weight left on the processor.
func TestMetalIsACard(t *testing.T) {
	metal := `llama_prepare_model_devices: using device MTL0 (Apple M1 Max) (unknown id) - 21844 MiB free
load_tensors: loading model tensors, this can take a while... (mmap = true, direct_io = false)
load_tensors: offloaded 25/25 layers to GPU
load_tensors:   CPU_Mapped model buffer size =   379.71 MiB
load_tensors:  MTL0_Mapped model buffer size = 11120.23 MiB
`
	if cards, cpu, _ := Placed(metal); cards["MTL0"] != 11120.23 || cpu != 379.71 || WrongPlace(metal, nil) != "" {
		t.Error(cards, cpu)
	}
	if used := Used(metal); len(used) != 1 || used[0] != (UsedDevice{Name: "MTL0", Description: "Apple M1 Max", FreeMiB: 21844}) {
		t.Errorf("%+v", used)
	}
	if cards, cpu, _ := Placed(strings.ReplaceAll(metal, "MTL0_Mapped", "CPU_Mapped")); len(cards) != 0 || cpu < 11499 {
		t.Error(cards, cpu)
	}
}

func TestProcessorOnPurpose(t *testing.T) {
	for _, a := range [][]string{{"-ngl", "0"}, {"--n-gpu-layers=0"}, {"--device", "none"}} {
		if !AsksCPU(a) {
			t.Fatal(a)
		}
	}
	if AsksCPU([]string{"-ngl", "20", "-sm", "none"}) {
		t.Fatal("20 couches sur la carte")
	}
}

func TestMissingLibraries(t *testing.T) {
	out := "\tlibcudart.so.12 => not found\n\tlibcuda.so.1 => /usr/lib/libcuda.so.1 (0x1)\n\tlibcublas.so.12 => not found\n"
	if got := missingLibs(out); !slices.Equal(got, []string{"libcudart.so.12", "libcublas.so.12"}) {
		t.Fatal(got)
	}
}

// The Linux archives: the engine in one folder, its CUDA libraries in another.
func TestEngineFindsTheLibrariesNextToIt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "llama-b1", "llama-server")
	libs := filepath.Join(root, "cudart-b1")
	os.MkdirAll(filepath.Dir(bin), 0o755)
	os.MkdirAll(libs, 0o755)
	// fake engine: it sees the card only when its libraries are on the path
	os.WriteFile(bin, []byte("#!/bin/sh\necho 'Available devices:'\ncase \":$LD_LIBRARY_PATH:\" in *:"+libs+":*) echo '  CUDA0: RTX 3060 (11911 MiB, 11785 MiB free)';; *) echo '  (none)';; esac\n"), 0o755)
	if why := Blind(context.Background(), bin, "cuda12"); !strings.Contains(why, "no graphics card") {
		t.Fatalf("without the library: %q", why)
	}
	os.WriteFile(filepath.Join(libs, "libcudart.so.12"), nil, 0o644)
	if names, ok := Devices(context.Background(), bin); !ok || len(names) != 1 || Blind(context.Background(), bin, "cuda12") != "" {
		t.Fatal(names, ok)
	}
	if Blind(context.Background(), bin, "cpu") != "" {
		t.Fatal("the processor variant need not see a card")
	}
}

func TestServerEnvDropsSettingsAndSecrets(t *testing.T) {
	secret := []string{"LLAMA_ARG_THREADS", "llama_arg_model", "HF_TOKEN", "HUGGING_FACE_HUB_TOKEN", "MY_API_KEY", "SOME_SECRET", "DB_PASSWORD", "GH_TOKEN"}
	for _, name := range secret {
		t.Setenv(name, "x")
	}
	t.Setenv("OMNITALON_KEEP", "yes")
	env := serverEnv([]string{"CUDA_DEVICE_ORDER=PCI_BUS_ID"})
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if slices.Contains(secret, name) {
			t.Fatalf("variable passed on: %s", name)
		}
	}
	if !slices.Contains(env, "OMNITALON_KEEP=yes") || !slices.Contains(env, "CUDA_DEVICE_ORDER=PCI_BUS_ID") {
		t.Fatal("useful variable lost")
	}
}

const fitLog = `0.00.001 I llama_model_load_from_file_impl: using device CUDA0 (NVIDIA GeForce RTX 3060 (Laptop)) (0000:03:00.0) - 11785 MiB free
0.00.002 I llama_model_load_from_file_impl: skipping device Vulkan0 (NVIDIA GeForce RTX 3060) with id 0000:03:00.0 - already using device CUDA0 (NVIDIA GeForce RTX 3060) with the same id
0.00.003 I load_tensors: loading model tensors, this can take a while... (load_mode = mmap)
0.00.004 I load_tensors: offloaded 20/33 layers to GPU
0.00.005 I load_tensors:        CUDA0 model buffer size =  3000.00 MiB
0.00.006 I llama_model_load_from_file_impl: using device CUDA0 (NVIDIA GeForce RTX 3060 (Laptop)) (0000:03:00.0) - 11000 MiB free
0.00.007 I llama_model_load_from_file_impl: using device Vulkan1 (Intel(R) UHD Graphics) (unknown id) - 4000 MiB free
0.00.008 I load_tensors: loading model tensors, this can take a while... (load_mode = mmap)
0.00.009 I load_tensors: offloaded 33/33 layers to GPU
0.00.010 I load_tensors:        CUDA0 model buffer size =  5000.50 MiB
0.00.011 I load_tensors:    CUDA_Host model buffer size =   100.00 MiB
`

// The line "using device" comes before the loading of the weights, so the cut of Placed would drop it: every card counts,
// the last line of each. A description with parentheses stays whole, and the line "skipping device" is not a card.
func TestUsedDevices(t *testing.T) {
	got := Used(fitLog)
	want := []UsedDevice{
		{Name: "CUDA0", Description: "NVIDIA GeForce RTX 3060 (Laptop)", PCIID: "0000:03:00.0", FreeMiB: 11000},
		{Name: "Vulkan1", Description: "Intel(R) UHD Graphics", PCIID: "", FreeMiB: 4000},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
	cards, cpu, known := Placed(fitLog)
	if !known || cards["CUDA0"] != 5000.5 || cpu != 100 {
		t.Fatal("the last loading counts:", cards, cpu)
	}
	if n, total, ok := Offloaded(fitLog); !ok || n != 33 || total != 33 {
		t.Fatal(n, total, ok)
	}
	if _, _, ok := Offloaded("nothing"); ok {
		t.Fatal("a mute log says nothing")
	}
}

func TestPCIID(t *testing.T) {
	for in, want := range map[string]string{
		"00000000:03:00.0": "0000:03:00.0", "0000:03:00.0": "0000:03:00.0", "0000:0A:00.1": "0000:0a:00.1",
		"0000:03:00.0-v1": "0000:03:00.0", "unknown id": "", "": "", "N/A": "",
	} {
		if got := PCIID(in); got != want {
			t.Errorf("PCIID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListDevices(t *testing.T) {
	bin := buildFake(t)
	t.Setenv("FAKE_DEVICES", "CUDA0: NVIDIA GeForce RTX 3060 (Laptop) (6144 MiB, 5900 MiB free)|Vulkan1: Intel(R) UHD Graphics (16000 MiB, 15000 MiB free)|Vulkan2: odd card|MTL0: Apple M5 (18186 MiB, 18185 MiB free)|BLAS: Accelerate (0 MiB, 0 MiB free)")
	got, ok := ListDevices(context.Background(), bin)
	want := []Device{
		{"CUDA0", "NVIDIA GeForce RTX 3060 (Laptop)", 6144, 5900},
		{"Vulkan1", "Intel(R) UHD Graphics", 16000, 15000},
		{"Vulkan2", "odd card", -1, -1},
		{"MTL0", "Apple M5", 18186, 18185}, // Accelerate is a library of the processor
	}
	if !ok || !slices.Equal(got, want) {
		t.Fatalf("%v %+v", ok, got)
	}
	t.Setenv("FAKE_DEVICES", "")
	if got, ok := ListDevices(context.Background(), bin); !ok || len(got) != 0 {
		t.Fatalf("no card is an answer: %v %+v", ok, got)
	}
}

// The mark of a Vulkan engine that needs cooperative matrices off reaches every start through Env.
func TestNoCoopMatReachesTheEnvironment(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "llama-server")
	if slices.Contains(Env(bin), "GGML_VK_DISABLE_COOPMAT=1") || NoCoopMat(bin) {
		t.Fatal("not marked yet")
	}
	if err := SetNoCoopMat(bin); err != nil || !NoCoopMat(bin) || !slices.Contains(Env(bin), "GGML_VK_DISABLE_COOPMAT=1") {
		t.Fatal("marked engine must start with the variable", err)
	}
	if err := ClearNoCoopMat(bin); err != nil || NoCoopMat(bin) || ClearNoCoopMat(bin) != nil {
		t.Fatal("the mark must go, twice without error", err)
	}
}
