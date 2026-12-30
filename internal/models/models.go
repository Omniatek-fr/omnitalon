// Package models holds the dated list of models the program proposes, their downloads and what fits in memory.
package models

type File struct {
	Path   string `json:"path"` // inside the repository
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Role   string `json:"role"` // "weights" | "disk_table" (read from the disk, not loaded in memory)
}

type License struct {
	ID   string `json:"id"`
	URL  string `json:"url"`
	Free bool   `json:"free"` // false: shown before the download
}

type Offer struct {
	ID        string         `json:"id"` // model and quantization: "qwen3.5-4b/q4_k_m"; "user/<name>" for a file of the user
	Name      string         `json:"name"`
	Quant     string         `json:"quant"`
	Arch      string         `json:"arch"`
	Repo      string         `json:"repo,omitempty"`
	Revision  string         `json:"revision,omitempty"`
	Files     []File         `json:"files"`
	Experts   bool           `json:"experts"`
	CtxTrain  int            `json:"ctx_train"`
	MinBuild  int            `json:"min_build"`
	Languages []string       `json:"languages"`
	License   License        `json:"license"`
	Sampling  map[string]any `json:"sampling"`
	Thinking  string         `json:"thinking"` // "switchable" | "always" | "none"
	Reason    string         `json:"reason"`   // key of the sentence that explains the choice
	SourceURL string         `json:"source_url,omitempty"`
}

// WeightsMiB is what has to fit in memory.
func (o Offer) WeightsMiB() int {
	var n int64
	for _, f := range o.Files {
		if f.Role != "disk_table" {
			n += f.Size
		}
	}
	return int(n >> 20)
}

// DownloadBytes is everything to fetch.
func (o Offer) DownloadBytes() int64 {
	var n int64
	for _, f := range o.Files {
		n += f.Size
	}
	return n
}
