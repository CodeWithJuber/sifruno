package sitebackups

import (
	"context"
	"errors"
	"time"

	"sifruno/internal/hostaccounts"
)

// A website that a job could not put back is closed, or open with a part of its
// test copy, and nobody waits for it any more. The account broker knows how it
// really is: a restore, a person in the file manager or an earlier try that went
// on without the panel can have changed it. So the panel looks again every
// minute, says what it finds, and puts a closed one back as soon as that works.

// liveAgainAfter are the gaps between the tries the panel makes by itself; the
// last one repeats until liveAgainFor has passed. Each can read the whole backup.
var liveAgainAfter = []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour}

const liveAgainFor = 7 * 24 * time.Hour

// due: it is time for a try by itself.
func (l liveState) due(now time.Time) bool {
	return now.Sub(l.Since) < liveAgainFor && !now.Before(l.Tried.Add(liveAgainAfter[min(l.Tries, len(liveAgainAfter)-1)]))
}

// leftLive are the websites that are not whole and that no job has.
func (m *Manager) leftLive() map[string]liveState {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]liveState{}
	for id, s := range m.st.Sites {
		if _, busy := m.running[id]; !busy && s != nil && s.Live != nil && s.Live.Ended {
			out[id] = *s.Live
		}
	}
	return out
}

// LiveDue looks at every website that was not put back, corrects what is told of
// it, and tries again for one that is closed when that is due.
func (m *Manager) LiveDue(ctx context.Context, now time.Time) {
	for id, job := range m.leftLive() {
		state, ok := m.lookAt(ctx, id, job)
		if ctx.Err() != nil {
			return
		}
		if !ok {
			continue
		}
		// One that is open has people on it: what they wrote would be lost.
		if state.Closed && job.due(now) {
			_, _ = m.again(id, "panel", backOnce)
		}
	}
}

// lookAt corrects what is told of one website that was not put back. It answers
// false when the account broker does not say how the website is, or has it at
// this moment.
func (m *Manager) lookAt(ctx context.Context, id string, job liveState) (hostaccounts.WordPressLiveState, bool) {
	state, err := m.liveState(ctx, id, job.Snapshot, false)
	if errors.Is(err, hostaccounts.ErrNotFound) && errors.Is(m.oldHelper(ctx, err, id), hostaccounts.ErrNotFound) {
		m.correctLive(id, job, func(s *siteState) { s.Live = nil; s.noPutBack() })
	}
	if err != nil || state.Busy {
		return state, false
	}
	m.correctLive(id, job, func(s *siteState) { s.found(state, false) })
	return state, true
}

// correctLive changes what is told of a website, unless a job began meanwhile.
func (m *Manager) correctLive(id string, seen liveState, change func(*siteState)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st.Sites[id]
	if _, busy := m.running[id]; busy || s == nil || s.Live == nil || *s.Live != seen {
		return
	}
	was := LiveResult{}
	if s.LastLive != nil {
		was = *s.LastLive
	}
	change(s)
	if s.Live == nil || s.LastLive == nil || *s.LastLive != was {
		_ = m.save()
	}
}

func (s *siteState) noPutBack() {
	if s.LastLive != nil && s.LastLive.PutBack {
		last := *s.LastLive
		last.PutBack = false
		s.LastLive = &last
	}
}

// found tells how a website is that was not put back. It changes nothing when
// that is what was told already. restored: a restore has just ended, whose own
// result says what there is to say of a website that is whole.
func (s *siteState) found(state hostaccounts.WordPressLiveState, restored bool) {
	last := s.Live.result()
	if s.LastLive != nil {
		last = *s.LastLive
	}
	before := last
	cause := liveCause{s.Live.Why, s.Live.Next, s.Live.Detail}
	last.tell(s.Live.Domain, cause, state, false)
	if last.Website == before.Website && last.PutBack == before.PutBack && (last.Website == LiveClosed || last.Message == before.Message) {
		return
	}
	s.LastLive = &last
	if !last.PutBack {
		s.Live = nil
		if restored {
			s.LastLive = nil
		}
	}
}

// PutBackAgain starts putting a website back that an earlier job could not put
// back, in the background. seen is how the person saw the website, LiveClosed or
// LivePut: what people wrote on one that has opened since then would be lost.
func (m *Manager) PutBackAgain(ctx context.Context, id, seen, actor string) (LiveJob, error) {
	if _, ok := m.broker.(hostaccounts.WordPressLiveService); !ok {
		return LiveJob{}, ErrNoPutLive
	}
	if job, left := m.leftLive()[id]; left {
		m.lookAt(ctx, id, job)
	}
	if last := m.Live(id).Last; last != nil && last.PutBack && last.Website != seen {
		return LiveJob{}, ErrLiveChanged
	}
	return m.again(id, actor, backAsked)
}

func (m *Manager) again(id, actor string, how int) (LiveJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.running[id]; busy {
		return LiveJob{}, ErrBusy
	}
	s := m.st.Sites[id]
	if s == nil || s.Live == nil || !s.Live.Ended {
		return LiveJob{}, ErrNothingToPutBack
	}
	was := *s.Live
	s.Live.Ended, s.Live.Phase = false, LiveRestoring
	if how == backOnce {
		s.Live.Tries++
	}
	if err := m.save(); err != nil {
		*s.Live = was
		return LiveJob{}, err
	}
	job := *s.Live
	m.running[id] = BackupJob{Kind: "live", StartedAt: m.now().UTC(), Actor: actor}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		m.backFromLive(context.Background(), id, job.Domain, job.result(), liveCause{job.Why, job.Next, job.Detail}, how)
	}()
	return job.LiveJob, nil
}

// liveAfterRestore is what a restore that has just ended changes in what is told
// of the last test copy. It asks the account broker, so the caller does not hold
// mu yet; what it answers runs with it.
func (m *Manager) liveAfterRestore(ctx context.Context, id string, result BackupResult) func(*siteState) {
	m.mu.Lock()
	var job liveState
	s := m.st.Sites[id]
	left := s != nil && s.Live != nil && s.Live.Ended
	if left {
		job = *s.Live
	}
	m.mu.Unlock()
	worked := result.Status == "succeeded"
	if !left {
		// How the last one ended says nothing of the files there are now.
		return func(s *siteState) {
			if worked && (result.What == "files" || result.What == "both") {
				s.LastLive = nil
			}
		}
	}
	state, err := m.liveState(ctx, id, job.Snapshot, false)
	return func(s *siteState) {
		// Without an answer the next look says it.
		if err == nil && s.Live != nil {
			s.found(state, worked)
		}
	}
}
