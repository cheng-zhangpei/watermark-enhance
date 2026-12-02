package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cheng-zhangpei/watermark-enhance/internal/carrier"
	"github.com/cheng-zhangpei/watermark-enhance/internal/ipc"
)

const maxHops = 32

type hop struct {
	TraceID string    `json:"trace_id"`
	Step    int       `json:"step"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	At      time.Time `json:"at"`
	Parent  string    `json:"parent,omitempty"`
}

type event struct {
	hop
	EventID string `json:"event_id"`
}

func handleFlow(ctx context.Context, command ipc.Command) (int, any) {
	payload, file, err := requestFile(ctx, command)
	if err != nil {
		return objectError("invalid_file", err)
	}
	if command.Action == "extract" && len(file.Mark.Hops) == 0 {
		return noMark("flow watermark not found")
	}
	id, err := readSource(ctx, file.Mark.Source)
	if err != nil {
		return objectError("verification_failed", err)
	}
	history, err := verifyFlow(ctx, file.Mark)
	if err != nil {
		return objectError("verification_failed", err)
	}
	if command.Action == "extract" {
		last := history[len(history)-1]
		return http.StatusOK, map[string]any{"status": "identified", "source_id": id, "trace_id": last.TraceID,
			"head": last.EventID, "events": history}
	}
	if len(history) >= maxHops {
		return objectError("capacity", fmt.Errorf("this copy already has %d transfer records", maxHops))
	}
	if !validLabel(payload.From) || !validLabel(payload.To) || payload.From == payload.To {
		return objectError("invalid_input", fmt.Errorf("provide different --from and --to names (1–128 UTF-8 bytes each)"))
	}
	traceID, parent := payload.SourceID, digest(file.Mark.Source)
	if len(history) == 0 {
		if traceID == "" {
			traceID = id
		}
	} else {
		last := history[len(history)-1]
		if payload.From != last.To || (traceID != "" && traceID != last.TraceID) {
			return objectError("chain_mismatch", fmt.Errorf("--from must match the last recipient and --id, when supplied, must match the trace ID"))
		}
		traceID, parent = last.TraceID, last.EventID
	}
	if !validLabel(traceID) {
		return objectError("invalid_input", fmt.Errorf("provide --id for the first transfer when the file has no source watermark"))
	}
	record := hop{TraceID: traceID, Step: len(history) + 1, From: payload.From, To: payload.To, At: time.Now().UTC(), Parent: parent}
	serialized, err := json.Marshal(record)
	if err != nil {
		return objectError("invalid_input", err)
	}
	token, err := runCrypto(ctx, "encrypt", "flow", string(serialized))
	if err != nil {
		return objectError("crypto_error", err)
	}
	token = strings.TrimSpace(token)
	file.Mark.Hops = append(file.Mark.Hops, token)
	if err := file.Save(ctx, payload.Output); err != nil {
		return objectError("write_failed", err)
	}
	return http.StatusOK, map[string]any{"status": "embedded", "output": payload.Output, "event": event{hop: record, EventID: digest(token)}}
}

func verifyFlow(ctx context.Context, mark carrier.Mark) ([]event, error) {
	if len(mark.Hops) > maxHops {
		return nil, fmt.Errorf("flow chain exceeds %d records", maxHops)
	}
	parent := digest(mark.Source)
	history := make([]event, 0, len(mark.Hops))
	for index, token := range mark.Hops {
		plaintext, err := runCrypto(ctx, "decrypt", "flow", token)
		if err != nil {
			return nil, fmt.Errorf("flow step %d: %w", index+1, err)
		}
		var record hop
		if json.Unmarshal([]byte(plaintext), &record) != nil || record.Step != index+1 || record.Parent != parent || record.At.IsZero() ||
			!validLabel(record.TraceID) || !validLabel(record.From) || !validLabel(record.To) || record.From == record.To {
			return nil, fmt.Errorf("invalid flow record at step %d", index+1)
		}
		if index > 0 && (record.TraceID != history[0].TraceID || record.From != history[index-1].To) {
			return nil, fmt.Errorf("disconnected flow record at step %d", index+1)
		}
		parent = digest(token)
		history = append(history, event{hop: record, EventID: parent})
	}
	return history, nil
}

func digest(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
