package alerts

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// Deliverer sends a message (Sender; a test gives its own).
type Deliverer interface {
	Send(ctx context.Context, address string, m Message) Result
}

// Evaluator runs the checks, keeps what they found, and sends one message
// when findings appear or clear. What was delivered is saved, so a restart
// does not send the same findings again; a failed delivery is tried again
// at the next run and never holds up the checks.
type Evaluator struct {
	store  *Store
	checks []Check
	send   Deliverer
	server string
	now    func() time.Time
	log    func(string)
	runMu  sync.Mutex
	// Alerts by email (email.go); both nil when the panel has none.
	email  *EmailStore
	mailer Mailer
	// The limits an admin sets (limits.go); nil when the panel keeps none.
	limits *LimitStore
}

// NewEvaluator joins the store, the checks and the sender. server is the
// host name messages name. log takes a line for the service log; it never
// receives the address.
func NewEvaluator(store *Store, checks []Check, send Deliverer, server string, log func(string)) *Evaluator {
	if log == nil {
		log = func(string) {}
	}
	return &Evaluator{store: store, checks: checks, send: send, server: server, now: time.Now, log: log}
}

// Store is where the settings and findings are kept.
func (e *Evaluator) Store() *Store { return e.store }

// UseLimits says where the limits the checks go by are kept. Call it before
// Run.
func (e *Evaluator) UseLimits(limits *LimitStore) { e.limits = limits }

// Limits is where the limits are kept; nil when the panel keeps none.
func (e *Evaluator) Limits() *LimitStore { return e.limits }

// Run evaluates FirstRun after it starts and then every Interval, until ctx
// ends.
func (e *Evaluator) Run(ctx context.Context) {
	timer := time.NewTimer(FirstRun)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			e.RunOnce(ctx)
			timer.Reset(Interval)
		}
	}
}

// RunOnce runs every check, saves the findings and sends what changed since
// the last delivered message: to the webhook and by email, each when on.
func (e *Evaluator) RunOnce(ctx context.Context) {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	saved, err := e.store.Read()
	if err != nil {
		e.log("alerts: the saved record could not be read, so no check ran: " + err.Error())
		return
	}
	now := e.now().UTC()
	since := map[string]time.Time{}
	for _, f := range saved.Current {
		since[f.Key] = f.Since
	}
	var current []Finding
	for _, c := range e.checks {
		found, err := c.Run(ctx, now)
		if err != nil {
			// Unknown is not fine: keep what this check found before.
			for _, f := range saved.Current {
				if f.Kind == c.Kind() {
					current = append(current, f)
				}
			}
			if !errors.Is(err, ErrUnavailable) {
				e.log("alerts: the " + c.Kind() + " check could not read its source: " + err.Error())
			}
			continue
		}
		for _, f := range found {
			f.Since = now
			if t, ok := since[f.Key]; ok {
				f.Since = t
			}
			current = append(current, f)
		}
	}
	sort.Slice(current, func(i, j int) bool { return current[i].Key < current[j].Key })
	if current == nil {
		current = []Finding{}
	}
	saved, err = e.store.update(func(r *Record) error {
		r.Current, r.CheckedAt = current, now
		return nil
	})
	if err != nil {
		e.log("alerts: the findings could not be saved: " + err.Error())
		return
	}
	// Email and the webhook are told separately: each keeps what it has
	// been told, and one that fails holds up nothing of the other's.
	e.tellWebhook(ctx, saved, current)
	e.tellEmail(ctx, current)
}

// tellWebhook sends what changed since the webhook was last told.
func (e *Evaluator) tellWebhook(ctx context.Context, saved Record, current []Finding) {
	added, resolved := difference(current, saved.Reported)
	if len(added) == 0 && len(resolved) == 0 || !saved.Enabled || saved.Webhook == "" {
		return
	}
	result := e.send.Send(ctx, saved.Webhook, newMessage(e.server, added, resolved))
	if ctx.Err() != nil && !result.Delivered {
		return // the panel stops, which says nothing of the receiver: the next start tells it
	}
	if !result.Delivered {
		e.log("alerts: " + result.Reason)
	}
	if _, err := e.store.update(func(r *Record) error {
		r.LastDelivery = &Delivery{At: e.now().UTC(), Delivered: result.Delivered, Status: result.Status, Reason: result.Reason}
		if result.Delivered {
			r.Reported = current
		}
		return nil
	}); err != nil {
		e.log("alerts: the delivery's result could not be saved: " + err.Error())
	}
}

// SendTest sends a test message to the saved address now and keeps its
// result as the last delivery. ErrNoWebhook when none is saved.
func (e *Evaluator) SendTest(ctx context.Context) (Delivery, error) {
	saved, err := e.store.Read()
	if err != nil {
		return Delivery{}, err
	}
	if saved.Webhook == "" {
		return Delivery{}, ErrNoWebhook
	}
	result := e.send.Send(ctx, saved.Webhook, testMessage(e.server))
	d := Delivery{At: e.now().UTC(), Test: true, Delivered: result.Delivered, Status: result.Status, Reason: result.Reason}
	if _, err := e.store.update(func(r *Record) error { r.LastDelivery = &d; return nil }); err != nil {
		return d, err
	}
	return d, nil
}

// ErrNoWebhook: there is no address to send to.
var ErrNoWebhook = errors.New("alerts: no webhook address is saved")

// difference is what current has that reported has not (added), and the
// reverse (resolved), by key.
func difference(current, reported []Finding) (added, resolved []Finding) {
	keys := func(list []Finding) map[string]bool {
		m := make(map[string]bool, len(list))
		for _, f := range list {
			m[f.Key] = true
		}
		return m
	}
	wasReported, isCurrent := keys(reported), keys(current)
	for _, f := range current {
		if !wasReported[f.Key] {
			added = append(added, f)
		}
	}
	for _, f := range reported {
		if !isCurrent[f.Key] {
			resolved = append(resolved, f)
		}
	}
	return added, resolved
}
