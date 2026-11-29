package httpadapter

import (
	"errors"
	"net/http"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "devicepilot-api"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if !requireLoopback(w, r) {
		return
	}
	checks := s.app.Readiness(r.Context())
	status := "ready"
	code := http.StatusOK
	for _, value := range checks {
		if value == "failed" {
			status = "not_ready"
			code = http.StatusServiceUnavailable
			break
		}
	}
	writeJSON(w, code, map[string]any{"status": status, "checks": checks})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var request registerRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if allowed, retryAfter := s.registrationLimiter.Allow(loginClientKey(r)); !allowed {
		writeRateLimited(w, r, retryAfter, "注册请求过于频繁，请稍后重试")
		return
	}
	user, err := s.app.Register(r.Context(), application.RegisterCommand{Email: request.Email, Password: request.Password, DisplayName: request.DisplayName})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, userResponseFromDomain(user))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var request loginRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if allowed, retryAfter := s.loginLimiter.Allow(loginClientKey(r)); !allowed {
		s.metrics.recordLogin("rate_limited")
		writeRateLimited(w, r, retryAfter, "登录请求过于频繁，请稍后重试")
		return
	}
	result, err := s.app.Login(r.Context(), application.LoginCommand{Email: request.Email, Password: request.Password})
	if err != nil {
		if errors.Is(err, domain.ErrUnauthorized) {
			s.metrics.recordLogin("unauthorized")
		} else {
			s.metrics.recordLogin("error")
		}
		writeAppError(w, r, err)
		return
	}
	s.metrics.recordLogin("success")
	writeJSON(w, http.StatusOK, loginResponse{User: userResponseFromDomain(result.User), SessionToken: result.SessionToken, SessionExpiresAt: result.SessionExpiresAt})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r)
	if err := s.app.Logout(r.Context(), actorFromContext(r.Context()), token); err != nil {
		writeAppError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
