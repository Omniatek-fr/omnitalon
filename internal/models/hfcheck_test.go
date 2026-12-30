//go:build hfcheck

package models

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"
)

// Run with: go test -tags hfcheck -run TestAgainstHuggingFace -v ./internal/models
// It reads the public API and the first megabytes of each first file, no account, nothing is downloaded in full.

func getJSON(t *testing.T, url string, v any) int {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode == 200 {
		if err := json.NewDecoder(r.Body).Decode(v); err != nil {
			t.Fatal(err)
		}
	}
	return r.StatusCode
}

// head returns the first n bytes of a file of the list.
func head(url string, n int64) ([]byte, error) {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", n-1))
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	return io.ReadAll(r.Body)
}

func TestAgainstHuggingFace(t *testing.T) {
	offers, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	type tree struct {
		Type string `json:"type"`
		Path string `json:"path"`
		Size int64  `json:"size"`
		LFS  struct {
			OID string `json:"oid"`
		} `json:"lfs"`
	}
	trees := map[string][]tree{}
	seen := map[string]bool{}
	for _, o := range offers {
		key := o.Repo + "@" + o.Revision
		if !seen[key] {
			seen[key] = true
			var info struct {
				Gated any    `json:"gated"`
				SHA   string `json:"sha"`
			}
			if code := getJSON(t, "https://huggingface.co/api/models/"+o.Repo+"?expand[]=gated&expand[]=sha", &info); code != 200 || info.Gated != false {
				t.Errorf("%s: status %d, gated %v", o.Repo, code, info.Gated)
			}
			if info.SHA != o.Revision {
				t.Logf("%s: the repository moved on (head %s), the pinned revision stays", o.Repo, info.SHA)
			}
			var tr []tree
			if code := getJSON(t, "https://huggingface.co/api/models/"+o.Repo+"/tree/"+o.Revision+"?recursive=true", &tr); code != 200 {
				t.Errorf("%s: tree status %d", o.Repo, code)
			}
			trees[key] = tr
		}
		for _, f := range o.Files {
			found := false
			for _, x := range trees[key] {
				if x.Path == f.Path {
					found = true
					if x.Size != f.Size || x.LFS.OID != f.SHA256 {
						t.Errorf("%s %s: size %d/%d digest %s/%s", o.ID, f.Path, f.Size, x.Size, f.SHA256, x.LFS.OID)
					}
				}
			}
			if !found {
				t.Errorf("%s: %s is not in the repository", o.ID, f.Path)
			}
		}
		if f, ok := families[familyOf(o)]; !ok {
			t.Errorf("%s: no entry in families", o.ID)
		} else if f.Shape == (Shape{}) {
			t.Errorf("%s: empty shape", o.ID)
		}
	}
	// The table of shapes against the header of the first file of each model.
	done := map[string]bool{}
	for _, o := range offers {
		fam := familyOf(o)
		if done[fam] {
			continue
		}
		done[fam] = true
		var h header
		for n := int64(4 << 20); ; n *= 4 {
			b, err := head("https://huggingface.co/"+o.Repo+"/resolve/"+o.Revision+"/"+o.Files[0].Path, n)
			if err != nil {
				t.Fatal(err)
			}
			h, err = parseHeader(bytes.NewReader(b), 0)
			if err == nil {
				break
			}
			if n > 256<<20 {
				t.Fatalf("%s: %v", o.ID, err)
			}
		}
		got := family{h.meta.Cache, h.meta.NonExpert}
		if os.Getenv("HF_PRINT") != "" {
			fmt.Printf("%q: {Shape{Global: %d, Window: %d, Span: %d, FixedBytes: %d}, %.3f}, // blocks %d experts %d ctx %d\n", fam, got.Shape.Global, got.Shape.Window, got.Shape.Span, got.Shape.FixedBytes, got.NonExpert, h.meta.Blocks, h.meta.Experts, h.meta.CtxTrain)
		}
		want := families[fam]
		if d := got.NonExpert - want.NonExpert; d > 0.01 || d < -0.01 {
			t.Errorf("%s: share outside the experts %.3f in the header, %.3f in the table", fam, got.NonExpert, want.NonExpert)
		}
		if got.Shape != want.Shape {
			t.Errorf("%s: shape %+v in the header, %+v in the table", fam, got.Shape, want.Shape)
		}
		if (h.meta.Experts > 0) != o.Experts || h.meta.Arch != o.Arch || h.meta.CtxTrain != o.CtxTrain {
			t.Errorf("%s: header says arch %s experts %d ctx %d", o.ID, h.meta.Arch, h.meta.Experts, h.meta.CtxTrain)
		}
	}
}
