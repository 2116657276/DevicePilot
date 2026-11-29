package httpadapter

import (
	"net/http"

	"github.com/google/uuid"
)

func (s *Server) putDiagnosticMessageOutcome(w http.ResponseWriter, r *http.Request, messageID uuid.UUID) {
	var request diagnosticOutcomeRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	value, err := s.app.SubmitDiagnosticOutcome(r.Context(), actorFromContext(r.Context()), messageID, request.Outcome)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, diagnosticOutcomeFeedbackResponseFromDomain(value))
}

func (s *Server) getDiagnosticOutcomeSummary(w http.ResponseWriter, r *http.Request) {
	value, err := s.app.GetDiagnosticOutcomeSummary(r.Context(), actorFromContext(r.Context()))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, diagnosticOutcomeSummaryResponseFromApplication(value))
}
