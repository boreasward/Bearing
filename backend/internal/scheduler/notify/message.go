// Package notify is the Discord push of the daily job: investment_assistant/notify. A message is cut into parts of at
// most 1900 characters, and a part is sent again only when it provably never left or Discord asked to wait.
package notify

import (
	"context"
	"strings"
)

// Channel is where a message goes.
type Channel string

// The two channels.
const (
	Signals  Channel = "signals"
	Earnings Channel = "earnings"
)

// Sender takes one message: {"content": …} or {"embeds": […]}.
type Sender interface {
	Send(ctx context.Context, channel Channel, payload map[string]any) error
}

// Limit is the longest part in characters (code points).
const Limit = 1900

// Chunk cuts text into parts of at most limit characters, between lines where it can; a line longer than that is cut
// by characters, and empty parts are dropped. A limit of 0 is Limit.
func Chunk(text string, limit int) []string {
	if limit <= 0 {
		limit = Limit
	}
	blocks := []string{}
	var current []string
	length := 0
	flush := func() {
		if len(current) > 0 {
			if block := strings.Join(current, "\n"); block != "" {
				blocks = append(blocks, block)
			}
			current, length = nil, 0
		}
	}
	for _, line := range strings.Split(text, "\n") {
		rest := []rune(line)
		for len(rest) > limit {
			flush()
			blocks = append(blocks, string(rest[:limit]))
			rest = rest[limit:]
		}
		if len(current) > 0 && length+1+len(rest) > limit {
			flush()
		}
		if len(current) > 0 {
			length++
		}
		length += len(rest)
		current = append(current, string(rest))
	}
	flush()
	return blocks
}

// SendText posts a long text as one message per part, and stops at the first that fails.
func SendText(ctx context.Context, sender Sender, channel Channel, text string) error {
	for _, part := range Chunk(text, Limit) {
		if err := sender.Send(ctx, channel, map[string]any{"content": part}); err != nil {
			return err
		}
	}
	return nil
}

// Notification is a message in no channel's own form.
type Notification struct {
	Title  string  `json:"title"`
	Color  int     `json:"color"`
	Fields []Field `json:"fields"`
	Footer string  `json:"footer"`
}

// Field is one named value of a Notification.
type Field struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline"`
}

// RenderDiscord is the embed of a notification.
func RenderDiscord(n Notification) map[string]any {
	fields := append([]Field{}, n.Fields...)
	return map[string]any{"embeds": []any{map[string]any{
		"title": n.Title, "color": n.Color, "fields": fields, "footer": map[string]any{"text": n.Footer},
	}}}
}
