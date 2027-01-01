package server

import (
	"context"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// Core is the program behind the interface. The server checks the shape of what the page sends (known words, absolute
// paths, positive numbers); Core decides everything else. A *fault.Fault inside an error reaches the page with its code
// and values, any other error becomes "internal" and stays in the log. The context of a read ends with the page that
// asked; the context of a write ends only with the program.
//
// A trial number of 0 means the last trial that is done. When there is none, the fault is "trial.missing".
type Core interface {
	PC(ctx context.Context, again bool) (api.PC, error) // again: read the hardware now

	Need(ctx context.Context) (api.Need, error)
	SetNeed(ctx context.Context, need api.Need) (api.Need, error)
	Keep(ctx context.Context, need api.Need) (api.Keep, error) // for the use and the length of need, which may be missing

	Plan(ctx context.Context) (api.Plan, error)
	AddModel(ctx context.Context, path string) (api.Plan, error) // path: an existing GGUF file of the user
	RemoveModel(ctx context.Context, id string) (api.Plan, error)
	RestoreModel(ctx context.Context, id string) (api.Plan, error)

	Run(ctx context.Context) (api.Run, error)
	StartRun(ctx context.Context) (api.Run, error)
	StopRun(ctx context.Context) (api.Run, error)
	ResumeRun(ctx context.Context) (api.Run, error)
	AbandonRun(ctx context.Context) (api.Run, error)
	// Subscribe gives every later change to sink until cancel is called. Feed does it.
	Subscribe(sink Sink) (cancel func())

	Answer(ctx context.Context, trial int64) (api.Answer, error)
	Details(ctx context.Context, trial int64) (api.Details, error)
	Trials(ctx context.Context) ([]api.Trial, error)

	Launch(ctx context.Context, trial int64) (api.Launched, error)
	StopLaunch(ctx context.Context) (api.Launched, error)
	Launched(ctx context.Context) (api.Launched, error)

	Command(ctx context.Context, trial int64, shell string) (string, error) // shell: "powershell" | "cmd" | "bash"
	Shortcut(ctx context.Context, trial int64) (path string, err error)
	Export(ctx context.Context, trial int64, to string) (api.Export, error) // to: "ollama" | "lmstudio"
	// Cleanup deletes the models downloaded by the program among ids, or only lists them without confirm.
	Cleanup(ctx context.Context, ids []string, confirm bool) ([]api.Present, error)
	Share(ctx context.Context, trial int64, kind, lang string) (text, url string, err error) // kind: "card" | "problem"

	// Report gives the text of the diagnostic file. It takes some seconds, a minute at most. SaveReport writes the last one that
	// was given in a file of the user, and gives its path.
	Report(ctx context.Context) (text string, err error)
	SaveReport(ctx context.Context) (path string, err error)

	Settings(ctx context.Context) (api.Settings, error)
	SetSettings(ctx context.Context, settings api.Settings) (api.Settings, error)
	// Folder looks at a folder for the models, "" for the one in use. Nothing is written.
	Folder(ctx context.Context, path string) (api.Folder, error)

	CanPick() bool // a window of the system can open here
	// Pick opens it and waits for the user. No path: the user canceled. ctx ends with the page that asked, and the window with it.
	Pick(ctx context.Context, ask api.Ask) (path string, err error)
}

// Sink receives the changes of a trial. Its methods return at once, whatever the page does, and may be called from any
// goroutine. What they receive must not be modified afterwards.
type Sink interface {
	SendRun(api.Run)
	SendLive(api.Live)
	SendNotice(fault.Fault)
}
