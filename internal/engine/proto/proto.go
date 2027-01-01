// Package proto holds the few shared types the engine packages use: a downloadable file and the description of a
// server to start.
package proto

// File is a file to download, with the size and SHA-256 digest it must have.
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Engine locates the llama-server program.
type Engine struct {
	Kind       string `json:"kind"`
	ServerPath string `json:"server_path"`
}

// Model locates the model file.
type Model struct {
	Path string `json:"path"`
}

// Settings are the server settings the command line is built from.
type Settings struct {
	Ctx       int            `json:"ctx"`
	Parallel  int            `json:"parallel"`
	Think     string         `json:"think"`
	Sampling  map[string]any `json:"sampling"`
	ExtraArgs []string       `json:"extra_args"`
	KeepMiB   int            `json:"keep_mib"` // --fit-target: memory that the card must still report as free; 0: the engine's own margin
}

// Job describes one server to start.
type Job struct {
	ID       string   `json:"id"`
	Engine   Engine   `json:"engine"`
	Model    Model    `json:"model"`
	Settings Settings `json:"settings"`
}
