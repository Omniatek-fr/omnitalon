package models

import (
	"math"
	"os"
	"strings"
	"sync"

	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// Fit says where a model runs on this PC.
//
// Code is "card" (weights and cache on the card), "spill" (experts overflow into memory), "ram" (no usable card, all
// in memory), "no" (does not fit) or "disk" (fits, but the download leaves less than DiskReserveMiB free).
// NeedMiB is the memory needed, or the disk needed for "disk".
type Fit struct {
	Code    string `json:"code"`
	NeedMiB int    `json:"need_mib"`
}

const (
	weightsFactor  = 1.1  // weights * 1.1: buffers of the engine
	cardReserveMiB = 1024 // taken from the total when the free memory of the card is unknown, and from the limit of a Mac
	macReserveMiB  = 1024 // a measure stops below this free memory of the PC: on a Mac, the model takes from the same
	// DiskReserveMiB is what stays free on the disk after a download.
	DiskReserveMiB = 5 * 1024
	DiskSmallMiB   = 20 * 1024 // less free room holds the reserve and two or three models
	windowSlack    = 512       // cells of a sliding window held beyond its size (a batch)
)

// Shape is what the context costs for one model, from its attention layers.
type Shape struct {
	Global     int   // cache elements per token, summed over the layers that look at the whole context
	Window     int   // same, over the layers that look at a sliding window
	Span       int   // size of that window, in tokens
	FixedBytes int64 // state of the recurrent layers, whatever the context
}

// shapeOf reads the cost of the context from the keys of a header. get returns the values of a key after the
// architecture prefix: one value, or one per layer.
func shapeOf(blocks int, get func(string) []int64) Shape {
	var s Shape
	if blocks <= 0 {
		return s
	}
	scalar := func(k string) int {
		if v := get(k); len(v) == 1 {
			return int(v[0])
		}
		return 0
	}
	perLayer := func(k string, i int) int {
		v := get(k)
		switch {
		case len(v) == 1:
			return int(v[0])
		case i < len(v):
			return int(v[i])
		}
		return 0
	}
	nextn, shared := scalar("nextn_predict_layers"), scalar("attention.shared_kv_layers")
	interval := scalar("full_attention_interval")
	rec := get("attention.recurrent_layers")
	window := scalar("attention.sliding_window")
	pattern := get("attention.sliding_window_pattern")
	heads := scalar("attention.head_count")
	if heads == 0 {
		if v := get("attention.head_count"); len(v) > 0 {
			heads = int(v[0])
		}
	}
	keyLen, valLen := scalar("attention.key_length"), scalar("attention.value_length")
	if keyLen == 0 && heads > 0 {
		keyLen = scalar("embedding_length") / heads
	}
	if valLen == 0 {
		valLen = keyLen
	}
	keySWA, valSWA := scalar("attention.key_length_swa"), scalar("attention.value_length_swa")
	if keySWA == 0 {
		keySWA, valSWA = keyLen, valLen
	}
	state := int64(scalar("ssm.inner_size")) * int64(scalar("ssm.state_size")) * 4
	for i := 0; i < blocks-nextn; i++ { // the layers that predict ahead keep their cache apart
		recurrent := false
		switch {
		case len(rec) == blocks:
			recurrent = rec[i] == 1
		case interval > 0:
			recurrent = (i+1)%interval != 0
		}
		if recurrent {
			s.FixedBytes += state
			continue
		}
		kv := perLayer("attention.head_count_kv", i)
		if len(get("attention.head_count_kv")) == 0 {
			kv = heads
		}
		if kv == 0 || i >= blocks-nextn-shared {
			continue
		}
		if window > 0 && len(pattern) == blocks && pattern[i] == 1 {
			s.Window += kv * (keySWA + valSWA)
			s.Span = window + windowSlack
		} else {
			s.Global += kv * (keyLen + valLen)
		}
	}
	return s
}

// cacheMiB is the cache at a context, with 16-bit keys and values.
func (s Shape) cacheMiB(ctx int) float64 {
	cells := float64(s.Global)*float64(ctx) + float64(s.Window)*float64(min(ctx, s.Span))
	return (cells*2 + float64(s.FixedBytes)) / (1 << 20)
}

// family holds what is known about a model of the list without its file: the cost of the context (from the
// headers of its files) and the share of its weights outside the experts (from their tensor directories).
type family struct {
	Shape     Shape
	NonExpert float64
}

// families is keyed by the model, the part of an Offer ID before the "/". Two models of one architecture differ
// (qwen35 has 32 and 65 blocks), so the key is the model and not the architecture.
// The values come from the headers of the files of the list, read through HTTP range requests; the test
// TestAgainstHuggingFace (build tag hfcheck) reads them again and compares. The share outside the experts is the
// highest of the variants of the model, from their tensor directories.
var families = map[string]family{
	"lfm3-1.7b":            {Shape{Global: 6144, Window: 5120, Span: 768}, 1},
	"qwen3.5-4b":           {Shape{Global: 16384, FixedBytes: 50331648}, 1},
	"qwen3.5-9b":           {Shape{Global: 16384, FixedBytes: 50331648}, 1},
	"gemma4-e4b":           {Shape{Global: 8192, Window: 20480, Span: 1024}, 1},
	"gemma4-12b":           {Shape{Global: 8192, Window: 163840, Span: 1536}, 1},
	"nanbeige4.3-3b":       {Shape{Global: 45056}, 1},
	"ornith-1.5-9b":        {Shape{Global: 16384, FixedBytes: 50331648}, 1},
	"minicpm5-15b-a2.5b":   {Shape{Global: 14336}, 0.099},
	"qwen3.8-27b":          {Shape{Global: 32768, FixedBytes: 150994944}, 1},
	"muse-glimmer-1.5-30b": {Shape{Global: 6656, Window: 19968, Span: 2560}, 1},
	"inkling-2-mini":       {Shape{Global: 8192, Window: 40960, Span: 1536}, 0.104},
	"qwen4-35b-a3b":        {Shape{Global: 10240, FixedBytes: 62914560}, 0.15},
}

// genericShape is used for a file whose header cannot be read: the dearest dense model of the list.
func genericShape() Shape {
	var g Shape
	for _, f := range families {
		if f.NonExpert == 1 && f.Shape.cacheMiB(32768) > g.cacheMiB(32768) {
			g = f.Shape
		}
	}
	return g
}

func familyOf(o Offer) string {
	id, _, _ := strings.Cut(o.ID, "/")
	return id
}

// userHeaders caches the headers of the files of the user, by path, size and time.
var userHeaders sync.Map

type userKey struct {
	path string
	size int64
	mod  int64
}

// shapeFor returns the cost of the context and the share of the weights outside the experts.
func shapeFor(o Offer) (Shape, float64) {
	if o.Repo == "" && len(o.Files) > 0 { // a file of the user: its header is there
		p := o.Files[0].Path
		if fi, err := os.Stat(p); err == nil {
			k := userKey{p, fi.Size(), fi.ModTime().UnixNano()}
			if v, ok := userHeaders.Load(k); ok {
				m := v.(Meta)
				return m.Cache, m.NonExpert
			}
			if m, err := ReadGGUF(p); err == nil {
				userHeaders.Store(k, m)
				return m.Cache, m.NonExpert
			}
		}
		return genericShape(), -1
	}
	if f, ok := families[familyOf(o)]; ok {
		return f.Shape, f.NonExpert
	}
	return genericShape(), -1
}

// cardMiB is the memory of the card the models use: the usable card with the most memory, its free memory (its
// total minus 1 GiB when unknown) less the part kept for others. ok is false without a usable card; an integrated
// card counts as no card. A Mac has two bounds: the limit of its card, less the usual reserve, and the available memory, less
// the part kept for others. That part is never taken from the limit: what is above the limit is already left to them.
func cardMiB(m hardware.Machine, keep int) (avail int, ok bool) {
	c := m.Best()
	if c == nil || c.TotalMiB <= 0 {
		return 0, false
	}
	keep = max(keep, 0)
	if c.Kind == hardware.Unified {
		avail = c.TotalMiB - cardReserveMiB
		switch {
		case m.RAMFreeMiB > 0:
			avail = min(avail, m.RAMFreeMiB-keep)
		case m.RAMTotalMiB > 0:
			avail = min(avail, m.RAMTotalMiB-ownMiB(m.RAMTotalMiB)-keep)
		}
		return max(avail, 0), true
	}
	free := c.FreeMiB
	if free < 0 {
		free = c.TotalMiB - cardReserveMiB
	}
	return max(min(free, c.TotalMiB)-keep, 0), true
}

// ownMiB is what a PC keeps for itself in any case: 4 GiB, or a quarter of a small memory.
func ownMiB(ramTotalMiB int) int { return min(4096, max(ramTotalMiB, 0)/4) }

// ramMiB is the memory that models may take: what is left of the total after the part kept free, ownMiB or keep when it
// is more, taken from the total and from the free memory when the PC reports it (a value of 0 or less is unknown). An
// unreadable total gives 0.
func ramMiB(m hardware.Machine, keep int) int {
	if m.RAMTotalMiB <= 0 {
		return 0
	}
	keep = max(keep, ownMiB(m.RAMTotalMiB))
	if m.RAMFreeMiB > 0 {
		return max(min(m.RAMTotalMiB, m.RAMFreeMiB)-keep, 0)
	}
	return max(m.RAMTotalMiB-keep, 0)
}

// Fits says where a model runs: the weights times 1.1 plus the cache at ctx, against the card less keepMiB (see KeepMiB).
// A dense model that does not fit the card is refused; a model with experts may overflow into memory, keeping
// min(4 GiB, 25 %) of it free, except on a Mac: what overflows would stay in the same memory. Without a usable card
// everything is in memory, less keepMiB. A part of the list read from the disk (role disk_table) counts for the disk
// only. A file to download must also leave DiskReserveMiB free.
func Fits(m hardware.Machine, o Offer, ctx, keepMiB int) Fit {
	shape, nonExpert := shapeFor(o)
	var bytes int64
	for _, f := range o.Files {
		if f.Role != "disk_table" {
			bytes += f.Size
		}
	}
	weights := float64(bytes) / (1 << 20)
	cache := shape.cacheMiB(max(ctx, 0))
	need := int(math.Ceil(weights*weightsFactor + cache))
	code := "no"
	if avail, ok := cardMiB(m, keepMiB); ok {
		switch {
		case need <= avail:
			code = "card"
		case o.Experts && nonExpert > 0 && nonExpert < 1 && m.Best().Kind != hardware.Unified:
			// The card takes the part outside the experts and the cache, then as many experts as it holds.
			outside := int(math.Ceil(weights*nonExpert*weightsFactor + cache))
			if outside <= avail && need-avail <= ramMiB(m, 0) {
				code = "spill"
			}
		}
	} else if need <= ramMiB(m, keepMiB) {
		code = "ram"
	}
	if code != "no" && o.Repo != "" && m.DiskFreeMiB >= 0 {
		if disk := int(o.DownloadBytes()>>20) + 1 + DiskReserveMiB; m.DiskFreeMiB < disk {
			return Fit{Code: "disk", NeedMiB: disk}
		}
	}
	return Fit{Code: code, NeedMiB: need}
}

// FitsMiB is the size of the weights of the biggest dense model that fits at ctx, for the sentence "models up to
// about X GB fit": on the card when there is one (where is "card"), in memory otherwise ("ram"). The cache is
// that of the dearest model of the list, so every dense model of the list at or under this size fits. It is -1
// when the PC cannot tell.
func FitsMiB(m hardware.Machine, ctx, keepMiB int) (mib int, where string) {
	cache := genericShape().cacheMiB(max(ctx, 0))
	avail, ok := cardMiB(m, keepMiB)
	where = "card"
	if !ok {
		avail, where = ramMiB(m, keepMiB), "ram"
		if m.RAMTotalMiB <= 0 {
			return -1, where
		}
	}
	return max(int(math.Floor((float64(avail)-cache)/weightsFactor)), 0), where
}
