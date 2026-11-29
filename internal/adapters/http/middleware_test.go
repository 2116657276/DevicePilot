package httpadapter

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeJSONReturnsProblemForOversizedBody(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/devices", strings.NewReader(`{"brand":"`+strings.Repeat("x", 1<<20)+`"}`))
	var payload struct {
		Brand string `json:"brand"`
	}
	if decodeJSON(recorder, request, &payload) {
		t.Fatal("decodeJSON accepted an oversized body")
	}
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
	}
	var problem Problem
	if err := json.NewDecoder(recorder.Body).Decode(&problem); err != nil {
		t.Fatal(err)
	}
	if problem.Code != "payload_too_large" {
		t.Fatalf("problem code = %q", problem.Code)
	}
}

func TestRecoveryProblemRetainsRequestTraceID(t *testing.T) {
	server := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	handler := server.requestMiddleware(server.recoverMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("fixture panic")
	})))
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	request.Header.Set("X-Trace-Id", "trace-fixture")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	var problem Problem
	if err := json.NewDecoder(recorder.Body).Decode(&problem); err != nil {
		t.Fatal(err)
	}
	if problem.TraceId != "trace-fixture" || recorder.Header().Get("X-Trace-Id") != "trace-fixture" {
		t.Fatalf("recovery trace id = response:%q header:%q", problem.TraceId, recorder.Header().Get("X-Trace-Id"))
	}
}
