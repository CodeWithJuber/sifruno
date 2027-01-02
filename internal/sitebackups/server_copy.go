package sitebackups

import (
	"context"
	"errors"
	"time"

	"sifruno/internal/hostaccounts"
)

// ServerState packs the panel's own state for the broker to read, and takes
// the packed file away again (panelstate.State).
type ServerState interface {
	Pack() error
	Remove() error
}

// ServerCopy is a finished copy of the server's own settings (the panel's
// state and the broker's records) to the backup storage.
type ServerCopy struct {
	Status     string    `json:"status" enum:"succeeded,failed"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Actor      string    `json:"actor"`
	Snapshot   string    `json:"snapshot,omitempty"`
	Bytes      uint64    `json:"bytes" doc:"The copy's size before compression, 0 for a failed one."`
	Message    string    `json:"message"`
	Step       string    `json:"step,omitempty"`
	Detail     string    `json:"detail,omitempty"`
}

// ServerCopies are the running and the last copies of the server's own
// settings.
type ServerCopies struct {
	RunningSince *time.Time  `json:"running_since" doc:"When the copy running now began, or null."`
	Last         *ServerCopy `json:"last" doc:"The last copy that ended, whether it succeeded or not. Null before one has."`
	LastGood     *ServerCopy `json:"last_good" doc:"The last copy that succeeded: what a new server can be set up from. Null before one has."`
}

// serverCopyJob is the server copy's place among the running jobs, which
// are otherwise named by account ID.
const serverCopyJob = "server"

// SetServerState turns on the copies of the server's own settings, and
// removes what a panel stopped in the middle of one left.
func (m *Manager) SetServerState(own ServerState) error {
	m.own = own
	return own.Remove()
}

// serverCopies is what Server shows of them. The caller holds mu.
func (m *Manager) serverCopies() ServerCopies {
	out := ServerCopies{Last: m.st.ServerCopy, LastGood: m.st.GoodServerCopy}
	if r, ok := m.running[serverCopyJob]; ok {
		out.RunningSince = &r.StartedAt
	}
	return out
}

// CopyServerNow starts a copy of the server's own settings in the
// background. ErrBusy: one is running.
func (m *Manager) CopyServerNow(actor string) error {
	if m.own == nil {
		return errors.New("the panel has no state to copy")
	}
	started, err := m.begin(serverCopyJob, "server-copy", actor)
	if err != nil {
		return err
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		var result ServerCopy
		_ = m.inTurn(context.Background(), func() (err error) {
			result, err = m.copyServer(context.Background(), actor, "Copy now on the Backups page", started)
			return err
		})
		m.serverCopied(result)
	}()
	return nil
}

// nightlyServerCopy makes the night's copy unless it was made or tried. It
// answers false when the panel is stopping, or the server has no turn for it, so
// that the copy is tried again.
func (m *Manager) nightlyServerCopy(ctx context.Context, night string) bool {
	m.mu.Lock()
	done := m.own == nil || m.st.ServerCopyNight == night
	m.mu.Unlock()
	if done {
		return true
	}
	started, err := m.begin(serverCopyJob, "server-copy", "scheduler")
	if err != nil {
		return true // the one a person started is tonight's too
	}
	work, cancel := context.WithTimeout(ctx, m.siteLimit)
	result, err := m.copyServer(work, "scheduler", "Nightly copy", started)
	cancel()
	if putOff(err) {
		m.end(serverCopyJob, nil)
		return false
	}
	m.serverCopied(result)
	if ctx.Err() != nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.ServerCopyNight = night
	_ = m.save()
	return true
}

// copyServer packs the panel's state, has the broker copy it with its own,
// and answers the result, unrecorded. The caller has marked the copy as running.
func (m *Manager) copyServer(ctx context.Context, actor, reason string, started BackupJob) (ServerCopy, error) {
	result := ServerCopy{StartedAt: started.StartedAt, Actor: actor}
	var made hostaccounts.ServerCopy
	err := m.own.Pack()
	var failed *hostaccounts.BackupError
	if err != nil && !errors.As(err, &failed) {
		err = &hostaccounts.BackupError{Step: "state", Detail: technical(err.Error())}
	}
	if err == nil {
		made, err = m.broker.BackupServer(ctx, hostaccounts.ServerCopyInput{Reason: reason}, actor)
	}
	_ = m.own.Remove() // and again before the next one, and at the next start
	result.FinishedAt = m.now().UTC()
	if err != nil {
		result.Status = "failed"
		result.Message, result.Step, result.Detail = Explain(err, m.kindThere("server"))
	} else {
		result.Status, result.Snapshot, result.Bytes = "succeeded", made.ID, made.Bytes
		result.Message = "The server's own settings were copied to the backup storage."
	}
	return result, err
}

// serverCopied ends the running copy with its result.
func (m *Manager) serverCopied(result ServerCopy) {
	m.end(serverCopyJob, func(st *state) {
		st.ServerCopy = &result
		if result.Status == "succeeded" {
			st.GoodServerCopy = &result
		}
	})
}
