package notify

// The sinks take what would have been pushed, for tests and the comparison with Python. Nothing uses them unless
// asked to: the service and the command line send to Discord.

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"sync"
)

// FileSink appends each message to Path as one line of JSON: {"channel": …, "content": …}.
type FileSink struct{ Path string }

// Send writes the message down.
func (f FileSink) Send(_ context.Context, channel Channel, payload map[string]any) error {
	line := map[string]any{"channel": channel}
	maps.Copy(line, payload)
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(f.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	encoder := json.NewEncoder(file)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(line); err != nil {
		return err
	}
	return file.Close()
}

// Message is one message a MemorySink took.
type Message struct {
	Channel Channel
	Content string
}

// MemorySink keeps the messages.
type MemorySink struct {
	mutex    sync.Mutex
	Messages []Message
}

// Send keeps the message.
func (m *MemorySink) Send(_ context.Context, channel Channel, payload map[string]any) error {
	content, _ := payload["content"].(string)
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.Messages = append(m.Messages, Message{Channel: channel, Content: content})
	return nil
}
