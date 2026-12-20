package server

// stopTestServerRuntimes stops every task runtime started by a test server.
// Tests share one database, so New restores tasks left runnable by earlier tests;
// those background loops otherwise keep writing into the test temp dir and
// touching the database after the test has finished.
func stopTestServerRuntimes(s *Server) {
	if s == nil || s.engine == nil || s.m == nil {
		return
	}
	for _, t := range s.m.List() {
		s.engine.StopTask(t.ID)
	}
}
