package llamacpp

// Ended tells whether the server stopped, on its own or not.
func (s *Server) Ended() bool { return !s.running() }
