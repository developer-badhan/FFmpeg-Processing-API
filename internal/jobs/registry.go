package jobs

import (
	"context"
	"sync"
)

// registry tracks the cancel functions of in-process running jobs so DELETE
// requests can stop FFmpeg immediately.
type registry struct {
	mu      sync.Mutex
	running map[string]context.CancelFunc
}

func newRegistry() *registry {
	return &registry{running: make(map[string]context.CancelFunc)}
}

// NewRegistry creates a cancellation registry for a worker pool.
func NewRegistry() *registry { return newRegistry() }

func (r *registry) add(id string, cancel context.CancelFunc) {
	r.mu.Lock()
	r.running[id] = cancel
	r.mu.Unlock()
}

func (r *registry) cancel(id string) bool {
	r.mu.Lock()
	cancel, ok := r.running[id]
	r.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

func (r *registry) remove(id string) {
	r.mu.Lock()
	delete(r.running, id)
	r.mu.Unlock()
}
