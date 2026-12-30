package models

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Meta is what the header of a GGUF file says about the model. A value the header does not hold is 0, except
// NonExpert, which is -1 then.
type Meta struct {
	Arch     string
	Blocks   int
	Experts  int // experts per layer, 0 for a dense model
	CtxTrain int

	Name      string  // general.name
	Cache     Shape   // what the context costs, from the attention keys
	NonExpert float64 // share of the tensor bytes outside the experts, -1 when unknown
	MTP       bool    // it holds a head that predicts several tokens
	SplitNo   int     // 1-based part number, 0 when the file is not split
	SplitOf   int     // number of parts
}

var (
	// ErrNotGGUF: the file does not start with the GGUF magic or its header is unreadable.
	ErrNotGGUF = errors.New("not a GGUF file")
	// ErrTruncated: the header promises more bytes than the file holds (a download cut short).
	ErrTruncated = errors.New("GGUF file is truncated")
	// ErrNotLM: a GGUF that is not a language model (projector, adapter, embedding model, matrix of weights).
	ErrNotLM = errors.New("GGUF file is not a language model")
)

const (
	maxHeader  = 256 << 20 // the tokenizer tables are the bulk of a header
	maxTensors = 1 << 16
	maxBlocks  = 4096 // no language model has more layers
)

// ReadGGUF reads the header of a GGUF file. It refuses a file cut short (ErrTruncated) and one that is not a
// language model (ErrNotLM).
func ReadGGUF(path string) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Meta{}, err
	}
	h, err := parseHeader(f, fi.Size())
	if err != nil {
		return Meta{}, err
	}
	if err := h.checkLM(); err != nil {
		return Meta{}, err
	}
	return h.meta, nil
}

type header struct {
	meta   Meta
	typ    string // general.type
	tokens bool   // a tokenizer is present
	pooled bool   // an embedding model
}

func (h header) checkLM() error {
	switch {
	case h.typ != "" && h.typ != "model":
		return ErrNotLM
	case !h.tokens, h.meta.Blocks <= 0, h.pooled:
		return ErrNotLM
	}
	for _, bad := range []string{"clip", "bert", "whisper", "mmproj"} {
		if strings.Contains(h.meta.Arch, bad) {
			return ErrNotLM
		}
	}
	return nil
}

// reader counts what it reads and refuses to go past maxHeader.
type reader struct {
	r   *bufio.Reader
	n   int64
	err error
}

func (r *reader) read(p []byte) bool {
	if r.err != nil {
		return false
	}
	if r.n+int64(len(p)) > maxHeader {
		r.err = ErrNotGGUF
		return false
	}
	n, err := io.ReadFull(r.r, p)
	r.n += int64(n)
	if err != nil {
		r.err = ErrNotGGUF
		return false
	}
	return true
}

func (r *reader) discard(n int64) {
	if r.err != nil {
		return
	}
	if n < 0 || r.n+n > maxHeader {
		r.err = ErrNotGGUF
		return
	}
	d, err := r.r.Discard(int(n))
	r.n += int64(d)
	if err != nil {
		r.err = ErrNotGGUF
	}
}

func (r *reader) u32() uint32 {
	var b [4]byte
	if !r.read(b[:]) {
		return 0
	}
	return binary.LittleEndian.Uint32(b[:])
}

func (r *reader) u64() uint64 {
	var b [8]byte
	if !r.read(b[:]) {
		return 0
	}
	return binary.LittleEndian.Uint64(b[:])
}

func (r *reader) str(keep bool) string {
	n := r.u64()
	if r.err != nil {
		return ""
	}
	if n > 1<<24 {
		r.err = ErrNotGGUF
		return ""
	}
	if !keep {
		r.discard(int64(n))
		return ""
	}
	b := make([]byte, n)
	r.read(b)
	return string(b)
}

// GGUF value types.
const (
	tU8, tI8, tU16, tI16, tU32, tI32, tF32, tBool, tString, tArray, tU64, tI64, tF64 = 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12
)

var scalarSize = map[uint32]int{tU8: 1, tI8: 1, tU16: 2, tI16: 2, tU32: 4, tI32: 4, tF32: 4, tBool: 1, tU64: 8, tI64: 8, tF64: 8}

