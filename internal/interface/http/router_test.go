package http

import (
	stdhttp "net/http"
	"net/http/httptest"
	"testing"
)

func TestFTPJobRouteIsNotRegistered(t *testing.T) {
	request := httptest.NewRequest(stdhttp.MethodPost, "/jobs/ftp/parse", nil)
	response := httptest.NewRecorder()

	NewRouter(&Handler{}).ServeHTTP(response, request)

	if response.Code != stdhttp.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, stdhttp.StatusNotFound)
	}
}
