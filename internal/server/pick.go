package server

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// pick opens the window of the system and answers when the user closes it. The answer begins at once, and a space goes now and
// then before its JSON, which allows it: a browser gives up after a minute or some without a byte. The window closes with the
// page that asked, and with the program.
func (s *Server) pick(w http.ResponseWriter, r *http.Request) {
	ask, err := decode[api.Ask](r)
	if err == nil {
		err = checkAsk(&ask)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	control := http.NewResponseController(w)
	send := func(text []byte) {
		control.SetWriteDeadline(time.Now().Add(s.writeTimeout))
		w.Write(text)
		control.Flush()
	}
	w.Header().Set("Content-Type", "application/json")
	send([]byte(" "))

	ended := make(chan api.Picked, 1)
	go func() { ended <- s.choose(r, ask) }()
	beat := time.NewTicker(s.heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-beat.C:
			s.seen()
			send([]byte(" "))
		case picked := <-ended:
			text, err := json.Marshal(picked, jsonOptions)
			if err != nil {
				s.logf("answer: %v", err)
			}
			send(text)
			return
		}
	}
}

// choose gives to a chosen path the checks of a typed one.
func (s *Server) choose(r *http.Request, ask api.Ask) api.Picked {
	path, err := s.core.Pick(r.Context(), ask)
	if err == nil && path != "" {
		if ask.What == "model" {
			path, err = modelFile(path)
		} else {
			path, err = localPath(path)
		}
	}
	if err == nil {
		return api.Picked{Path: path}
	}
	if !errors.Is(err, context.Canceled) { // the page left, or the program ends: nothing went wrong
		s.logRequest(r, err)
	}
	return api.Picked{Fault: fault.Of(err)}
}