// num reads an integer or boolean of the given type.
func (r *reader) num(t uint32) int64 {
	var b [8]byte
	n := scalarSize[t]
	if !r.read(b[:n]) {
		return 0
	}
	switch t {
	case tU8, tBool:
		return int64(b[0])
	case tI8:
		return int64(int8(b[0]))
	case tU16:
		return int64(binary.LittleEndian.Uint16(b[:]))
	case tI16:
		return int64(int16(binary.LittleEndian.Uint16(b[:])))
	case tU32:
		return int64(binary.LittleEndian.Uint32(b[:]))
	case tI32:
		return int64(int32(binary.LittleEndian.Uint32(b[:])))
	case tU64, tI64:
		return int64(binary.LittleEndian.Uint64(b[:]))
	}
	return 0 // floats: no key we read is one
}

// skip discards a value, nested arrays included (one level of nesting at most).
func (r *reader) skip(t uint32, depth int) {
	if n, ok := scalarSize[t]; ok {
		r.discard(int64(n))
		return
	}
	switch t {
	case tString:
		r.str(false)
	case tArray:
		if depth > 1 {
			r.err = ErrNotGGUF
			return
		}
		et := r.u32()
		n := r.u64()
		if r.err != nil {
			return
		}
		if sz, ok := scalarSize[et]; ok {
			if n > maxHeader {
				r.err = ErrNotGGUF
				return
			}
			r.discard(int64(n) * int64(sz))
			return
		}
		for i := uint64(0); i < n && r.err == nil; i++ {
			r.skip(et, depth+1)
		}
	default:
		r.err = ErrNotGGUF
	}
}

// wanted are the numeric keys read, by name after the architecture prefix.
var wanted = map[string]bool{
	"block_count": true, "context_length": true, "expert_count": true, "embedding_length": true,
	"attention.head_count": true, "attention.head_count_kv": true, "attention.key_length": true,
	"attention.value_length": true, "attention.key_length_swa": true, "attention.value_length_swa": true,
	"attention.sliding_window": true, "attention.sliding_window_pattern": true,
	"attention.shared_kv_layers": true, "attention.recurrent_layers": true, "full_attention_interval": true,
	"nextn_predict_layers": true, "ssm.inner_size": true, "ssm.state_size": true, "pooling_type": true,
}

// parseHeader reads the header and the tensor directory. size is the size of the file: when it is positive, the
// tensors must fit in it.
func parseHeader(src io.Reader, size int64) (header, error) {
	r := &reader{r: bufio.NewReaderSize(src, 1<<16)}
	var magic [4]byte
	if !r.read(magic[:]) || string(magic[:]) != "GGUF" {
		return header{}, ErrNotGGUF
	}
	version := r.u32()
	tensors := r.u64()
	kvs := r.u64()
	if r.err != nil || version < 2 || version > 3 || tensors > maxTensors || kvs > 1<<16 {
		return header{}, ErrNotGGUF
	}
	var h header
	h.meta.NonExpert = -1
	nums := map[string][]int64{} // full key -> values
	alignment := int64(32)
	for i := uint64(0); i < kvs; i++ {
		key := r.str(true)
		t := r.u32()
		if r.err != nil {
			return header{}, ErrNotGGUF
		}
		switch {
		case key == "general.architecture" && t == tString:
			h.meta.Arch = r.str(true)
		case key == "general.name" && t == tString:
			h.meta.Name = r.str(true)
		case key == "general.type" && t == tString:
			h.typ = r.str(true)
		case key == "general.alignment" && t == tU32:
			if a := r.num(t); a > 0 && a&(a-1) == 0 {
				alignment = a
			}
		case (key == "split.no" || key == "split.count") && scalarSize[t] > 0:
			v := int(r.num(t))
			if key == "split.no" {
				h.meta.SplitNo = v + 1 // the key is 0-based
			} else {
				h.meta.SplitOf = v
			}
		case key == "tokenizer.ggml.tokens" || key == "tokenizer.ggml.model":
			h.tokens = true
			r.skip(t, 0)
		case wantedKey(key) && scalarSize[t] > 0:
			nums[key] = []int64{r.num(t)}
		case wantedKey(key) && t == tArray:
			et := r.u32()
			n := r.u64()
			if _, ok := scalarSize[et]; !ok || n > 1<<14 {
				r.err = ErrNotGGUF
				break
			}
			v := make([]int64, 0, n)
			for j := uint64(0); j < n && r.err == nil; j++ {
				v = append(v, r.num(et))
			}
			nums[key] = v
		default:
			r.skip(t, 0)
		}
		if r.err != nil {
			return header{}, ErrNotGGUF
		}
	}
	arch := h.meta.Arch
	get := func(suffix string) []int64 { return nums[arch+"."+suffix] }
	if v := get("block_count"); len(v) == 1 {
		h.meta.Blocks = int(v[0])
	}
	if v := get("context_length"); len(v) == 1 {
		h.meta.CtxTrain = int(v[0])
	}
	if v := get("expert_count"); len(v) == 1 {
		h.meta.Experts = int(v[0])
	}
	if h.meta.Blocks < 0 || h.meta.Blocks > maxBlocks { // shapeOf loops once per block
		return header{}, ErrNotGGUF
	}
	h.pooled = len(get("pooling_type")) > 0
	if v := get("nextn_predict_layers"); len(v) > 0 && v[0] > 0 {
		h.meta.MTP = true
	}
	h.meta.Cache = shapeOf(h.meta.Blocks, get)

	// Tensor directory: names, types, offsets.
	type tensor struct {
		expert bool
		typ    uint32
		elems  uint64
		off    uint64
	}
	ts := make([]tensor, 0, tensors)
	for i := uint64(0); i < tensors; i++ {
		name := r.str(true)
		nd := r.u32()
		if nd > 8 {
			return header{}, ErrNotGGUF
		}
		elems := uint64(1)
		for d := uint32(0); d < nd; d++ {
			elems *= r.u64()
		}
		typ := r.u32()
		off := r.u64()
		if r.err != nil {
			return header{}, ErrNotGGUF
		}
		ts = append(ts, tensor{expert: strings.Contains(name, "_exps"), typ: typ, elems: elems, off: off})
	}
	dataStart := (r.n + alignment - 1) / alignment * alignment
	var total, expert, extent uint64
	known := true
	for _, t := range ts {
		sz, ok := tensorBytes(t.typ, t.elems)
		if !ok { // a type this program does not know: the gap to the next tensor is its size
			known = false
			sz = 1
			for _, u := range ts {
				if u.off > t.off && (sz == 1 || u.off-t.off < sz) {
					sz = u.off - t.off
				}
			}
		}
		total += sz
		if t.expert {
			expert += sz
		}
		extent = max(extent, t.off+sz)
	}
	if known && total > 0 {
		h.meta.NonExpert = 1 - float64(expert)/float64(total)
	}
	if size > 0 && int64(extent)+dataStart > size {
		return header{}, ErrTruncated
	}
	return h, nil
}

