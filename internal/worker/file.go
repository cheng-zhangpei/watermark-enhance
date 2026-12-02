package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cheng-zhangpei/watermark-enhance/internal/carrier"
	"github.com/cheng-zhangpei/watermark-enhance/internal/ipc"
)

type fileRequest struct {
	Input    string `json:"input"`
	Output   string `json:"output"`
	SourceID string `json:"source_id"`
	From     string `json:"from"`
	To       string `json:"to"`
}

func requestFile(ctx context.Context, command ipc.Command) (fileRequest, *carrier.File, error) {
	var payload fileRequest
	if json.Unmarshal(command.Payload, &payload) != nil || payload.Input == "" || (command.Action == "embed" && payload.Output == "") {
		return payload, nil, fmt.Errorf("missing or invalid file arguments")
	}
	file, err := carrier.Load(ctx, payload.Input)
	return payload, file, err
}

func handleFile(ctx context.Context, command ipc.Command) (int, any) {
	payload, file, err := requestFile(ctx, command)
	if err != nil {
		return objectError("invalid_file", err)
	}
	if command.Action == "extract" {
		if file.Mark.Source == "" {
			return noMark("file source watermark not found")
		}
		id, err := readSource(ctx, file.Mark.Source)
		if err != nil {
			return objectError("verification_failed", err)
		}
		return http.StatusOK, map[string]any{"status": "identified", "source_id": id}
	}
	if file.Mark.Source != "" || len(file.Mark.Hops) > 0 {
		return objectError("already_marked", fmt.Errorf("source or flow watermark already exists; use the original to issue a new source watermark"))
	}
	if !validLabel(payload.SourceID) {
		return objectError("invalid_input", fmt.Errorf("source ID must use 1–128 UTF-8 bytes without control characters"))
	}
	token, err := runCrypto(ctx, "encrypt", "file", payload.SourceID)
	if err != nil {
		return objectError("crypto_error", err)
	}
	file.Mark.Source = strings.TrimSpace(token)
	if err := file.Save(ctx, payload.Output); err != nil {
		return objectError("write_failed", err)
	}
	return http.StatusOK, map[string]any{"status": "embedded", "output": payload.Output, "source_id": payload.SourceID}
}

func readSource(ctx context.Context, token string) (string, error) {
	if token == "" {
		return "", nil
	}
	id, err := runCrypto(ctx, "decrypt", "file", token)
	if err != nil {
		return "", err
	}
	if !validLabel(id) {
		return "", fmt.Errorf("invalid source ID")
	}
	return id, nil
}

func validLabel(value string) bool {
	return len(value) > 0 && len(value) <= 128 && utf8.ValidString(value) && value == strings.TrimSpace(value) &&
		strings.IndexFunc(value, unicode.IsControl) == -1
}

func objectError(code string, err error) (int, any) {
	return http.StatusBadRequest, ipc.Failure{Code: code, Error: err.Error()}
}

func noMark(reason string) (int, any) {
	return http.StatusOK, map[string]string{"status": "rejected", "reason": reason}
}
