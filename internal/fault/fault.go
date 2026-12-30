// Package fault carries errors that the interface translates: a code and its values, never a sentence.
package fault

import (
	"errors"
	"fmt"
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
