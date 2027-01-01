package hostaccounts

import (
	"context"
	"sync"
	"time"
)

// backupMu lets one backup operation run at a time, and some take hours. A
// website that is being filled from its test copy answers 503, so whoever closes
// it has that lock first, and it is kept for the way back until the caller says
// how it ended. Nothing waits for backupMu while it holds mu; whoever has both
// took backupMu first (README, "The backup lock").

// liveLockKept is how long the lock waits for the next step about the website
// it is kept for. The panel asks for the way back at most every five minutes.
const liveLockKept = 10 * time.Minute

// backupLockWait is how long a backup operation waits for the others before it
// answers that it has to. A website on its way to its test copy's content can
// have the lock for hours, longer than any request waits; the caller asks again.
const backupLockWait = time.Minute

// backupLockHold is backupMu, locked and kept for one website's next step.
type backupLockHold struct {
	id    string
	timer *time.Timer
}

type backupLockState struct {
	mu   sync.Mutex // taken after backupMu, never before it
	held *backupLockHold
}

// lockBackupFor takes backupMu for work on a website, at once when it is kept
// for that website, and else in its turn among the others that wait. It gives
// up with ctx. release, or keepBackupLock, gives it back.
func (s *store) lockBackupFor(ctx context.Context, id string) (release func(), err error) {
	s.backupHold.mu.Lock()
	if h := s.backupHold.held; h != nil && h.id == id {
		h.timer.Stop()
		s.backupHold.held = nil
		s.backupHold.mu.Unlock()
		return s.backupMu.Unlock, nil
	}
	s.backupHold.mu.Unlock()
	return s.waitBackupLock(ctx)
}

// takeBackupLock is waitBackupLock for an operation that can begin later. With
// an id it takes the lock that is kept for that website at once.
func (s *store) takeBackupLock(ctx context.Context, id string) (release func(), err error) {
	waiting, stop := context.WithTimeout(context.WithoutCancel(ctx), orWait(s.backupLockWait, backupLockWait))
	defer stop()
	if id == "" {
		release, err = s.waitBackupLock(waiting)
	} else {
		release, err = s.lockBackupFor(waiting, id)
	}
	if err != nil {
		return nil, &BackupError{Step: "wait", Detail: "Another backup or restore on this server was still running. This one had not begun, and nothing was changed."}
	}
	return release, nil
}

// waitBackupLock takes backupMu in its turn, and gives up with ctx.
func (s *store) waitBackupLock(ctx context.Context) (release func(), err error) {
	if s.backupMu.TryLock() {
		return s.backupMu.Unlock, nil
	}
	got, gone := make(chan struct{}), make(chan struct{})
	go func() {
		s.backupMu.Lock()
		select {
		case got <- struct{}{}:
		case <-gone:
			s.backupMu.Unlock()
		}
	}()
	select {
	case <-got:
		return s.backupMu.Unlock, nil
	case <-ctx.Done():
		close(gone)
		return nil, ctx.Err()
	}
}

// freeBackupLock gives back the lock that is kept for a website, if it is.
func (s *store) freeBackupLock(id string) {
	s.backupHold.mu.Lock()
	h := s.backupHold.held
	mine := h != nil && h.id == id
	if mine {
		h.timer.Stop()
		s.backupHold.held = nil
	}
	s.backupHold.mu.Unlock()
	if mine {
		s.backupMu.Unlock()
	}
}

// keepBackupLock keeps backupMu, which the caller has, for the next step about
// a website. late runs when none comes in time, before the lock is given back.
func (s *store) keepBackupLock(id string, late func()) {
	s.backupHold.mu.Lock()
	defer s.backupHold.mu.Unlock()
	h := &backupLockHold{id: id}
	h.timer = time.AfterFunc(orWait(s.backupLockKept, liveLockKept), func() {
		s.backupHold.mu.Lock()
		mine := s.backupHold.held == h
		if mine {
			s.backupHold.held = nil
		}
		s.backupHold.mu.Unlock()
		if !mine {
			return
		}
		late()
		s.backupMu.Unlock()
	})
	s.backupHold.held = h
}
