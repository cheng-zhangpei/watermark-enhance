package ipc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const Host = "127.0.0.1"
const MaxMessage = 64 * 1024

var Services = [...]string{"image", "file", "flow"}

func ValidService(name string) bool {
	for _, service := range Services {
		if name == service {
			return true
		}
	}
	return false
}

type State struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

type Health struct {
	Service        string `json:"service"`
	Status         string `json:"status"`
	PID            int    `json:"pid,omitempty"`
	Mode           string `json:"mode,omitempty"`
	Implementation string `json:"implementation,omitempty"`
	PageURL        string `json:"page_url,omitempty"`
	Desktop        string `json:"desktop,omitempty"`
	Error          string `json:"error,omitempty"`
}

type Command struct {
	Action  string          `json:"action"`
	Payload json.RawMessage `json:"payload"`
}

type Failure struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

func RuntimeDir() (string, error) {
	if path := os.Getenv("WATERMARK_RUNTIME_DIR"); path != "" {
		return filepath.Abs(path)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".watermark-enhance", "run"), nil
}

func StatePath(root, service string) string {
	return filepath.Join(root, service+".json")
}

func Call(root, service, endpoint string, payload any, timeout time.Duration) (int, []byte, error) {
	data, err := os.ReadFile(StatePath(root, service))
	if err != nil {
		return 0, nil, err
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return 0, nil, err
	}
	if state.Port < 1 || state.Port > 65535 || state.Token == "" {
		return 0, nil, fmt.Errorf("invalid service state for %s", service)
	}
	method := http.MethodGet
	var dataReader io.Reader
	if payload != nil {
		body, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		if len(body) > MaxMessage {
			return 0, nil, fmt.Errorf("request too large")
		}
		method, dataReader = http.MethodPost, bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, fmt.Sprintf("http://%s:%d%s", Host, state.Port, endpoint), dataReader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+state.Token)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{
		Timeout:       timeout,
		Transport:     localTransport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	result, err := io.ReadAll(io.LimitReader(response.Body, MaxMessage+1))
	if len(result) > MaxMessage {
		return 0, nil, fmt.Errorf("response too large")
	}
	return response.StatusCode, result, err
}

var localTransport = &http.Transport{DisableKeepAlives: true}
