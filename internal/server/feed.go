package server

import (
	"sync"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// Feed is a Sink that repeats what it receives to every subscriber. A Core embeds one and gives it to the trial. The zero
// value is ready.
type Feed struct {
	mu    sync.Mutex
	sinks map[*Sink]struct{}
}

func (f *Feed) Subscribe(sink Sink) (cancel func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sinks == nil {
		f.sinks = map[*Sink]struct{}{}
	}
	key := &sink
	f.sinks[key] = struct{}{}
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.sinks, key)
	}
}

func (f *Feed) SendRun(run api.Run)      { f.each(func(s Sink) { s.SendRun(run) }) }
func (f *Feed) SendLive(live api.Live)   { f.each(func(s Sink) { s.SendLive(live) }) }
func (f *Feed) SendNotice(n fault.Fault) { f.each(func(s Sink) { s.SendNotice(n) }) }

// each holds the lock: two changes reach every subscriber in the same order.
func (f *Feed) each(send func(Sink)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for sink := range f.sinks {
		send(*sink)
	}
}
