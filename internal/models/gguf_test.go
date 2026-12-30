package models

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A small GGUF writer for tests.
type kv struct {
	k string
	v any // string, uint32, []int32 (array of i32), []string (array of strings)
}

type tensorSpec struct {
	name  string
	dims  []uint64
	typ   uint32
	bytes int
}

func put32(b *bytes.Buffer, v uint32) { binary.Write(b, binary.LittleEndian, v) }
func put64(b *bytes.Buffer, v uint64) { binary.Write(b, binary.LittleEndian, v) }
func putStr(b *bytes.Buffer, s string) {
	put64(b, uint64(len(s)))
	b.WriteString(s)
}

// buildGGUF returns a file; cut bytes are removed from its end.
func buildGGUF(kvs []kv, ts []tensorSpec, cut int) []byte {
	var b bytes.Buffer
	b.WriteString("GGUF")
	put32(&b, 3)
	put64(&b, uint64(len(ts)))
	put64(&b, uint64(len(kvs)))
	for _, e := range kvs {
		putStr(&b, e.k)
		switch v := e.v.(type) {
		case string:
			put32(&b, tString)
			putStr(&b, v)
		case uint32:
			put32(&b, tU32)
			put32(&b, v)
		case []int32:
			put32(&b, tArray)
			put32(&b, tI32)
			put64(&b, uint64(len(v)))
			for _, x := range v {
				put32(&b, uint32(x))
			}
		case []string:
			put32(&b, tArray)
			put32(&b, tString)
			put64(&b, uint64(len(v)))
			for _, x := range v {
				putStr(&b, x)
			}
		}
	}
	off := uint64(0)
	for _, t := range ts {
		putStr(&b, t.name)
		put32(&b, uint32(len(t.dims)))
		for _, d := range t.dims {
			put64(&b, d)
		}
		put32(&b, t.typ)
		put64(&b, off)
		off += uint64(t.bytes+31) / 32 * 32
	}
	for b.Len()%32 != 0 {
		b.WriteByte(0)
	}
	b.Write(make([]byte, off))
	return b.Bytes()[:b.Len()-cut]
}

// lmKVs are the keys of a small language model of architecture arch.
func lmKVs(arch string, extra ...kv) []kv {
	k := []kv{
		{"general.architecture", arch}, {"general.name", "Tiny"},
		{arch + ".block_count", uint32(2)}, {arch + ".context_length", uint32(4096)},
		{arch + ".embedding_length", uint32(64)}, {arch + ".attention.head_count", uint32(4)},
		{arch + ".attention.head_count_kv", uint32(2)},
		{"tokenizer.ggml.model", "llama"}, {"tokenizer.ggml.tokens", []string{"a", "b", "c"}},
	}
	return append(k, extra...)
}

func tinyTensors() []tensorSpec {
	return []tensorSpec{
		{"token_embd.weight", []uint64{64, 32}, 0, 64 * 32 * 4},
		{"blk.0.ffn_gate_exps.weight", []uint64{64, 64}, 0, 64 * 64 * 4},
		{"output.weight", []uint64{64, 8}, 99, 64 * 8}, // a type this program does not know
	}
}

func write(t *testing.T, dir, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadGGUF(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "tiny.gguf", buildGGUF(lmKVs("llama", kv{"llama.expert_count", uint32(8)}), tinyTensors(), 0))
	m, err := ReadGGUF(p)
	if err != nil {
		t.Fatal(err)
	}
	if m.Arch != "llama" || m.Blocks != 2 || m.Experts != 8 || m.CtxTrain != 4096 || m.Name != "Tiny" {
		t.Fatalf("meta %+v", m)
	}
	// 2 layers, 2 kv heads, key and value length 64/4: 2*2*(16+16) elements per token.
	if m.Cache.Global != 128 || m.Cache.Window != 0 {
		t.Fatalf("cache %+v", m.Cache)
	}
	if m.NonExpert != -1 { // output.weight has a type the table lacks: the share is unknown
		t.Fatalf("non-expert share %v, want -1", m.NonExpert)
	}
}

