// Package engine installs the pinned llama.cpp in its variants (CUDA 13, CUDA 12, Vulkan, Metal, processor) and a tiny model,
// picks the variant that suits a PC, and proves that a variant computes sanely and on the card.
package engine

import (
	"fmt"
	"runtime"
)

// Asset is a file downloaded from the network. The digest is checked before the file is used.
type Asset struct {
	Name, URL, SHA256 string
	Size              int64
}

// Build is the llama.cpp release the program ships with. It is written here and nowhere else.
const Build = "b13368"

// Variant is a way to build llama.cpp: one folder each, side by side.
type Variant string

const (
	CUDA13 Variant = "cuda13"
	CUDA12 Variant = "cuda12"
	Vulkan Variant = "vulkan"
	Metal  Variant = "metal"
	CPU    Variant = "cpu"
)

// OnCard tells whether the variant computes on a graphics card.
func (v Variant) OnCard() bool { return v != CPU }

// Options are the options that a variant always needs. The build for Macs holds both ways to compute: on its processor alone,
// it must be told to leave the card. -ngl 0 would not do, the engine would still send it the big batches.
func (v Variant) Options() []string {
	if v == CPU && runtime.GOOS == "darwin" {
		return []string{"--device", "none"}
	}
	return nil
}

const (
	llamaRelease = "https://github.com/ggml-org/llama.cpp/releases/download/" + Build + "/"
	// The model revision is a commit, so the URL always serves the same bytes.
	modelRevision = "99dd1a73db5a37100bd4ae633f4cfce6560e1567"
)

// TinyModel is a 260K-parameter model: it produces text, nothing more, and weighs about one megabyte.
var TinyModel = Asset{
	Name:   "stories260K.gguf",
	URL:    "https://huggingface.co/ggml-org/tiny-llamas/resolve/" + modelRevision + "/stories260K.gguf",
	SHA256: "047bf46455a544931cff6fef14d7910154c56afbc23ab1c5e56a72e69912c04b",
	Size:   1185376,
}

func release(name, sha string, size int64) Asset {
	return Asset{Name: name, URL: llamaRelease + name, SHA256: sha, Size: size}
}

type platform struct {
	goos, goarch string
	v            Variant
}

// archOf is the processor of the pinned builds of a system, or the one of this program on its own system.
func archOf(goos string) string {
	if goos == runtime.GOOS {
		return runtime.GOARCH
	}
	if goos == "darwin" {
		return "arm64"
	}
	return "amd64"
}

// The archive for Macs holds the card and the processor.
var macArchive = []Asset{
	release("llama-b13368-bin-macos-arm64.tar.gz", "615d610946ca893197d29d6fe4fced29db4a65aafc06c6883617902cdf8b066c", 17629551),
}

// archives lists, for each system, processor and variant, the archives to extract in one folder: the engine first, then the CUDA
// libraries. Sizes and digests come from the release b13368 itself.
var archives = map[platform][]Asset{
	{"windows", "amd64", CPU}: {
		release("llama-b13368-bin-win-cpu-x64.zip", "6ddc1b22f4d41c191097cb1474e6ccc64d76f006c2b178cb04c61e64cddc103f", 27446602),
	},
	{"windows", "amd64", Vulkan}: {
		release("llama-b13368-bin-win-vulkan-x64.zip", "77549767d85ad0fa04d8c5823394baad7b24ee032e2f444b065c65d51e125a07", 30696248),
	},
	{"windows", "amd64", CUDA12}: {
		release("llama-b13368-bin-win-cuda-12.4-x64.zip", "3295675782a69300436556f588fc56c3bd09200c6c9a259aca1114c0bcd56654", 389543210),
		release("cudart-llama-bin-win-cuda-12.4-x64.zip", "8c79a9b226de4b3cacfd1f83d24f962d0773be79f1e7b75c6af4ded7e32ae1d6", 391443627),
	},
	{"windows", "amd64", CUDA13}: {
		release("llama-b13368-bin-win-cuda-13.5-x64.zip", "587ec596e095bfdfa796197e47a8cd7116e580bf654d853f46fa5dd6e4efe70e", 229711961),
		release("cudart-llama-bin-win-cuda-13.5-x64.zip", "c2bf4cc202bfbaaa7a0b75f5082457c3811326947bb216059b72839d844e9cba", 426314199),
	},
	{"linux", "amd64", CPU}: {
		release("llama-b13368-bin-ubuntu-x64.tar.gz", "20bc773e5520fd593df1cd7f51d9845f4b7e565296fbda940db739727358ba83", 24501903),
	},
	{"linux", "amd64", Vulkan}: {
		release("llama-b13368-bin-ubuntu-vulkan-x64.tar.gz", "cf3808175fe69d93f2b5283a9585638603cb61a7b4e6bb7e03fc2f8994ebddd5", 29003767),
	},
	{"linux", "amd64", CUDA12}: {
		release("llama-b13368-bin-ubuntu-cuda-12.8-x64.tar.gz", "ded84158a9ea5af84349398dee449a17ab266584a2aa77ddfd1cf8dd7729cf82", 242645820),
		release("cudart-llama-b13368-bin-ubuntu-cuda-12.8-x64.tar.gz", "c9bd3c9415eecbd5295e160845264d153e6715977be83b3469130d2900f5bc22", 594379620),
	},
	{"darwin", "arm64", Metal}: macArchive,
	{"darwin", "arm64", CPU}:   macArchive,
}

// archivesFor returns the archives of a variant on a system. Linux has no CUDA 13 build in the pinned list.
func archivesFor(goos, goarch string, v Variant) ([]Asset, error) {
	if list, ok := archives[platform{goos, goarch, v}]; ok {
		return list, nil
	}
	return nil, fmt.Errorf("no pinned llama.cpp %s build for %s/%s", v, goos, goarch)
}

// Archives returns the archives of a variant for the running system: the engine first, then the CUDA libraries.
func Archives(v Variant) ([]Asset, error) {
	return archivesFor(runtime.GOOS, runtime.GOARCH, v)
}

// minGlibc is the oldest glibc each variant runs on, read from the versioned symbols of the b13368 Linux builds: the
// processor and Vulkan builds ask for 2.34, the CUDA library for 2.38. Only Linux has such a limit.
var minGlibc = map[Variant][2]int{CPU: {2, 34}, Vulkan: {2, 34}, CUDA12: {2, 38}, CUDA13: {2, 38}}

// MinGlibc returns the glibc version a variant needs on Linux.
func MinGlibc(v Variant) (major, minor int) {
	m := minGlibc[v]
	return m[0], m[1]
}
