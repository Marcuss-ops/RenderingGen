package server

import "github.com/Marcuss-ops/RenderingGen/queue/internal/model"

// NotifyState wakes long-poll claimers and producer WaitState loops after an
// external queue notification (for example PostgreSQL LISTEN/NOTIFY). It never
// assigns a job: claimers still re-read the database and compete through SKIP
// LOCKED. The notification carries no jobID, so producers are broadcast-woken:
// each one re-reads its own job and only the terminal ones return.
func (s *Server) NotifyState(_ model.State) {
	s.svc.Notify().Notify()
	s.svc.NotifyJobState("")
}
