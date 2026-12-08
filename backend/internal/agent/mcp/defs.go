// Package mcp is the tool surface of the model (toolsurface/): the 32 tools, their argument checks, one recorded row a
// call, and the JSON-RPC loop over stdio. A tool runs in the service that owns its data; only get_concept and
// save_summary run here.
package mcp

import (
	"encoding/json"
	"slices"
)

// Def is one tool as tools/list shows it.
type Def struct {
	Name        string
	Description string
	Modes       []string
	Schema      json.RawMessage
}

var (
	both     = []string{"brief", "chat"}
	chatOnly = []string{"chat"}
)

func raw(text string) json.RawMessage { return json.RawMessage(text) }

// DefsFor are the tools of a mode, in order.
func DefsFor(mode string) []Def {
	var out []Def
	for _, def := range Defs {
		if slices.Contains(def.Modes, mode) {
			out = append(out, def)
		}
	}
	return out
}
