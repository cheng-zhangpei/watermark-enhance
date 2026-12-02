package worker

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFileServiceProtocol(t *testing.T) {
	shutdown := make(chan struct{})
	handler := routes("file", "fixture", shutdown)
	for _, test := range []struct {
		method, path, auth, body, want string
		status                         int
	}{
		{"GET", "/health", "Bearer fixture", "", `"implementation":"go"`, http.StatusOK},
		{"GET", "/shutdown", "Bearer fixture", "", "invalid_method", http.StatusMethodNotAllowed},
		{"POST", "/shutdown", "", "", "unauthorized", http.StatusUnauthorized},
		{"POST", "/command", "Bearer fixture", `{"action":"extract","payload":{}}`, "invalid_file", http.StatusBadRequest},
	} {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		request.Header.Set("Authorization", test.auth)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) {
			t.Errorf("%s %s: status=%d, body=%s", test.method, test.path, response.Code, response.Body.String())
		}
	}
	select {
	case <-shutdown:
		t.Fatal("invalid shutdown request stopped the service")
	default:
	}
}
