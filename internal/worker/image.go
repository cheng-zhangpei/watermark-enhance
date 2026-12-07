package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cheng-zhangpei/watermark-enhance/internal/cryptocli"
	"github.com/cheng-zhangpei/watermark-enhance/internal/ipc"
)

type imageRequest struct {
	Original  string          `json:"original"`
	Output    string          `json:"output,omitempty"`
	SourceID  string          `json:"source_id,omitempty"`
	ProtectID bool            `json:"protect_id,omitempty"`
	Strength  float64         `json:"strength,omitempty"`
	Capture   string          `json:"capture,omitempty"`
	Catalog   string          `json:"candidates,omitempty"`
	Corners   json.RawMessage `json:"corners,omitempty"`
}

func handleImage(ctx context.Context, command ipc.Command) (int, any) {
	var payload imageRequest
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		return http.StatusBadRequest, ipc.Failure{Code: "invalid_input", Error: "invalid image arguments"}
	}
	if command.Action == "embed" {
		id := payload.SourceID
		if id == "" || len(id) > 256 || strings.HasPrefix(id, cryptocli.TokenPrefix) ||
			id != strings.TrimSpace(id) || strings.ContainsAny(id, "\r\n\v\f\x1c\x1d\x1e\u0085\u2028\u2029") {
			return http.StatusBadRequest, ipc.Failure{Code: "invalid_input", Error: "invalid source ID"}
		}
		if payload.ProtectID {
			if len(id) > 128 {
				return http.StatusBadRequest, ipc.Failure{Code: "invalid_input", Error: "protected source ID must be at most 128 bytes"}
			}
			token, err := runCrypto(ctx, "encrypt", "image", id)
			if err != nil {
				return http.StatusBadRequest, ipc.Failure{Code: "crypto_error", Error: err.Error()}
			}
			payload.SourceID = strings.TrimSpace(token)
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return http.StatusBadRequest, ipc.Failure{Code: "invalid_input", Error: "invalid image arguments"}
	}
	result, err := runEngine(ctx, ipc.Command{Action: command.Action, Payload: body})
	if err != nil {
		return http.StatusInternalServerError, ipc.Failure{Code: "engine_error", Error: err.Error()}
	}
	if _, failed := result["error"]; failed {
		return http.StatusBadRequest, result
	}
	if candidate, ok := result["source_id"].(string); ok && strings.HasPrefix(candidate, cryptocli.TokenPrefix) {
		id, err := runCrypto(ctx, "decrypt", "image", candidate)
		if err != nil {
			return http.StatusBadRequest, ipc.Failure{Code: "crypto_error", Error: err.Error()}
		}
		if !utf8.ValidString(id) {
			return http.StatusBadRequest, ipc.Failure{Code: "crypto_error", Error: "decrypted source ID is not UTF-8"}
		}
		result["source_id"], result["protected"] = id, true
	}
	return http.StatusOK, result
}

func imagePython() string {
	python := os.Getenv("WATERMARK_PYTHON")
	if python == "" {
		python = "python3"
		if runtime.GOOS == "windows" {
			python = "python"
		}
	}
	return python
}

func runEngine(ctx context.Context, command ipc.Command) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 85*time.Second)
	defer cancel()
	body, err := json.Marshal(command)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, imagePython(), "-P", "-m", "watermark_enhance.image_engine")
	cmd.Stdin = bytes.NewReader(body)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("Python image engine failed (set WATERMARK_PYTHON to the installed interpreter): %w", err)
	}
	var result map[string]any
	if json.Unmarshal(out, &result) != nil || result == nil {
		return nil, fmt.Errorf("Python image engine returned invalid JSON")
	}
	return result, nil
}

func runCrypto(ctx context.Context, action, scope, value string) (string, error) {
	path := os.Getenv("WATERMARK_CRYPTO_CLI")
	if path == "" {
		self, err := os.Executable()
		if err != nil {
			return "", err
		}
		name := "wm-crypto"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path = filepath.Join(filepath.Dir(self), name)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, action, "--context", scope)
	cmd.Stdin = strings.NewReader(value)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return "", fmt.Errorf("%s", message)
		}
		return "", fmt.Errorf("Go crypto CLI failed: %w", err)
	}
	return string(out), nil
}
