// Package api is the contract between the program and its interface: JSON types, codes and numbers, no sentence.
// web/src/api.ts mirrors this file.
package api

import (
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
)

// PC is step 1.
type PC struct {
	Machine  hardware.Machine `json:"machine"`
	FitsMiB  int              `json:"fits_mib"` // biggest model that fits on the card (or in memory without a card), -1 unknown
	Where    string           `json:"where"`    // "card" | "ram": what FitsMiB is about
	Present  []Present        `json:"present"`  // models already on this PC
	Folder   string           `json:"folder"`   // where models are stored
	Hosts    []string         `json:"hosts"`    // every host the program may contact
	Version  string           `json:"version"`
	Warnings []fault.Fault    `json:"warnings"`
}

type Present struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	SizeMiB int    `json:"size_mib"`
	Ours    bool   `json:"ours"` // downloaded by the program
}

// Need is step 2, kept as a draft until the plan is accepted.
type Need struct {
	Need     string `json:"need"`      // "chat" | "documents" | "code" | "tools" | "reason"
	Length   string `json:"length"`    // "messages" | "pages" | "huge"
	Priority string `json:"priority"`  // "fast" | "balanced" | "quality"
	Shared   bool   `json:"shared"`    // the PC is used for something else meanwhile
	Formula  string `json:"formula"`   // "express" | "full" | "night"
	TestLang string `json:"test_lang"` // "fr" | "en"
	// KeepMiB is the memory left to the other programs of a shared PC; 0: the one that this PC advises. A trial holds the real one.
	KeepMiB int `json:"keep_mib"`
	// Processor leaves the card alone: other programs hold it, or it is too small.
	Processor bool `json:"processor"`
}

// Keep is what the user may leave to the other programs of a shared PC.
type Keep struct {
	Where      string       `json:"where"` // "card" | "ram": the memory it is taken from; on a Mac "card" is the whole memory
	AdvisedMiB int          `json:"advised_mib"`
	Choices    []KeepChoice `json:"choices"` // smallest first, the advised one among them
}

// KeepChoice is an amount and its effect.
type KeepChoice struct {
	KeepMiB int    `json:"keep_mib"`
	Model   string `json:"model"`    // the biggest of the list that fits whole, "" when none does
	SizeMiB int    `json:"size_mib"` // of its weights
}

// Plan is step 3.
type Plan struct {
	Need     Need          `json:"need"`
	Ctx      int           `json:"ctx"`
	Models   []Planned     `json:"models"`
	Formulas []Estimate    `json:"formulas"`
	Room     Room          `json:"room"`
	Problems []fault.Fault `json:"problems"` // what prevents the start
}

type Planned struct {
	Offer     models.Offer `json:"offer"`
	Fit       string       `json:"fit"` // "card" | "spill" | "ram"
	NeedMiB   int          `json:"need_mib"`
	OnDisk    bool         `json:"on_disk"`
	DownloadS int          `json:"download_s"` // -1 while the speed is unknown
	Removed   bool         `json:"removed"`
	Spare     bool         `json:"spare"`   // Express: tried only when those before it do not suit
	LangOK    bool         `json:"lang_ok"` // the publisher lists the test language
}

type Estimate struct {
	Formula string `json:"formula"`
	TestS   int    `json:"test_s"`
}

type Room struct {
	NeedMiB int `json:"need_mib"`
	FreeMiB int `json:"free_mib"`
}

// Run is step 4: the whole state, sent again at each change.
type Run struct {
	ID      int64        `json:"id"`
	State   string       `json:"state"` // "none" | "running" | "stopping" | "paused" | "done" | "failed"
	Need    Need         `json:"need"`
	Phase   string       `json:"phase"`   // "engine" | "download" | "triage" | "quality" | "tune" | "control" | "done"
	Model   string       `json:"model"`   // ID of the model being worked on
	Setting []string     `json:"setting"` // settings being tried
	Done    int          `json:"done"`    // steps of the phase
	Total   int          `json:"total"`
	LeftS   int          `json:"left_s"`  // -1 unknown
	Ranking []Ranked     `json:"ranking"` // provisional, best first
	Variant string       `json:"variant"`
	Fault   *fault.Fault `json:"fault,omitempty"`
}

type Ranked struct {
	Model    string       `json:"model"`
	Name     string       `json:"name"`
	Score    float64      `json:"score"` // 0 to 1, -1 not measured
	Lo       float64      `json:"lo"`
	Hi       float64      `json:"hi"`
	Asked    int          `json:"asked"`
	First    *Tally       `json:"first,omitempty"` // in an answer: the first questions, when they are all that was asked
	ReadTPS  float64      `json:"read_tps"`
	WriteTPS float64      `json:"write_tps"`
	TTFTS    float64      `json:"ttft_s"`
	TimeS    float64      `json:"time_s"` // typical exchange
	UsedMiB  int          `json:"used_mib"`
	Out      *fault.Fault `json:"out,omitempty"`
}

