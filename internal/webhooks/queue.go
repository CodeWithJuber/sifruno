package webhooks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	// MaxWaiting is how many events may wait for one address. One more drops
	// the oldest, and the page says how many were dropped.
	MaxWaiting = 500
	// Kept is how many deliveries the page lists.
	Kept = 50

	queueName     = "queue.json"
	damagedName   = "queue.damaged.json"
	maxQueueBytes = 32 << 20
)

// delays are the waits between the tries of one event: six tries in some
// eleven hours, then it is given up.
var delays = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 8 * time.Hour}

// delivery is one event for one address, waiting or done. ID is the message's
// id. Body is the message as it is signed and sent, the same at every try.
type delivery struct {
	ID       string    `json:"id"`
	Endpoint string    `json:"endpoint"`
	Type     string    `json:"type"`
	Subject  string    `json:"subject"`
	Body     string    `json:"body,omitempty"`
	At       time.Time `json:"at"`
	Tries    int       `json:"tries"`
	Next     time.Time `json:"next"`
	// The last try's outcome, in the panel's own words.
	TriedAt   time.Time `json:"tried_at"`
	Delivered bool      `json:"delivered"`
	Status    int       `json:"status"`
	Reason    string    `json:"reason"`
}

// health is what the page says of an address beside its deliveries.
type health struct {
	// FailingSince is the first failed try after the last that came through.
	FailingSince time.Time `json:"failing_since"`
	// Dropped counts events thrown away because too many waited, the last of
	// them at DroppedAt; a change of the address starts it again.
	Dropped   uint64    `json:"dropped"`
	DroppedAt time.Time `json:"dropped_at"`
}

// queue is everything of the second file, and the truth is in memory: the
// file follows it (Service.write).
type queue struct {
	Version  int               `json:"version"`
	Waiting  []delivery        `json:"waiting"`
	Finished []delivery        `json:"finished"`
	Health   map[string]health `json:"health"`
}

// add puts a delivery at the end, and drops the oldest of the same address
// when too many wait.
func (q *queue) add(d delivery, now time.Time) {
	count, oldest := 0, -1
	for i, w := range q.Waiting {
		if w.Endpoint == d.Endpoint {
			if count++; oldest < 0 {
				oldest = i
			}
		}
	}
	if count >= MaxWaiting {
		q.Waiting = slices.Delete(q.Waiting, oldest, oldest+1)
		h := q.Health[d.Endpoint]
		h.Dropped, h.DroppedAt = h.Dropped+1, now
		q.Health[d.Endpoint] = h
	}
	q.Waiting = append(q.Waiting, d)
}

// done keeps a delivery among the finished ones, without its body.
func (q *queue) done(d delivery) {
	d.Body, d.Next = "", time.Time{}
	q.Finished = append(q.Finished, d)
	if over := len(q.Finished) - Kept; over > 0 {
		q.Finished = slices.Delete(q.Finished, 0, over)
	}
}

// forget throws away what waits for an address, and with all set every trace
// of it.
func (q *queue) forget(endpoint string, all bool) {
	of := func(d delivery) bool { return d.Endpoint == endpoint }
	q.Waiting = slices.DeleteFunc(q.Waiting, of)
	if all {
		q.Finished = slices.DeleteFunc(q.Finished, of)
		delete(q.Health, endpoint)
	}
}

func (q *queue) find(endpoint, id string) int {
	return slices.IndexFunc(q.Waiting, func(d delivery) bool { return d.Endpoint == endpoint && d.ID == id })
}

// readQueue reads the saved queue. A damaged one is put aside under another
// name and the queue starts empty: events of the past are worth less than a
// panel that goes on telling of new ones.
func (s *Service) readQueue() (queue, error) {
	empty := queue{Version: 1, Health: map[string]health{}}
	path := filepath.Join(s.dir, queueName)
	raw, err := readPrivate(path, maxQueueBytes)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	var q queue
	if err == nil {
		err = strictJSON(raw, &q)
	}
	if err == nil && q.Version != 1 {
		err = fmt.Errorf("version %d", q.Version)
	}
	if err != nil {
		aside := filepath.Join(s.dir, damagedName)
		if moved := os.Rename(path, aside); moved != nil {
			return empty, fmt.Errorf("webhooks: %s could not be read (%w) and not be put aside (%w)", path, err, moved)
		}
		return empty, fmt.Errorf("webhooks: %s could not be read (%w); it was put aside as %s, and the events in it are not sent", path, err, aside)
	}
	if q.Health == nil {
		q.Health = map[string]health{}
	}
	return q, nil
}
