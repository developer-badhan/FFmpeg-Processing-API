package auth

import (
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type keyLimiter struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// Limiter keeps one token bucket per API key. Buckets are created lazily and
// removed by a janitor after 30 minutes of inactivity.
type Limiter struct {
	mu       sync.Mutex
	limiters map[int64]*keyLimiter
}

// NewLimiter returns an empty limiter registry.
func NewLimiter() *Limiter {
	return &Limiter{limiters: make(map[int64]*keyLimiter)}
}

func newBucket(perMin int) *rate.Limiter {
	if perMin < 1 {
		perMin = 1
	}
	burst := perMin / 4
	if burst < 1 {
		burst = 1
	}
	return rate.NewLimiter(rate.Limit(float64(perMin)/60.0), burst)
}

// Allow reports whether a request from keyID is permitted, and returns the
// recommended Retry-After duration when it is not.
func (l *Limiter) Allow(ctx context.Context, keyID int64, perMin int) (bool, time.Duration) {
	if perMin < 1 {
		perMin = 1
	}
	now := time.Now()
	l.mu.Lock()
	kl, ok := l.limiters[keyID]
	if !ok || float64(kl.limiter.Limit()) != float64(perMin)/60.0 {
		kl = &keyLimiter{limiter: newBucket(perMin), lastSeen: now}
		l.limiters[keyID] = kl
	}
	kl.lastSeen = now
	l.mu.Unlock()

	// A burst of one request is always available by waiting ~1 second; we do
	// not want to block the request, so use Reserve and inspect the delay.
	r := kl.limiter.Reserve()
	if !r.OK() {
		return false, time.Minute
	}
	delay := r.Delay()
	if delay > 0 {
		r.Cancel() // do not consume a future token
		retry := delay
		if retry < time.Second {
			retry = time.Second
		}
		return false, retry
	}
	_ = ctx // reserved for context-aware cancellation in future versions
	return true, 0
}

// StartJanitor removes idle buckets every 10 minutes until ctx is canceled.
func (l *Limiter) StartJanitor(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			l.mu.Lock()
			cutoff := time.Now().Add(-30 * time.Minute)
			for id, kl := range l.limiters {
				if kl.lastSeen.Before(cutoff) {
					delete(l.limiters, id)
				}
			}
			l.mu.Unlock()
		}
	}
}
