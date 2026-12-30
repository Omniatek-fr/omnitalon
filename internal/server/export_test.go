package server

import (
	"io/fs"
	"net"
	"time"
)

const MaxStreams = maxStreams

// NewOnFreePort leaves the ports of a program that runs on this PC alone.
func NewOnFreePort(core Core, onToken func(address, token string) error) (*Server, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := newServer(core, listener, onToken)
	return s, onToken(s.address, s.token)
}

func (s *Server) SetTimeouts(read, write, heartbeat time.Duration) {
	s.readTimeout, s.writeTimeout, s.heartbeat = read, write, heartbeat
}

func (s *Server) SetUI(ui fs.FS) { s.ui = ui }

func (s *Server) Streams() int { return int(s.streams.Load()) }

func (s *Server) SetLog(logf func(format string, args ...any)) { s.logf = logf }
