// Package measure plays one step at a time on a loaded model: a speed, a check, a question.
package measure

import (
	"context"
	"encoding/json"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
)

// Needs of the user.
const (
	Chat      = "chat"
	Documents = "documents"
	Code      = "code"
	Tools     = "tools"
	Reason    = "reason"
)

// Kinds of step.
const (
	Warmup   = "warmup"
	Check    = "check"    // one easy question with a known answer: is the engine sane on this card?
	Write    = "write"    // 256 tokens written; Item: "" or the need, Code writes code; Pass: one of three texts
	Read     = "read"     // Item: number of tokens read
	Needles  = "needles"  // Item: size of the window; five hidden codes
	Question = "question" // Item: id of the question in the bank
)

// Stages of a trial.
const (
	Triage  = "triage"
	Quality = "quality"
	Tune1   = "tune1"
	Tune2   = "tune2"
	Control = "control"
	Night   = "night"
)

// Config is a way to run a model: everything that changes a measure.
type Config struct {
	ModelID  string         `json:"model_id"`
	Files    []string       `json:"files"`   // paths on this PC, first part first
	Variant  string         `json:"variant"` // "cuda13" | "cuda12" | "vulkan" | "metal" | "cpu"
	Ctx      int            `json:"ctx"`
	Think    bool           `json:"think"`
	Sampling map[string]any `json:"sampling"`
	KeepMiB  int            `json:"keep_mib"`          // memory left to the other programs: trial.KeepMiB
	FitMiB   int            `json:"fit_mib,omitempty"` // the same for the engine: models.FitTarget; 0 in an older trial: KeepMiB
	Settings []string       `json:"settings"`          // stable names of the settings tried: "ub/1024", "cache/q8"
	Args     []string       `json:"args"`              // the llama-server options of these settings
}

type Step struct {
	Stage string `json:"stage"`
	Kind  string `json:"kind"`
	Item  string `json:"item"`
	Pass  int    `json:"pass"` // from 1; also the seed of a question
	Lang  string `json:"lang"` // language of the question
}

// Reading is the result of a step that was played to its end. It is written once and never changed.
type Reading struct {
	WallS       float64         `json:"wall_s"`
	TTFTS       float64         `json:"ttft_s"`
	ReadTPS     float64         `json:"read_tps"`
	WriteTPS    float64         `json:"write_tps"`
	ReadTokens  int             `json:"read_tokens"`
	WriteTokens int             `json:"write_tokens"`
	ThinkTokens int             `json:"think_tokens"`
	Cut         bool            `json:"cut"`             // stopped by the length limit
	State       sandbox.State   `json:"state,omitempty"` // questions, check and needles
	Partial     *float64        `json:"partial,omitempty"`
	Detail      string          `json:"detail,omitempty"`
	Answer      json.RawMessage `json:"answer,omitempty"`
	Fault       *fault.Fault    `json:"fault,omitempty"` // a failure of the model, worth recording
}

// Loaded describes a model once it answers.
type Loaded struct {
	LoadS       float64            `json:"load_s"`
	Ctx         int                `json:"ctx"`
	CtxTrain    int                `json:"ctx_train"`
	CardLayers  int                `json:"card_layers"`
	TotalLayers int                `json:"total_layers"`
	OnCard      bool               `json:"on_card"`
	CardMiB     map[string]float64 `json:"card_mib"` // weights placed on each card
	CardUsedMiB int                `json:"card_used_mib"`
	CardFreeMiB int                `json:"card_free_mib"`
	RAMFreeMiB  int                `json:"ram_free_mib"`
	Command     []string           `json:"command"`
}

// Live is what the model is doing now.
type Live struct {
	Phase  string  `json:"phase"` // "" | "load" | "read" | "think" | "write"
	TPS    float64 `json:"tps"`
	Tokens int     `json:"tokens"`
}

// Bench runs models. The real one drives llama-server; tests use a fake one.
type Bench interface {
	// Load starts the model with this configuration. It does nothing when it is already the one loaded.
	// A *fault.Fault error is the model's (memory, card not used, does not start); any other error is ours.
	Load(ctx context.Context, c Config) (Loaded, error)
	// Play plays a step. An error means that nothing must be recorded: interrupted, or the engine died.
	Play(ctx context.Context, s Step) (Reading, error)
	Live() Live
	Close() error
}