func wantedKey(key string) bool {
	i := strings.IndexByte(key, '.')
	return i > 0 && wanted[key[i+1:]]
}

// ggml types: elements per block, bytes per block. Types not listed are measured from the offsets.
var ggmlType = map[uint32][2]uint64{
	0: {1, 4}, 1: {1, 2}, 2: {32, 18}, 3: {32, 20}, 6: {32, 22}, 7: {32, 24}, 8: {32, 34}, 9: {32, 36},
	10: {256, 84}, 11: {256, 110}, 12: {256, 144}, 13: {256, 176}, 14: {256, 210}, 15: {256, 292},
	16: {256, 66}, 17: {256, 74}, 18: {256, 98}, 19: {256, 50}, 20: {32, 18}, 21: {256, 110}, 22: {256, 82},
	23: {256, 136}, 24: {1, 1}, 25: {1, 2}, 26: {1, 4}, 27: {1, 8}, 28: {1, 8}, 29: {256, 56}, 30: {1, 2},
	34: {256, 54}, 35: {256, 66}, 39: {32, 17}, 40: {64, 36},
}

func tensorBytes(typ uint32, elems uint64) (uint64, bool) {
	b, ok := ggmlType[typ]
	if !ok {
		return 0, false
	}
	return elems / b[0] * b[1], true
}

var partName = regexp.MustCompile(`^(.*)-(\d{5})-of-(\d{5})\.gguf$`)

// annex files are never a model of their own.
func annex(name string) bool {
	n := strings.ToLower(name)
	for _, p := range []string{"mmproj", "mtp", "dflash", "dspark", "imatrix"} {
		if strings.HasPrefix(n, p) || strings.Contains(n, "-"+p) {
			return true
		}
	}
	return !strings.HasSuffix(n, ".gguf")
}

// parts returns the files of the model whose first (or only) file is path, or an error when a part is missing.
func parts(path string) ([]string, error) {
	m := partName.FindStringSubmatch(filepath.Base(path))
	if m == nil {
		return []string{path}, nil
	}
	n, _ := strconv.Atoi(m[3])
	out := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		p := filepath.Join(filepath.Dir(path), fmt.Sprintf("%s-%05d-of-%05d.gguf", m[1], i, n))
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("part %d of %d is missing: %w", i, n, err)
		}
		out = append(out, p)
	}
	return out, nil
}
