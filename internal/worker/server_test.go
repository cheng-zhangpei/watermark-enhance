package worker

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFileServiceProtocol(t *testing.T) {
	shutdown := make(chan struct{})
	handler := routes("file", "fixture", shutdown, nil, nil)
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

func TestPageCapabilityCannotControlWorker(t *testing.T) {
	page := &markedPage{path: "/page/demo-capability/", png: []byte("marked image")}
	handler := routes("image", "private-worker-token", make(chan struct{}), page, nil)
	for _, test := range []struct {
		path, token, want string
		status            int
	}{
		{page.path, "", `src="image.png"`, http.StatusOK},
		{page.path + "image.png", "", "marked image", http.StatusOK},
		{"/page/wrong/image.png", "", "unauthorized", http.StatusUnauthorized},
		{"/health", "demo-capability", "unauthorized", http.StatusUnauthorized},
	} {
		request := httptest.NewRequest(http.MethodGet, test.path, nil)
		if test.token != "" {
			request.Header.Set("Authorization", "Bearer "+test.token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.status || !strings.Contains(response.Body.String(), test.want) {
			t.Errorf("%s: status=%d, body=%s", test.path, response.Code, response.Body.String())
		}
	}
}
