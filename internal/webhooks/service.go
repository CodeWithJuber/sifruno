package webhooks

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"

	"sifruno/internal/securestate"
	"sifruno/internal/webpost"
)

// Service keeps the addresses and sends the events. One per folder.
type Service struct {
	dir  string
	now  func() time.Time
	post func(ctx context.Context, address string, h http.Header, body []byte) webpost.Result

	// saving orders the changes of the settings, which write a file. mu
	// guards what is in memory and is never held over a file or a request:
	// Record takes it in the middle of somebody's change.
	saving sync.Mutex
	mu     sync.Mutex
	set    settings
	broken error // the settings file cannot be read
	queue  queue
	busy   map[string]bool // addresses a request is under way to
	dirty  bool            // the queue's file is behind
	unsaid error           // why the queue's file could not be written

	writing sync.Mutex // one write of the queue's file at a time

	wake  chan struct{} // something may be due
	write chan struct{} // the queue's file is behind
}

// Options are for tests only, but for the zero value.
type Options struct {
	Client *http.Client
	Now    func() time.Time
}

// Open reads the folder. A damaged file does not stop the panel from
// starting: damaged settings are answered by every call (ErrUnreadable), and
// a damaged queue is put aside, which warning then says.
func Open(dir string, o Options) (s *Service, warning, err error) {
	dir, err = securestate.Dir(dir)
	if err != nil {
		return nil, nil, err
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Client == nil {
		o.Client = webpost.Client(webpost.Options{})
	}
	s = &Service{dir: dir, now: o.Now, busy: map[string]bool{}, wake: make(chan struct{}, 1), write: make(chan struct{}, 1)}
	s.post = func(ctx context.Context, address string, h http.Header, body []byte) webpost.Result {
		return webpost.Post(ctx, o.Client, address, h, body, "")
	}
	s.queue, warning = s.readQueue()
	s.load()
	return s, warning, nil
}

// load reads the settings. What waits for an address that is gone or off goes:
// the panel may have stopped between the two files.
func (s *Service) load() {
	set, err := s.readSettings()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set, s.broken = set, err
	if err != nil {
		return
	}
	for _, d := range slices.Concat(s.queue.Waiting, s.queue.Finished) {
		if i := set.find(d.Endpoint); i < 0 || !set.Endpoints[i].On {
			s.queue.forget(d.Endpoint, i < 0)
		}
	}
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// changed has the queue written and looked at. The caller holds mu.
func (s *Service) changed() {
	s.dirty = true
	poke(s.write)
	poke(s.wake)
}

// Wanted says whether any address would be told of an event, so that a caller
// can spare itself the work of putting one together.
func (s *Service) Wanted(events ...string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.set.Endpoints, func(e Endpoint) bool { return slices.ContainsFunc(events, e.wants) })
}

// Record queues an event for every address that wants it. It works in memory
// only, so it neither waits nor fails; Run writes the queue down a moment
// later. An event recorded in the moment before the panel is killed is lost.
func (s *Service) Record(e Event) {
	if s == nil {
		return
	}
	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	id, body := "", ""
	for _, to := range s.set.Endpoints {
		if !to.wants(e.Type) {
			continue
		}
		if id == "" {
			id, body = newMessageID(), string(e.body(now))
		}
		s.queue.add(delivery{ID: id, Endpoint: to.ID, Type: e.Type, Subject: e.subject(), Body: body, At: now, Next: now}, now)
	}
	if id != "" {
		s.changed()
	}
}

func newMessageID() string { return "msg_" + randomHex(16) }

// Run sends what is due until ctx ends. Each address has one request under
// way at most, and none waits for another's.
func (s *Service) Run(ctx context.Context) {
	writer := make(chan struct{})
	go func() {
		defer close(writer)
		s.keep(ctx)
	}()
	var requests sync.WaitGroup
	poke(s.wake)
	for {
		timer := time.NewTimer(s.sendDue(ctx, &requests))
		select {
		case <-ctx.Done():
			timer.Stop()
			requests.Wait()
			<-writer
			s.writeDown()
			return
		case <-s.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// sendDue starts a request to each address that has something due and none
// under way, and answers how long until the next is due.
func (s *Service) sendDue(ctx context.Context, requests *sync.WaitGroup) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, wait := s.now(), time.Hour
	if ctx.Err() != nil {
		return wait
	}
	for _, e := range s.set.Endpoints {
		if s.busy[e.ID] {
			continue
		}
		first := -1
		for i, d := range s.queue.Waiting {
			if d.Endpoint == e.ID && (first < 0 || d.Next.Before(s.queue.Waiting[first].Next)) {
				first = i
			}
		}
		if first < 0 {
			continue
		}
		d := s.queue.Waiting[first]
		if until := d.Next.Sub(now); until > 0 {
			wait = min(wait, until)
			continue
		}
		s.busy[e.ID] = true
		requests.Go(func() {
			result := s.send(ctx, e, d.ID, []byte(d.Body))
			s.tried(ctx, e, d.ID, result)
		})
	}
	return wait
}

func (s *Service) send(ctx context.Context, e Endpoint, id string, body []byte) webpost.Result {
	h, err := header(e, id, s.now(), body)
	if err != nil {
		return webpost.Result{Reason: "The message could not be signed, so nothing was sent. Replace the secret, then send a test."}
	}
	return s.post(ctx, e.Address, h, body)
}

// tried keeps what a request did, and when the next one is.
func (s *Service) tried(ctx context.Context, e Endpoint, id string, r webpost.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, e.ID)
	defer s.changed()
	i := s.queue.find(e.ID, id)
	// Dropped, or the address turned off or removed, meanwhile. Or the panel
	// stops: the same try is made again when it is back.
	if i < 0 || !r.Delivered && ctx.Err() != nil {
		return
	}
	now := s.now().UTC()
	if at := s.set.find(e.ID); !r.Delivered && at >= 0 && s.set.Endpoints[at].Address != e.Address {
		return // that was the old address, and this is due at the new one
	}
	d := s.queue.Waiting[i]
	d.Tries++
	d.TriedAt, d.Delivered, d.Status, d.Reason = now, r.Delivered, r.Status, r.Reason
	h := s.queue.Health[e.ID]
	if r.Delivered {
		h.FailingSince = time.Time{}
	} else if h.FailingSince.IsZero() {
		h.FailingSince = now
	}
	s.queue.Health[e.ID] = h
	if r.Delivered || d.Tries > len(delays) {
		s.queue.Waiting = slices.Delete(s.queue.Waiting, i, i+1)
		s.queue.done(d)
		return
	}
	// A little later than said, each by another bit, so that a program that
	// comes back is not asked for everything at once.
	delay := delays[d.Tries-1]
	d.Next = now.Add(delay + rand.N(delay/10))
	s.queue.Waiting[i] = d
}

// Close writes down what was recorded since Run ended. The panel calls it
// last, when nothing can happen any more.
func (s *Service) Close() { s.writeDown() }

// keep writes the queue's file after each change, and again a minute after a
// write that failed.
func (s *Service) keep(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.write:
		}
		pause := 100 * time.Millisecond // many changes, one write
		if !s.writeDown() {
			pause = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

func (s *Service) writeDown() bool {
	s.writing.Lock()
	defer s.writing.Unlock()
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return true
	}
	s.dirty = false
	q := queue{Version: 1, Waiting: slices.Clone(s.queue.Waiting), Finished: slices.Clone(s.queue.Finished), Health: map[string]health{}}
	for id, h := range s.queue.Health {
		q.Health[id] = h
	}
	s.mu.Unlock()
	raw, err := json.Marshal(q)
	if err == nil {
		err = writePrivate(s.dir, queueName, append(raw, '\n'))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unsaid = err; err != nil {
		s.dirty = true
		poke(s.write)
	}
	return err == nil
}

// View is what the page shows: no address, only its host name, and no secret.
type View struct {
	Revision  uint64
	Endpoints []EndpointView
	// Deliveries are the newest Kept, waiting and finished, newest first.
	Deliveries []DeliveryView
	// Unsaved: the queue's file could not be written, so what waits is lost
	// if the panel stops.
	Unsaved error
}

// EndpointView is one address as the page shows it.
type EndpointView struct {
	ID, Name, Host string
	Events         []string
	On             bool
	SecretAt       time.Time
	// OldSecretUntil is zero unless a replaced secret still signs. Of
	// several it is the first end: the program may have that one.
	OldSecretUntil time.Time
	Waiting        int
	FailingSince   time.Time
	Dropped        uint64
	DroppedAt      time.Time
}

// DeliveryView is one delivery. Next is zero when there is no more try.
type DeliveryView struct {
	ID, EndpointID, Type, Subject string
	At, TriedAt, Next             time.Time
	Tries, Status                 int
	Delivered                     bool
	Reason                        string
}

// View answers the settings and the last deliveries.
func (s *Service) View() (View, error) {
	s.saving.Lock()
	s.reload()
	s.saving.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view()
}

// reload reads damaged settings again: an admin may have put the file right
// or moved it away. What waits is then due, or gone. The caller holds saving.
func (s *Service) reload() {
	s.mu.Lock()
	broken := s.broken != nil
	s.mu.Unlock()
	if broken {
		s.load()
		s.mu.Lock()
		if s.broken == nil {
			s.changed()
		}
		s.mu.Unlock()
	}
}

func (s *Service) view() (View, error) {
	if s.broken != nil {
		return View{}, s.broken
	}
	now := s.now()
	v := View{Revision: s.set.Revision, Endpoints: []EndpointView{}, Deliveries: []DeliveryView{}, Unsaved: s.unsaid}
	for _, e := range s.set.Endpoints {
		h := s.queue.Health[e.ID]
		out := EndpointView{ID: e.ID, Name: e.Name, Host: webpost.Host(e.Address), Events: slices.Clone(e.Events), On: e.On, SecretAt: e.SecretAt,
			FailingSince: h.FailingSince, Dropped: h.Dropped, DroppedAt: h.DroppedAt}
		if old := e.old(now); len(old) > 0 {
			out.OldSecretUntil = old[0].Until
		}
		for _, d := range s.queue.Waiting {
			if d.Endpoint == e.ID {
				out.Waiting++
			}
		}
		v.Endpoints = append(v.Endpoints, out)
	}
	all := slices.Concat(s.queue.Finished, s.queue.Waiting)
	slices.Reverse(all)
	slices.SortStableFunc(all, func(a, b delivery) int { return b.At.Compare(a.At) })
	for _, d := range all[:min(len(all), Kept)] {
		v.Deliveries = append(v.Deliveries, DeliveryView{ID: d.ID, EndpointID: d.Endpoint, Type: d.Type, Subject: d.Subject, At: d.At, TriedAt: d.TriedAt,
			Next: d.Next, Tries: d.Tries, Status: d.Status, Delivered: d.Delivered, Reason: d.Reason})
	}
	return v, nil
}

// change saves new settings, if expected is the saved revision, and then has
// after put the queue in order.
func (s *Service) change(expected uint64, edit func(*settings) error, after func(*queue)) (View, error) {
	s.saving.Lock()
	defer s.saving.Unlock()
	s.reload()
	s.mu.Lock()
	set, broken := s.set, s.broken
	s.mu.Unlock()
	if broken != nil {
		return View{}, broken
	}
	if set.Revision != expected {
		return View{}, ErrStale
	}
	set.Endpoints = slices.Clone(set.Endpoints)
	if err := edit(&set); err != nil {
		return View{}, err
	}
	set.Revision++
	raw, err := json.Marshal(set)
	if err != nil {
		return View{}, err
	}
	if err := writePrivate(s.dir, settingsName, append(raw, '\n')); err != nil {
		return View{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set = set
	after(&s.queue)
	s.changed()
	return s.view()
}

// Add saves a new address and answers its secret, this once.
func (s *Service) Add(name, address string, events []string, on bool, expected uint64) (View, string, error) {
	e := Endpoint{ID: "wh_" + randomHex(8), Address: address, On: on, Secret: newSecret(), SecretAt: s.now().UTC()}
	v, err := s.change(expected, func(set *settings) (err error) {
		if len(set.Endpoints) >= MaxEndpoints {
			return ErrFull
		}
		if err = e.fill(name, events); err == nil {
			set.Endpoints = append(set.Endpoints, e)
		}
		return err
	}, func(*queue) {})
	if err != nil {
		return View{}, "", err
	}
	return v, e.Secret, nil
}

func (e *Endpoint) fill(name string, events []string) (err error) {
	if e.Name, err = cleanName(name); err != nil {
		return err
	}
	if e.Events, err = cleanEvents(events); err != nil {
		return err
	}
	return webpost.ValidAddress(e.Address)
}

// Change saves an address's settings; address is nil to keep the saved one.
// Turned off, what waits for it is thrown away: nobody wants a day of old
// events when it is turned on again. At a new address everything is due now.
func (s *Service) Change(id, name string, address *string, events []string, on bool, expected uint64) (View, error) {
	moved := false
	return s.change(expected, func(set *settings) error {
		i := set.find(id)
		if i < 0 {
			return ErrNotFound
		}
		e := &set.Endpoints[i]
		e.On = on
		if address != nil {
			moved, e.Address = *address != e.Address, *address
		}
		return e.fill(name, events)
	}, func(q *queue) {
		if moved {
			delete(q.Health, id)
		}
		if !on {
			q.forget(id, false)
			delete(q.Health, id)
		}
		now := s.now().UTC()
		for i := range q.Waiting {
			if d := &q.Waiting[i]; moved && d.Endpoint == id {
				d.Next, d.Tries = now, 0
			}
		}
	})
}

// Remove forgets an address, its secret and its deliveries.
func (s *Service) Remove(id string, expected uint64) (View, error) {
	return s.change(expected, func(set *settings) error {
		i := set.find(id)
		if i < 0 {
			return ErrNotFound
		}
		set.Endpoints = slices.Delete(set.Endpoints, i, i+1)
		return nil
	}, func(q *queue) { q.forget(id, true) })
}

// ReplaceSecret makes a new secret and answers it, this once. The one before
// signs beside it for OldSecretFor, as do those replaced in that time.
func (s *Service) ReplaceSecret(id string, expected uint64) (View, string, error) {
	secret, now := newSecret(), s.now().UTC()
	v, err := s.change(expected, func(set *settings) error {
		i := set.find(id)
		if i < 0 {
			return ErrNotFound
		}
		e := &set.Endpoints[i]
		old := append(e.old(now), OldSecret{Secret: e.Secret, Until: now.Add(OldSecretFor)})
		e.Old = old[max(0, len(old)-maxOldSecrets):]
		e.Secret, e.SecretAt = secret, now
		return nil
	}, func(*queue) {})
	if err != nil {
		return View{}, "", err
	}
	return v, secret, nil
}

// SendTest sends a message marked as a test now, also to an address that is
// off, and answers with it among the deliveries. It is not tried again.
func (s *Service) SendTest(ctx context.Context, id string) (v View, delivered bool, err error) {
	s.mu.Lock()
	i, broken := s.set.find(id), s.broken
	var e Endpoint
	if i >= 0 {
		e = s.set.Endpoints[i]
	}
	s.mu.Unlock()
	if broken != nil {
		return View{}, false, broken
	}
	if i < 0 {
		return View{}, false, ErrNotFound
	}
	at := s.now().UTC()
	d := delivery{ID: newMessageID(), Endpoint: id, Type: testEvent, At: at, Tries: 1}
	r := s.send(ctx, e, d.ID, Event{Type: testEvent, Data: Data{Test: true}}.body(at))
	d.TriedAt, d.Delivered, d.Status, d.Reason = s.now().UTC(), r.Delivered, r.Status, r.Reason
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.set.find(id) >= 0 {
		s.queue.done(d)
		if r.Delivered {
			h := s.queue.Health[id]
			h.FailingSince = time.Time{}
			s.queue.Health[id] = h
		}
		s.changed()
	}
	v, err = s.view()
	return v, r.Delivered, err
}