func TestReadGGUFRefusals(t *testing.T) {
	dir := t.TempDir()
	good := buildGGUF(lmKVs("llama"), tinyTensors()[:2], 0)
	for name, c := range map[string]struct {
		b    []byte
		want error
	}{
		"cut in the data":   {buildGGUF(lmKVs("llama"), tinyTensors()[:2], 100), ErrTruncated},
		"cut in the header": {good[:200], ErrNotGGUF},
		"not gguf":          {[]byte("hello, this is not a model file at all"), ErrNotGGUF},
		"projector":         {buildGGUF(lmKVs("clip", kv{"general.type", "mmproj"}), tinyTensors()[:2], 0), ErrNotLM},
		"no tokenizer":      {buildGGUF([]kv{{"general.architecture", "llama"}, {"llama.block_count", uint32(2)}}, nil, 0), ErrNotLM},
		"embedding model":   {buildGGUF(lmKVs("bert"), tinyTensors()[:2], 0), ErrNotLM},
	} {
		if _, err := ReadGGUF(write(t, dir, "x.gguf", c.b)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// A file cut in the last tensor of a type the table knows is caught by its size.
	known := tinyTensors()[:2]
	if _, err := ReadGGUF(write(t, dir, "k.gguf", buildGGUF(lmKVs("llama"), known, 1))); !errors.Is(err, ErrTruncated) {
		t.Errorf("cut by one byte: %v", err)
	}
	if m, err := ReadGGUF(write(t, dir, "g.gguf", good)); err != nil || m.NonExpert <= 0 || m.NonExpert >= 1 {
		t.Errorf("complete file: %+v %v", m, err)
	}
}

// shapeOf on the keys of real models (values read from their headers).
func TestShapes(t *testing.T) {
	keys := func(m map[string][]int64) func(string) []int64 { return func(k string) []int64 { return m[k] } }
	rec := make([]int64, 41)
	for i := range rec {
		rec[i] = 1
		if i%4 == 3 || i == 40 {
			rec[i] = 0
		}
	}
	// qwen4exp: 41 blocks, one is the layer that predicts ahead; 10 layers of attention with 2 heads of 256+256.
	q4 := shapeOf(41, keys(map[string][]int64{"attention.head_count": {16}, "attention.head_count_kv": {2},
		"attention.key_length": {256}, "attention.value_length": {256}, "nextn_predict_layers": {1},
		"attention.recurrent_layers": rec, "ssm.inner_size": {4096}, "ssm.state_size": {128}}))
	if q4.Global != 10*2*512 || q4.FixedBytes != 30*2<<20 {
		t.Errorf("qwen4 shape %+v", q4)
	}
	// The llama.cpp discussion on this model (33665) gives about 10.7 KiB per token with a q8_0 cache.
	if kib := float64(q4.Global) * 34 / 32 / 1024; kib < 10.2 || kib > 11.2 {
		t.Errorf("qwen4: %.2f KiB per token in q8_0, published about 10.7", kib)
	}
	// lfm3: per-layer heads with zeros for the convolution layers, a window on some of the others.
	kvh := make([]int64, 24)
	pat := make([]int64, 24)
	for i := 2; i < 24; i += 2 {
		kvh[i] = 4
	}
	for i := 4; i < 24; i += 4 {
		pat[i] = 1
	}
	l := shapeOf(24, keys(map[string][]int64{"attention.head_count": {16}, "attention.head_count_kv": kvh,
		"attention.key_length": {128}, "attention.value_length": {128}, "attention.sliding_window": {256},
		"attention.sliding_window_pattern": pat}))
	if l.Global != 6*1024 || l.Window != 5*1024 || l.Span != 256+windowSlack {
		t.Errorf("lfm3 shape %+v", l)
	}
	// gemma4 E4B: the last 18 of 42 layers share the cache of the others.
	gp := make([]int64, 42)
	for i := range gp {
		if i%6 != 5 {
			gp[i] = 1
		}
	}
	g := shapeOf(42, keys(map[string][]int64{"attention.head_count": {8}, "attention.head_count_kv": {2},
		"attention.key_length": {512}, "attention.value_length": {512}, "attention.key_length_swa": {256},
		"attention.value_length_swa": {256}, "attention.sliding_window": {512}, "attention.sliding_window_pattern": gp,
		"attention.shared_kv_layers": {18}}))
	if g.Global != 4*2*1024 || g.Window != 20*2*512 {
		t.Errorf("gemma4 shape %+v", g)
	}
}

// A header that promises billions of layers must be refused at once, not looped over.
func TestHugeBlockCount(t *testing.T) {
	kvs := lmKVs("llama")
	for i := range kvs {
		if kvs[i].k == "llama.block_count" {
			kvs[i].v = uint32(4000000000)
		}
	}
	p := write(t, t.TempDir(), "huge.gguf", buildGGUF(kvs, tinyTensors()[:2], 0))
	start := time.Now()
	if _, err := FromFile(p); err == nil {
		t.Error("accepted")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
}
