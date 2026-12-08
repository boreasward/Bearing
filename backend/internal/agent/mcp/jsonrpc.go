package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Newline-delimited JSON-RPC 2.0 over stdio (toolsurface/jsonrpc.py): one reply a line, none to a notification, and a
// bad line does not end the loop.

var protocolVersions = []string{"2024-11-05", "2025-03-26", "2025-06-18"}

const defaultProtocolVersion = "2025-06-18"

// drainGrace is how long a server that has been told to stop, or whose input has ended, waits for the call in flight.
var drainGrace = 2 * time.Minute

// Serve answers the requests on in until it ends or ctx does. A call that has started is never abandoned: it runs
// without ctx's cancellation, writes its row of v3_tool_calls and only then does Serve return (R4-A1). Once ctx ends
// no further request is taken; requests that arrived before the input ended are all answered, as Python does. Either
// way the wait is at most drainGrace.
func Serve(ctx context.Context, d *Dispatcher, env ToolEnv, in io.Reader, out io.Writer) error {
	requests := make(chan string, 64)
	ended := make(chan struct{})
	var readErr error // read after requests is closed
	go func() {
		defer close(requests)
		defer close(ended)
		reader := bufio.NewReader(in)
		for {
			line, err := reader.ReadString('\n')
			if text := strings.TrimSpace(line); text != "" {
				select {
				case requests <- text:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					readErr = err
				}
				return
			}
		}
	}()

	work := context.WithoutCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- func() error {
			for ctx.Err() == nil {
				select {
				case <-ctx.Done():
				case text, more := <-requests:
					if !more {
						return readErr
					}
					if ctx.Err() != nil {
						return nil
					}
					if reply := d.handle(work, env, []byte(text)); reply != "" {
						if _, err := io.WriteString(out, reply+"\n"); err != nil {
							return err
						}
					}
				}
			}
			return nil
		}()
	}()

	select {
	case err := <-done:
		return err
	case <-ended:
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		return err
	case <-time.After(drainGrace):
		return fmt.Errorf("the call in flight did not end within %s", drainGrace)
	}
}

// quoted is json.dumps of a string.
func quoted(text string) string {
	out, err := pyjson.Dumps(text)
	if err != nil {
		return `""`
	}
	return out
}

func resultReply(id, result string) string {
	return `{"jsonrpc": "2.0", "id": ` + id + `, "result": ` + result + `}`
}

func errorReply(id string, code int, message string) string {
	return `{"jsonrpc": "2.0", "id": ` + id + `, "error": {"code": ` + strconv.Itoa(code) + `, "message": ` + quoted(message) + `}}`
}

// handle is one request line; "" is no reply.
func (d *Dispatcher) handle(ctx context.Context, env ToolEnv, line []byte) string {
	if !json.Valid(line) {
		return errorReply("null", -32700, "Parse error")
	}
	var message map[string]json.RawMessage
	if pyapi.KindOf(line) != pyapi.KindObject || json.Unmarshal(line, &message) != nil {
		return errorReply("null", -32600, "Invalid Request")
	}
	rawID, asked := message["id"]
	if !asked {
		return "" // a notification
	}
	id, err := serialize(rawID)
	if err != nil {
		return errorReply("null", -32600, "Invalid Request")
	}
	// `params or {}`: anything empty is an empty object
	params := message["params"]
	if params == nil || !pyapi.Truthy(pyapi.DecodeValue(params)) {
		params = json.RawMessage("{}")
	}
	var fields map[string]json.RawMessage
	isObject := pyapi.KindOf(params) == pyapi.KindObject && json.Unmarshal(params, &fields) == nil

	method, _ := pyapi.DecodeValue(message["method"]).(string)
	switch method {
	case "initialize":
		version, _ := pyapi.DecodeValue(fields["protocolVersion"]).(string)
		if !slices.Contains(protocolVersions, version) {
			version = defaultProtocolVersion
		}
		return resultReply(id, `{"protocolVersion": `+quoted(version)+
			`, "capabilities": {"tools": {}}, "serverInfo": {"name": "ia", "version": "3.0"}}`)
	case "ping":
		return resultReply(id, "{}")
	case "tools/list":
		var tools []string
		for _, def := range DefsFor(env.Mode) {
			tools = append(tools, `{"name": `+quoted(def.Name)+`, "description": `+quoted(def.Description)+
				`, "inputSchema": `+string(def.Schema)+`}`)
		}
		return resultReply(id, `{"tools": [`+strings.Join(tools, ", ")+`]}`)
	case "tools/call":
		name, named := pyapi.DecodeValue(fields["name"]).(string)
		arguments, given := fields["arguments"]
		if !isObject || !named || (given && pyapi.KindOf(arguments) != pyapi.KindObject) {
			return errorReply(id, -32602, "Invalid params")
		}
		envelope := d.Call(ctx, env, name, bytes.TrimSpace(arguments))
		_, failed := envelope["error"]
		return resultReply(id, `{"content": [{"type": "text", "text": `+quoted(envelopeText(envelope))+
			`}], "isError": `+strconv.FormatBool(failed)+`}`)
	}
	return errorReply(id, -32601, "Method not found")
}

// envelopeText writes the envelope as Python does, "ref" first. The keys inside data and detail are sorted, where
// Python keeps the order the tool built them in; the values are the same.
func envelopeText(envelope map[string]any) string {
	ref, _ := envelope["ref"].(string)
	out := `{"ref": ` + quoted(ref)
	if data, ok := envelope["data"].(json.RawMessage); ok {
		out += `, "data": ` + string(data)
	}
	if message, ok := envelope["error"].(string); ok {
		out += `, "error": ` + quoted(message)
	}
	if detail, ok := envelope["detail"].(json.RawMessage); ok {
		out += `, "detail": ` + string(detail)
	}
	return out + "}"
}
