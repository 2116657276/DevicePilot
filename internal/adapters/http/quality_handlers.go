package httpadapter

import (
	"net/http"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

func (s *Server) getWorkOrderRepairSummary(w http.ResponseWriter, r *http.Request) {
	value, err := s.app.GetWorkOrderRepairSummary(r.Context(), actorFromContext(r.Context()))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workOrderRepairSummaryResponseFromApplication(value))
}

func (s *Server) getQualityReleaseProvenance(w http.ResponseWriter, r *http.Request) {
	if s.releaseProvenance == nil {
		writeAppError(w, r, domain.ErrDependency)
		return
	}
	value, err := s.releaseProvenance.GetOverview(r.Context(), actorFromContext(r.Context()))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, capabilityReleaseOverviewResponseFromApplication(value))
}
