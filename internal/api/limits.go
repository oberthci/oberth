package api

import "github.com/oberthci/oberth/internal/runtimeconfig"

// Live connections share an identity allowance and an installation ceiling.
func (s *Server) reserveStream(kind, identity string) (func(), error) {
	releaseIdentity, ok := s.reservations.acquire(kind+":"+identity, runtimeconfig.ConnectionsPerIdentity)
	if !ok {
		return nil, refusal(kind + "Identity")
	}
	releaseInstallation, ok := s.reservations.acquire(kind, s.config.Capacity.GlobalConnections())
	if !ok {
		releaseIdentity()
		return nil, refusal(kind + "Installation")
	}
	return func() { releaseInstallation(); releaseIdentity() }, nil
}
