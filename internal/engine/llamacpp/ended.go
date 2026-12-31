package llamacpp

// Ended tells how the server ended, "" while it runs: a system that lacks memory kills it, and its log says nothing.
func (s *Server) Ended() string {
	if s.running() {
		return ""
	}
	return ending(s.cmd.ProcessState).Text
}
