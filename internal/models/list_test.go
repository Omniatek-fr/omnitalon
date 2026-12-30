package models

import (
	"strings"
	"testing"
)

func TestListIsComplete(t *testing.T) {
	list, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 22 {
		t.Fatalf("%d offers, want 22", len(list))
	}
	hidden := 0
	families := map[string]bool{}
	for _, o := range list {
		families[familyOf(o)] = true
		if o.MinBuild > 13368 {
			hidden++
			if !strings.HasPrefix(o.ID, "muse-glimmer-1.5-30b/") || o.MinBuild != 13691 {
				t.Errorf("%s is hidden by build %d", o.ID, o.MinBuild)
			}
		}
		if o.Revision == "" || o.Repo == "" || o.License.ID == "" || o.License.URL == "" {
			t.Errorf("%s: incomplete %+v", o.ID, o)
		}
		var weights int
		for _, f := range o.Files {
			if f.Size <= 0 || len(f.SHA256) != 64 {
				t.Errorf("%s: %s has no size or digest", o.ID, f.Path)
			}
			if f.Role == "weights" {
				weights++
			}
		}
		if weights != 1 {
			t.Errorf("%s: %d weight files, want 1 (the first one, which the engine takes)", o.ID, weights)
		}
	}
	if hidden != 2 || len(families) != 12 {
		t.Errorf("%d hidden offers, %d models", hidden, len(families))
	}
	// A model in two parts: the weights, then the table read from the disk.
	q := offerByID(t, "qwen4-35b-a3b/ud-iq4_xs")
	if len(q.Files) != 2 || q.Files[1].Role != "disk_table" || q.Files[1].Size != 11520258240 {
		t.Errorf("qwen4 files %+v", q.Files)
	}
	if q.DownloadBytes() != 20516282464+11520258240 || int64(q.WeightsMiB()) != 20516282464>>20 {
		t.Errorf("sizes: download %d, weights %d MiB", q.DownloadBytes(), q.WeightsMiB())
	}
	if lfm := offerByID(t, "lfm3-1.7b/q4_k_m"); lfm.License.Free {
		t.Error("the LFM license must be shown before the download")
	}
	if n := offerByID(t, "nanbeige4.3-3b/q4_k_m"); len(n.Languages) != 2 || hasLang(n, "fr") || !hasLang(n, "en") {
		t.Errorf("nanbeige languages %v", n.Languages)
	}
}

// Sampling goes to the engine by name: a name it does not know is dropped without a word.
func TestSamplingKeysAreTheEngines(t *testing.T) {
	list, _ := Load()
	for _, o := range list {
		if len(o.Sampling) == 0 {
			t.Errorf("%s: no sampling", o.ID)
		}
		for k, v := range o.Sampling {
			if !samplingKeys[k] {
				t.Errorf("%s: key %q", o.ID, k)
			}
			if _, ok := v.(float64); !ok {
				t.Errorf("%s: %s is %T, the engine reads a number", o.ID, k, v)
			}
		}
	}
	if s := offerByID(t, "qwen4-35b-a3b/ud-iq2_s").Sampling; s["temp"] != 0.7 || s["top_p"] != 0.8 || s["presence_penalty"] != 1.5 {
		t.Errorf("qwen4 sampling %v", s)
	}
}

func TestListRefusals(t *testing.T) {
	offer := `{"id":"a/b","name":"A","quant":"Q","arch":"x","repo":"o/r","revision":"` + strings.Repeat("a", 40) + `",
	 "files":[{"path":"PATH","size":10,"sha256":"SUM","role":"weights"}],"ctx_train":1,"min_build":0,"license":{"id":"mit","url":"u","free":true},
	 "sampling":{"temp":0.5},"thinking":"none","reason":"reason.x"EXTRA}`
	digest := strings.Repeat("b", 64)
	mk := func(path, sum, extra string) []byte {
		o := strings.NewReplacer("PATH", path, "SUM", sum, "EXTRA", extra).Replace(offer)
		return []byte(`{"format":1,"date":"d","llamacpp_reference":1,"offers":[` + o + `]}`)
	}
	if _, err := parse(mk("m.gguf", digest, "")); err != nil {
		t.Fatalf("a good list is refused: %v", err)
	}
	for name, b := range map[string][]byte{
		"unknown field":   mk("m.gguf", digest, `,"signed":true`),
		"missing digest":  mk("m.gguf", "", ""),
		"short digest":    mk("m.gguf", "abc", ""),
		"path leaves":     mk("../m.gguf", digest, ""),
		"absolute path":   mk("/m.gguf", digest, ""),
		"backslash":       mk(`a\\m.gguf`, digest, ""),
		"unknown format":  []byte(`{"format":2,"offers":[]}`),
		"not json":        []byte(`nope`),
		"unknown sampler": []byte(strings.Replace(string(mk("m.gguf", digest, "")), `"temp"`, `"temperature"`, 1)),
	} {
		if _, err := parse(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