// Tally counts right answers. So few questions give an idea, not a quality.
type Tally struct {
	Right int `json:"right"`
	Asked int `json:"asked"`
}

// Live is sent every second while a trial runs.
type Live struct {
	measure.Live
	Cards      []hardware.Card `json:"cards"`
	RAMFreeMiB int             `json:"ram_free_mib"`
	Download   *Download       `json:"download,omitempty"`
}

type Download struct {
	Model string  `json:"model"` // or "engine"
	Done  int64   `json:"done"`
	Total int64   `json:"total"`
	BPS   float64 `json:"bps"`
}

// Answer is step 5.
type Answer struct {
	TrialID   int64            `json:"trial_id"`
	At        string           `json:"at"`
	Need      Need             `json:"need"`
	Ctx       int              `json:"ctx"`
	Winner    Option           `json:"winner"`
	GainPct   float64          `json:"gain_pct"`  // over the default settings; 0: the defaults are the best
	Tuned     bool             `json:"tuned"`     // settings were tried
	Threshold float64          `json:"threshold"` // 0 when the priority has none
	Below     bool             `json:"below"`     // nobody reached it
	AllSlow   bool             `json:"all_slow"`
	Tied      []string         `json:"tied"` // names
	Faster    *Option          `json:"faster,omitempty"`
	Fairer    *Option          `json:"fairer,omitempty"`
	Others    []Ranked         `json:"others"`
	Machine   hardware.Machine `json:"machine"`
	Engine    string           `json:"engine"` // "llama.cpp b13368"
	Bank      string           `json:"bank"`
	Notes     []fault.Fault    `json:"notes"`  // limits worth telling
	Losers    []Present        `json:"losers"` // downloaded models that may be deleted
}

type Option struct {
	Ranked
	Quant    string   `json:"quant"`
	Variant  string   `json:"variant"`
	Think    bool     `json:"think"`
	Settings []string `json:"settings"`
	Where    string   `json:"where"` // "card" | "spill" | "ram"
}

// Tuning is one line of the settings table.
type Tuning struct {
	Settings []string     `json:"settings"`
	Round    int          `json:"round"`
	ReadTPS  float64      `json:"read_tps"`
	WriteTPS float64      `json:"write_tps"`
	TimeS    float64      `json:"time_s"`
	GainPct  float64      `json:"gain_pct"`
	Kept     bool         `json:"kept"`
	Fault    *fault.Fault `json:"fault,omitempty"`
}

// Details is everything measured in a trial.
type Details struct {
	Answer   *Answer             `json:"answer,omitempty"`
	Models   []Ranked            `json:"models"`
	Tuning   []Tuning            `json:"tuning"`
	Families map[string][]Family `json:"families"` // by model
	Command  []string            `json:"command"`
}

type Family struct {
	Family string  `json:"family"`
	Right  float64 `json:"right"`
	Asked  int     `json:"asked"`
}

// Launched is the state of the chosen model once started for real use.
type Launched struct {
	Running  bool         `json:"running"`
	Starting bool         `json:"starting"` // it is loading, asked by this page or by a shortcut
	Model    string       `json:"model"`
	ChatURL  string       `json:"chat_url"`
	APIURL   string       `json:"api_url"` // OpenAI-compatible address
	Fault    *fault.Fault `json:"fault,omitempty"`
}

// Export says how a setting travels to another program.
type Export struct {
	Text string   `json:"text"` // file or commands to copy
	Kept []string `json:"kept"` // settings carried over
	Lost []string `json:"lost"` // settings the other program does not take
}

type Settings struct {
	Lang         string `json:"lang"`   // "" : the browser's
	Folder       string `json:"folder"` // models
	CheckUpdates bool   `json:"check_updates"`
}

// Ask is what the window of the system lets the user choose.
type Ask struct {
	What  string `json:"what"`  // "folder" | "model": a .gguf file
	Start string `json:"start"` // path where the window opens, "" for the one that the system remembers
	Title string `json:"title"` // in the language of the page
}

// Picked comes when the window is closed, maybe minutes later: its fault is then here, and the HTTP status is 200.
type Picked struct {
	Path  string       `json:"path"` // "" when the user cancels
	Fault *fault.Fault `json:"fault,omitempty"`
}

// Folder says what a folder for the models is worth, before it is saved.
type Folder struct {
	Path    string       `json:"path"`
	FreeMiB int          `json:"free_mib"` // of its disk, -1 unknown
	Small   bool         `json:"small"`    // little room for models
	Fault   *fault.Fault `json:"fault,omitempty"`
}

type Trial struct {
	ID     int64  `json:"id"`
	At     string `json:"at"`
	State  string `json:"state"`
	Need   Need   `json:"need"`
	Winner string `json:"winner"`
}
