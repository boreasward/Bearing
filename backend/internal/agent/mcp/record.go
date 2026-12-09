package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/repository"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
)

// recordFailureRef is the ref of a call whose record could not be written; calls are numbered from 1.
const recordFailureRef = "call:0"

// serialize is json.dumps(value, sort_keys=True, ensure_ascii=False) of what a service answered or a local tool made:
// each number keeps being the int or the float it was.
func serialize(value any) (string, error) {
	if raw, ok := value.(json.RawMessage); ok {
		decoded, err := pyjson.Decode(raw)
		if err != nil {
			return "", err
		}
		value = decoded
	}
	return pyjson.Dumps(value)
}

// normalizeArgs is the arguments as Python stores them: json.loads then json.dumps rewrites each float literal as
// repr(float) (31.20 is 31.2, 1e2 is 100.0) and leaves everything else as it was.
func normalizeArgs(raw json.RawMessage) json.RawMessage {
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); {
		switch c := raw[i]; {
		case c == '"': // a string goes over untouched, escapes and all
			end := i + 1
			for end < len(raw) && raw[end] != '"' {
				if raw[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end+1, len(raw))
			out = append(out, raw[i:end]...)
			i = end
		case c == '-' || c >= '0' && c <= '9':
			end := i + 1
			for end < len(raw) && strings.IndexByte("0123456789.eE+-", raw[end]) >= 0 {
				end++
			}
			out = append(out, pythonNumber(string(raw[i:end]))...)
			i = end
		default:
			out = append(out, c)
			i++
		}
	}
	return out
}

func pythonNumber(literal string) string {
	if !strings.ContainsAny(literal, ".eE") {
		return literal // an int
	}
	value, err := strconv.ParseFloat(literal, 64)
	if err != nil {
		return literal // out of a float's range: kept as written
	}
	text, err := pyjson.Dumps(value)
	if err != nil {
		return literal
	}
	return text
}

// finish records the call and builds its envelope. A failed call keeps no hash.
func (d *Dispatcher) finish(ctx context.Context, env ToolEnv, name string, args json.RawMessage, data any, err error) map[string]any {
	envelope := map[string]any{}
	call := repository.NewToolCall{
		AgentSession: env.AgentSession, Mode: env.Mode, Session: env.Session, Tool: name, Args: normalizeArgs(args),
	}
	var serialized string
	if err == nil {
		if serialized, err = serialize(data); err == nil {
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(serialized)))
			call.ResultSha256 = &digest
			envelope["data"] = json.RawMessage(serialized)
		}
	}
	if err != nil {
		failure := failureOf(err)
		// Python's process fails on a message that quotes a lone surrogate (an unknown concept id); here it is answered
		failure = &refusal{message: pyjson.Printable(failure.message), detail: failure.detail}
		result := map[string]any{"error": failure.message}
		envelope["error"] = failure.message
		if len(failure.detail) > 0 && string(failure.detail) != "null" {
			detail, err := serialize(failure.detail)
			if err == nil {
				envelope["detail"] = json.RawMessage(detail)
				result["detail"] = json.RawMessage(detail)
			}
		}
		serialized, err = pyjson.Dumps(result)
		if err != nil {
			serialized = `{"error": "invalid_argument"}`
		}
		call.Error = &failure.message
	}
	call.Result = json.RawMessage(serialized)
	if len(serialized) > env.Cfg.V3.ToolResultMaxBytes {
		call.Truncated = true
		call.Result = json.RawMessage(`{"truncated": true, "bytes": ` + strconv.Itoa(len(serialized)) + `}`)
	}
	envelope["ref"] = d.record(ctx, call)
	return envelope
}

// record writes the row, numbered within its agent session. A row that cannot be written does not withhold the answer.
func (d *Dispatcher) record(ctx context.Context, call repository.NewToolCall) string {
	var seq int64
	err := d.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) (err error) {
		if seq, err = repository.NextToolSeq(tx, call.AgentSession); err != nil {
			return err
		}
		return repository.InsertToolCall(tx, seq, call)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent: tool %s: the call was not recorded: %v\n", call.Tool, err)
		return recordFailureRef
	}
	return "call:" + strconv.FormatInt(seq, 10)
}
