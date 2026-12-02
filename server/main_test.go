package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"today/shared"
)

func TestHealthz(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	newHandler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var got healthResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Status != "ok" || got.App != shared.AppName || got.Milestone != shared.Milestone {
		t.Fatalf("got %+v, want status=ok app=%q milestone=%q", got, shared.AppName, shared.Milestone)
	}
}
