package server

import (
	"bytes"
	"encoding/json/v2"
	"net/http"
	"sync"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// maxStreams leaves free connections to a browser, which opens 6 at most to one address for all its tabs: with a stream
// in each of 6 tabs, every other request would wait forever.
const maxStreams = 4

// maxNotices is what waits for a page that does not read. The oldest goes first.
const maxNotices = 20

// mailbox is the Sink of one page. A page that reads slowly misses states in between, never the last one, and never makes
// the trial wait.
type mailbox struct {
	mu      sync.Mutex
	run     *api.Run
	live    *api.Live
	notices []fault.Fault
	wake    chan struct{} // holds one signal
}

func (m *mailbox) SendRun(run api.Run)    { m.put(func() { m.run = &run }) }
func (m *mailbox) SendLive(live api.Live) { m.put(func() { m.live = &live }) }
func (m *mailbox) SendNotice(n fault.Fault) {
	m.put(func() {
		if len(m.notices) == maxNotices {
			m.notices = m.notices[1:]
		}
		m.notices = append(m.notices, n)
	})
}

func (m *mailbox) put(change func()) {
	m.mu.Lock()
	change()
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// take empties the mailbox into the text of the events.
func (m *mailbox) take() ([]byte, error) {
	m.mu.Lock()
	run, live, notices := m.run, m.live, m.notices
	m.run, m.live, m.notices = nil, nil, nil
	m.mu.Unlock()

	var out bytes.Buffer
	event := func(name string, value any) error {
		out.WriteString("event: " + name + "\ndata: ")
		if err := json.MarshalWrite(&out, value, jsonOptions); err != nil { // never holds a line break
			return err
		}
		out.WriteString("\n\n")
		return nil
	}
	if run != nil {
		if err := event("run", run); err != nil {
			return nil, err
		}
	}
	if live != nil {
		if err := event("live", live); err != nil {
			return nil, err
		}
	}
	for i := range notices {
		if err := event("notice", &notices[i]); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}

// events sends the whole state, then each change, until the page or the program ends.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	if s.streams.Add(1) > maxStreams {
		s.streams.Add(-1)
		w.WriteHeader(http.StatusNoContent) // tells EventSource to stop asking; the page reads /run from time to time instead
		return
	}
	defer func() {
		s.seen()
		s.streams.Add(-1)
	}()

	box := &mailbox{wake: make(chan struct{}, 1)}
	defer s.core.Subscribe(box)()
	run, err := s.core.Run(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	box.put(func() {
		if box.run == nil { // otherwise a change arrived meanwhile, and it is newer
			box.run = &run
		}
	})

	control := http.NewResponseController(w)
	send := func(text []byte) bool {
		control.SetWriteDeadline(time.Now().Add(s.writeTimeout))
		if _, err := w.Write(text); err != nil {
			return false
		}
		return control.Flush() == nil
	}
	w.Header().Set("Content-Type", "text/event-stream")
	if !send([]byte("retry: 1000\n\n")) {
		return
	}
	beat := time.NewTicker(s.heartbeat) // also finds the pages that vanished without closing
	defer beat.Stop()
	for {
		text := []byte(":\n\n")
		select {
		case <-r.Context().Done(): // the page left, or the program ends
			return
		case <-box.wake:
			if text, err = box.take(); err != nil {
				s.logRequest(r, err)
				return
			}
		case <-beat.C:
		}
		if len(text) > 0 && !send(text) {
			return
		}
	}
}
