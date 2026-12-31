// Package fault carries errors that the interface translates: a code and its values, never a sentence.
package fault

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Fault is an error with a stable code ("engine.start") and the values its sentence needs.
type Fault struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params,omitempty"`
	Cause  error          `json:"-"` // for the log only
}

// New builds a fault. kv alternates names and values.
func New(code string, cause error, kv ...any) *Fault {
	f := &Fault{Code: code, Cause: cause, Params: map[string]any{}}
	for i := 0; i+1 < len(kv); i += 2 {
		f.Params[fmt.Sprint(kv[i])] = kv[i+1]
	}
	return f
}

func (f *Fault) Error() string {
	if f.Cause == nil {
		return f.Code
	}
	return f.Code + ": " + f.Cause.Error()
}

// Line is the fault for the log of the program: its values, then its cause. The programs of the user are left out, and the
// log of the engine when the cause holds it.
func (f *Fault) Line() string {
	var b strings.Builder
	b.WriteString(f.Code)
	for _, k := range slices.Sorted(maps.Keys(f.Params)) {
		if k != "programs" && (k != "log" || f.Cause == nil) {
			fmt.Fprintf(&b, " %s=%v", k, f.Params[k])
		}
	}
	if f.Cause != nil {
		b.WriteString(": " + f.Cause.Error())
	}
	return b.String()
}

func (f *Fault) Unwrap() error { return f.Cause }

// Of returns the fault inside err, or one with code "internal".
func Of(err error) *Fault {
	if err == nil {
		return nil
	}
	if f, ok := errors.AsType[*Fault](err); ok {
		return f
	}
	return New("internal", err)
}
