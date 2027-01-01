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
	// A question of one token may wait long for storage elsewhere. So one
	// token leaves places for the others.
	tokenTogether = 2
	// Tokens are at most 32; a revoked one's count stays until it is full
	// again and another token needs the place.
	maxCounted = 64
)

// Limits holds the counts. The zero value is not usable: NewLimits.
type Limits struct {
	now     func() time.Time
	running chan struct{}

	mu     sync.Mutex
	tokens map[string]*counted
}

// counted is what one token asked, and how many of its tools run.
type counted struct {
	*rate.Limiter
	running chan struct{}
}

func NewLimits() *Limits {
	return &Limits{now: time.Now, running: make(chan struct{}, together), tokens: map[string]*counted{}}
}

// Allow counts one request of a token. When it has asked too much, retry is
// how many seconds it should wait, at least 1.
func (l *Limits) Allow(tokenID string) (retry int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	limiter := l.of(tokenID, now)
	if limiter.AllowN(now, 1) {
		return 0, true
	}
	return max(1, int(math.Ceil((1-limiter.TokensAt(now))/perSecond))), false
}

// of is the count of a token. The caller holds mu.
func (l *Limits) of(tokenID string, now time.Time) *counted {
	c := l.tokens[tokenID]
	if c == nil {
		if len(l.tokens) >= maxCounted {
			for id, other := range l.tokens {
				if other.TokensAt(now) >= burst && len(other.running) == 0 {
					delete(l.tokens, id)
				}
			}
		}
		c = &counted{Limiter: rate.NewLimiter(perSecond, burst), running: make(chan struct{}, tokenTogether)}
		l.tokens[tokenID] = c
	}
	return c
}

// Run waits for a place among the token's tools that run now, then for one
// among all, and runs one.
func (l *Limits) Run(ctx context.Context, tokenID string, tool func() (any, error)) (any, error) {
	l.mu.Lock()
	own := l.of(tokenID, l.now()).running
	l.mu.Unlock()
	for _, places := range []chan struct{}{own, l.running} {
		select {
		case places <- struct{}{}:
			defer func() { <-places }()
		case <-ctx.Done():
			return nil, &Refusal{"The panel is answering other questions, so this one was not asked. Try again in a minute."}
		}
	}
	return tool()
}
