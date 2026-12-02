package api

// A live request holds one connection per agent, independent of durable Tasks.
func (s *Server) reserveStream(kind, identity string) (func(), error) {
	releaseIdentity, ok := s.reservations.acquire(kind+":"+identity, 1)
	if !ok {
		return nil, refusal(kind + "Identity")
	}
	releaseInstallation, ok := s.reservations.acquire(kind, s.config.Capacity.ConcurrentRuns)
	if !ok {
		releaseIdentity()
		return nil, refusal(kind + "Installation")
	}
	return func() { releaseInstallation(); releaseIdentity() }, nil
}
