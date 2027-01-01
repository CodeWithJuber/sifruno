package mcp

import (
	"context"
	"math"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// How much one API token may ask, and how many tools run at once. An
// assistant asks a few things in a row and then reads for a while.
const (
	perSecond = 2
	burst     = 30
	together  = 4
	// Tokens are at most 32; a revoked one's count stays until it is full
	// again and another token needs the place.
	maxCounted = 64
)

// Limits holds the counts. The zero value is not usable: NewLimits.
type Limits struct {
	now     func() time.Time
	running chan struct{}

	mu     sync.Mutex
	tokens map[string]*rate.Limiter
}

func NewLimits() *Limits {
	return &Limits{now: time.Now, running: make(chan struct{}, together), tokens: map[string]*rate.Limiter{}}
}

// Allow counts one request of a token. When it has asked too much, retry is
// how many seconds it should wait, at least 1.
func (l *Limits) Allow(tokenID string) (retry int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	limiter := l.tokens[tokenID]
	if limiter == nil {
		if len(l.tokens) >= maxCounted {
			for id, other := range l.tokens {
				if other.TokensAt(now) >= burst {
					delete(l.tokens, id)
				}
			}
		}
		limiter = rate.NewLimiter(perSecond, burst)
		l.tokens[tokenID] = limiter
	}
	if limiter.AllowN(now, 1) {
		return 0, true
	}
	return max(1, int(math.Ceil((1-limiter.TokensAt(now))/perSecond))), false
}

// Run waits for a place among the tools that run now, and runs one.
func (l *Limits) Run(ctx context.Context, tool func() (any, error)) (any, error) {
	select {
	case l.running <- struct{}{}:
	case <-ctx.Done():
		return nil, &Refusal{"The panel is answering other questions, so this one was not asked. Try again in a minute."}
	}
	defer func() { <-l.running }()
	return tool()
}
