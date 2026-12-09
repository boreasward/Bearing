package service

import (
	"context"
	"sync"
	"time"
)

// Turns are the chat turns in progress, so that they can be stopped. Only the holder of the runtime lock registers, so
// there is at most one turn of a chat.
type Turns struct {
	mutex   sync.Mutex
	cancels map[string]context.CancelFunc
	closed  bool
	running sync.WaitGroup
}

// NewTurns is an empty registry.
func NewTurns() *Turns { return &Turns{cancels: map[string]context.CancelFunc{}} }

func (t *Turns) register(chatID string, cancel context.CancelFunc) (done func()) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.cancels[chatID] = cancel
	t.running.Add(1)
	if t.closed {
		cancel()
	}
	return func() {
		t.mutex.Lock()
		defer t.mutex.Unlock()
		delete(t.cancels, chatID)
		t.running.Done()
	}
}

// Cancel stops the running turn of a chat; without one it does nothing, and a later turn is not affected.
func (t *Turns) Cancel(chatID string) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if cancel := t.cancels[chatID]; cancel != nil {
		cancel()
	}
}

// Shutdown stops every running turn, and any that starts from now on.
func (t *Turns) Shutdown() {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.closed = true
	for _, cancel := range t.cancels {
		cancel()
	}
}

// Closed reports that Shutdown has been called: the process is stopping.
func (t *Turns) Closed() bool {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.closed
}

// Wait waits, at most timeout, for the running turns to have written their rows.
func (t *Turns) Wait(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		t.running.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}
