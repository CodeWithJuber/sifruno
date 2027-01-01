package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"sifruno/internal/olsweb"
)

// containerSystem is what the operations of an app in a container do on the
// server (container_linux.go; tests give their own).
type containerSystem interface {
	Offered() bool
	Ready() error
	Records() (records []containerRecord, damaged []string, err error)
	Save(containerRecord) error
	EnvFile(id string, n uint64) string
	SaveEnv(id string, n uint64, values map[string]string) error
	Env(id string, n uint64) (map[string]string, error)
	KeepEnv(id string, n uint64) error
	Pull(ctx context.Context, b containerBox, image string) (string, error)
	KeepImage(ctx context.Context, b containerBox, id string) error
	Clear(ctx context.Context, b containerBox) error
	Install(ctx context.Context, b containerBox, s containerSettings) error
	// Start answers when the container is there, or, without wait, at once.
	Start(ctx context.Context, uid int, wait bool) error
	// Stop answers when no process of the app is left. When that takes too
	// long, others ends what else the website runs.
	Stop(ctx context.Context, uid int, others func(context.Context) error) error
	Uninstall(ctx context.Context, uid int, others func(context.Context) error) error
	EndDownloads(ctx context.Context) error
	Sweep(ctx context.Context, held map[int]bool) error
	Status(ctx context.Context, uid, port int) (ContainerStatus, error)
	// Listens waits until something listens on the port of the app that was
	// started at since.
	Listens(ctx context.Context, uid, port int, since time.Time, limit time.Duration) error
	Log(ctx context.Context, uid int, since time.Time, lines int) ([]ContainerLogLine, error)
}

// A change of an app holds its account busy, as a WordPress install does
// (installing), and runs outside the store's lock but for the moment the
// website's domain changes hands. The record says what is in force
// (Settings) and what is being brought in (Pending.Next); the files, units
// and the web server's config all follow from it. So whatever a stopped
// broker or a failure left half done, settleApp makes the server match the
// record: at the broker's next start, or before the app's next change.

// containerWork is a change of an app that runs now. s.mu guards leaving.
type containerWork struct {
	action string
	cancel context.CancelFunc
	done   chan struct{} // closed when it is settled
	// over: the change before it was unfinished when it began.
	over bool
	// leaving: the website is being suspended or deleted, which ended it.
	leaving bool
}

// loadContainers reads the records before the first render of the web
// server's config, which they are part of. A damaged one does not stop the
// broker: its website is served from public_html, and its app is stopped.
func (s *store) loadContainers() error {
	if s.containers == nil {
		return nil
	}
	records, damaged, err := s.containers.Records()
	if err != nil {
		return err
	}
	s.apps = map[string]containerRecord{}
	for _, c := range records {
		// A removal that a stopped broker left goes on (settleApp), so the
		// first render has public_html already.
		if c.removes() {
			c = c.settled()
		}
		s.apps[c.AccountID] = c
	}
	for _, id := range damaged {
		fmt.Fprintf(os.Stderr, "sifruno broker: the file of the app of account %s cannot be read, so its website is served from public_html; set the app up again on the website's page\n", id)
	}
	return nil
}

func (s *store) containerBox(r record, c containerSettings) containerBox {
	return containerBox{UID: r.Account.UID, Username: r.Account.Username, Home: r.Account.Home, Limits: recordLimits(r), EnvFile: s.containers.EnvFile(r.Account.ID, c.Env)}
}

// saveContainer keeps a record on the disk, then in memory. s.mu is held.
func (s *store) saveContainer(c containerRecord) error {
	c.UpdatedAt = time.Now().UTC()
	if len(c.Events) > maxContainerEvents {
		c.Events = slices.Clone(c.Events[len(c.Events)-maxContainerEvents:])
	}
	if s.containers.Save(c) != nil {
		return ErrUnavailable
	}
	s.apps[c.AccountID] = c
	return nil
}

// unfinished is the answer to a change that is neither done nor undone. The
// record keeps it as pending.
func unfinished(r record, step string, cause error) error {
	logRecovery("container", r, step, cause)
	return &ContainerError{Step: StepUnfinished}
}

// endPending records how the pending change ended.
func (c *containerRecord) endPending(status, step string) {
	p := c.Pending
	c.Events = append(slices.Clone(c.Events), containerEvent{At: time.Now().UTC(), Action: p.Action, Status: status, Actor: p.Actor, Reason: p.Reason, Image: c.Settings.Image, ImageID: c.Settings.ImageID, Step: step})
	c.Pending = nil
}

func accountRecord(items []record, id string) (record, bool) {
	for _, r := range items {
		if r.Account.ID == id {
			return r, true
		}
	}
	return record{}, false
}

// Container answers with the app as it is now.
func (s *store) Container(ctx context.Context, id string) (Container, error) {
	if ctx == nil || !idPattern.MatchString(id) {
		return Container{}, ErrInvalid
	}
	s.mu.Lock()
	items, err := s.records()
	r, found := accountRecord(items, id)
	c, has := s.apps[id]
	system, works := s.containers, s.containerWork[id] != nil
	s.mu.Unlock()
	switch {
	case err != nil:
		return Container{}, err
	case !found:
		return Container{}, ErrNotFound
	case system == nil:
		return Container{AccountID: id}, nil
	}
	out := Container{AccountID: id, Offered: system.Offered() && system.Ready() == nil}
	if !has {
		return out, nil
	}
	out.Revision = c.Revision
	switch {
	case c.Pending == nil:
	case !works:
		out.Unfinished = c.Pending.Action
	default:
		out.Working = c.Pending.Action
		if c.Pending.Next != nil {
			out.WorkingImage = c.Pending.Next.Image
		}
	}
	if c.Settings.Image == "" {
		return out, nil
	}
	out.SetUp = true
	out.Image, out.ImageID, out.Port = c.Settings.Image, c.Settings.ImageID, c.Settings.Port
	out.Command, out.EnvNames = slices.Clone(c.Settings.Command), slices.Clone(c.Settings.EnvNames)
	status, err := system.Status(ctx, r.Account.UID, c.Settings.Port)
	if err != nil {
		return Container{}, ErrUnavailable
	}
	switch {
	case r.Account.State == "suspended":
		status = ContainerStatus{State: "suspended"}
	case c.Stopped:
		status = ContainerStatus{State: "stopped", Since: status.Since}
	}
	out.Status = status
	return out, nil
}

// ContainerLog reads the lines written since this app was set up: a user
// number can have been another account's before.
func (s *store) ContainerLog(ctx context.Context, id string) ([]ContainerLogLine, error) {
	if ctx == nil || !idPattern.MatchString(id) {
		return nil, ErrInvalid
	}
	s.mu.Lock()
	c, has := s.apps[id]
	system := s.containers
	s.mu.Unlock()
	if system == nil || !has {
		return nil, ErrNotFound
	}
	return system.Log(ctx, c.UID, c.CreatedAt, maxLogLines)
}

// beginContainer admits a change, records it as pending and holds the
// account busy until endContainer. The context it answers with is the
// change's: the change goes on when the person who asked for it is gone.
func (s *store) beginContainer(ctx context.Context, id, action string, revision uint64, actor, reason string) (context.Context, record, containerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	none := func(err error) (context.Context, record, containerRecord, error) {
		return nil, record{}, containerRecord{}, err
	}
	if !idPattern.MatchString(id) || !validText(actor, 120) || !validText(reason, 500) {
		return none(ErrInvalid)
	}
	if s.web == nil || s.containers == nil {
		return none(ErrContainersOff)
	}
	items, err := s.mutationReady(ctx)
	if err != nil {
		return none(err)
	}
	r, found := accountRecord(items, id)
	if !found {
		return none(ErrNotFound)
	}
	c, has := s.apps[id]
	brings := action == "set" || action == "newest"
	switch {
	case c.Revision != revision || s.installing[id] || !r.Web.enabled() || !has && action != "set":
		return none(ErrConflict)
	case r.Account.State != "active" && action != "stop" && action != "remove":
		return none(ErrConflict)
	case brings && !s.containers.Offered():
		return none(ErrContainersOff)
	case (brings || action == "start") && s.containers.Ready() != nil:
		return none(ErrContainersOff)
	case s.native.Verify(ctx, r) != nil:
		return none(ErrConflict)
	}
	// The last change is neither done nor undone. It is brought to an end
	// first; a removal does not need that, and is unfinished itself if it is
	// refused.
	over := has && c.Pending != nil
	freed := has && c.removes() && c.Pending.Settled
	if over && action != "remove" {
		if err := s.settleNow(ctx, items, r, c); err != nil {
			return none(unfinished(r, "bring the last change to an end", err))
		}
		if c, has = s.apps[id]; !has && action != "set" {
			return none(ErrConflict)
		}
	}
	if !has {
		name, err := randomID()
		if err != nil {
			return none(err)
		}
		now := time.Now().UTC()
		c = containerRecord{Version: 1, AccountID: id, UID: r.Account.UID, Name: name, Revision: uint64(now.UnixMicro()), CreatedAt: now, Events: []containerEvent{}}
	}
	c.Pending = &containerPending{Action: action, Actor: actor, Reason: reason, At: time.Now().UTC(), Settled: freed && action == "remove"}
	if err := s.saveContainer(c); err != nil {
		return none(err)
	}
	if s.installing == nil {
		s.installing = map[string]bool{}
	}
	if s.containerWork == nil {
		s.containerWork = map[string]*containerWork{}
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), containerWorkTime)
	s.installing[id] = true
	s.containerWork[id] = &containerWork{action: action, over: over, cancel: cancel, done: make(chan struct{})}
	return work, r, c, nil
}

// endContainer is the end of what beginContainer began.
func (s *store) endContainer(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.containerWork[id]
	delete(s.installing, id)
	delete(s.containerWork, id)
	w.cancel()
	close(w.done)
}

// leaveContainer ends a change of the account's app that still runs, which
// can take many minutes, and waits until it is settled: a suspend or a delete
// comes first. A request from before the account's last change is refused, so
// it ends nothing.
func (s *store) leaveContainer(ctx context.Context, id string, revision uint64) {
	s.mu.Lock()
	w := s.containerWork[id]
	items, err := s.records()
	r, found := accountRecord(items, id)
	if w == nil || err != nil || !found || r.Account.Revision != revision {
		s.mu.Unlock()
		return
	}
	// A stop and a removal are short, and go where this goes.
	if w.action != "stop" && w.action != "remove" {
		w.leaving = true
		w.cancel()
	}
	s.mu.Unlock()
	late := time.NewTimer(containerSettleTime)
	defer late.Stop()
	select {
	case <-w.done:
	case <-ctx.Done():
	case <-late.C:
	}
}

// left says whether leaveContainer ended the change of this app.
func (s *store) left(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.containerWork[id]
	return w != nil && w.leaving
}

func (s *store) SetContainer(ctx context.Context, id string, in ContainerInput, actor string) (Container, error) {
	if snapshotReentry(ctx, s) {
		return Container{}, ErrConflict
	}
	if ctx == nil || !validContainerInput(in) {
		return Container{}, ErrInvalid
	}
	work, r, c, err := s.beginContainer(ctx, id, "set", in.ExpectedRevision, actor, in.Reason)
	if err != nil {
		return Container{}, err
	}
	defer s.endContainer(id)
	next := containerSettings{Image: in.Image, Port: in.Port, Command: slices.Clone(in.Command), Env: c.Settings.Env + 1}
	if err := s.nextEnv(c, in.Env, &next); err != nil {
		return Container{}, s.putBack(work, r, c, err, false)
	}
	if err := s.bringIn(work, r, c, next); err != nil {
		return Container{}, err
	}
	return s.Container(context.WithoutCancel(ctx), id)
}

// nextEnv writes the values the new settings run with. A variable without a
// value keeps the one it has, and one that has none is refused.
func (s *store) nextEnv(c containerRecord, env []ContainerEnv, next *containerSettings) error {
	values, old := map[string]string{}, map[string]string{}
	if c.Settings.Env > 0 {
		var err error
		if old, err = s.containers.Env(c.AccountID, c.Settings.Env); err != nil {
			return err
		}
	}
	for _, e := range env {
		value, kept := old[e.Name]
		if e.Value != nil {
			value = *e.Value
		} else if !kept {
			return ErrInvalid
		}
		values[e.Name] = value
		next.EnvNames = append(next.EnvNames, e.Name)
	}
	slices.Sort(next.EnvNames)
	return s.containers.SaveEnv(c.AccountID, next.Env, values)
}

// bringIn downloads the image, starts it in place of what ran, and once the
// app listens on its port makes the settings the ones in force. Until then
// the website shows what it showed, but for the seconds of the change itself.
func (s *store) bringIn(ctx context.Context, r record, c containerRecord, next containerSettings) error {
	box := s.containerBox(r, next)
	c.Pending.Next = &next
	s.mu.Lock()
	err := s.saveContainer(c)
	s.mu.Unlock()
	if err != nil {
		return s.putBack(ctx, r, c, err, false)
	}
	if next.ImageID, err = s.containers.Pull(ctx, box, next.Image); err != nil {
		return s.putBack(ctx, r, c, err, false)
	}
	// An app that a person stopped stays stopped with a newer image.
	starts := c.Pending.Action == "set" || !c.Stopped
	if c.Pending.Action == "newest" && next.ImageID == c.Settings.ImageID {
		// It is the newest already. One that runs is not disturbed; one that
		// does not may have lost its image, which is there again now.
		if status, err := s.containers.Status(ctx, box.UID, next.Port); !starts || err == nil && status.State == "running" {
			return s.closeContainer(r, c, nil)
		}
	}
	err = s.containers.Install(ctx, box, next)
	if err == nil && starts {
		// The old app ends first: neither its last lines nor systemd's count
		// of how often it ended are the new one's.
		err = s.containers.Stop(ctx, box.UID, s.endsAll(r))
	}
	since := time.Now()
	if err == nil && starts {
		err = s.containers.Start(ctx, box.UID, true)
	}
	if err == nil && starts {
		err = s.containers.Listens(ctx, box.UID, next.Port, since, containerListenTime)
	}
	if err != nil {
		return s.putBack(ctx, r, c, err, true)
	}
	if half, err := s.takeDomain(ctx, r, &c, next, !starts); err != nil {
		if half {
			return err
		}
		return s.putBack(ctx, r, c, err, true)
	}
	// What the old settings left. A failure costs disk space only; the next
	// change removes it.
	if s.containers.KeepEnv(c.AccountID, next.Env) != nil || s.containers.KeepImage(ctx, box, next.ImageID) != nil {
		logCleanup(r.Account.ID, "remove the old image or environment", ErrUnavailable)
	}
	return nil
}

// takeDomain makes the new settings the ones in force and, the first time,
// gives the app the website's domain. After an error with half false nothing
// is changed, and c is as it was; with half true the record holds the new
// settings, and the rest is left to do.
func (s *store) takeDomain(ctx context.Context, r record, c *containerRecord, next containerSettings, stopped bool) (half bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Refused, too, while any other account's operation is unfinished: the
	// web server's config is one for all.
	items, err := s.mutationReady(ctx)
	if err != nil {
		return false, err
	}
	before := *c
	first := c.Settings.Image == ""
	pending := *c.Pending
	pending.Next, pending.Settled = nil, true
	c.Settings, c.Stopped, c.Pending = next, stopped, &pending
	if err := s.saveContainer(*c); err != nil {
		*c = before
		return false, err
	}
	if first {
		switch err := s.applySites(ctx, items, r.Account.ID); {
		case errors.Is(err, ErrWebRejected):
			// The old config went back. putBack writes the record.
			*c = before
			s.apps[c.AccountID] = before
			return false, &ContainerError{Step: StepWeb}
		case err != nil:
			// The config may be half written.
			return true, unfinished(r, "site list with the app", err)
		}
	}
	c.Revision++
	c.endPending("succeeded", "")
	if err := s.saveContainer(*c); err != nil {
		return true, unfinished(r, "record that the change is done", err)
	}
	return false, nil
}

// closeContainer records how a change ended that is done, or failed for cause
// and is undone. The answer is cause.
func (s *store) closeContainer(r record, c containerRecord, cause error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cause == nil {
		c.endPending("succeeded", "")
	} else {
		c.endPending("failed", stepOf(cause))
	}
	if err := s.saveContainer(c); err != nil {
		return unfinished(r, "record how the change ended", err)
	}
	return cause
}

// stepOf is the step a failed change ended at, for its event.
func stepOf(err error) string {
	var failed *ContainerError
	if errors.As(err, &failed) {
		return failed.Step
	}
	return ""
}

// putBack ends a change that failed for cause: the app runs again as the
// record in force says, or, where there was none yet, everything goes. The
// answer is cause. ended says whether the old app was ended for the new one;
// one that was not runs on undisturbed.
func (s *store) putBack(ctx context.Context, r record, c containerRecord, cause error, ended bool) error {
	// On a limit of its own: the change's may be over, or was cut short.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), containerBackTime)
	defer cancel()
	left := s.left(c.AccountID)
	if left {
		cause = &ContainerError{Step: StepLeft}
	}
	if c.Settings.Image == "" {
		if err := s.dropContainer(ctx, r, c.AccountID); err != nil {
			return err
		}
		return cause
	}
	box := s.containerBox(r, c.Settings)
	var err error
	if ended {
		if err = s.containers.Install(ctx, box, c.Settings); err == nil {
			err = s.containers.Stop(ctx, box.UID, s.endsAll(r))
		}
		if err == nil && !c.Stopped {
			// What ended the change stops the app next: it does not wait.
			err = s.containers.Start(ctx, box.UID, !left)
		}
	}
	if err != nil {
		// It is as it was before the change, and does not start: its page
		// shows that, and systemd goes on trying.
		logCleanup(r.Account.ID, "start the app again as it was", err)
	}
	if s.containers.KeepEnv(c.AccountID, c.Settings.Env) != nil || !left && s.containers.KeepImage(ctx, box, c.Settings.ImageID) != nil {
		logCleanup(r.Account.ID, "remove the image or environment that did not work", ErrUnavailable)
	}
	return s.closeContainer(r, c, cause)
}

// dropContainer removes everything an app left but app-data, its record last.
func (s *store) dropContainer(ctx context.Context, r record, id string) error {
	if err := s.containers.Uninstall(ctx, r.Account.UID, s.endsAll(r)); err != nil {
		return unfinished(r, "remove the units", err)
	}
	if err := s.containers.Clear(ctx, s.containerBox(r, containerSettings{})); err != nil {
		logCleanup(id, "remove the image from "+containerFolder, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.containers.KeepEnv(id, 0); err != nil {
		return unfinished(r, "remove the app's files", err)
	}
	delete(s.apps, id)
	return nil
}

func (s *store) ChangeContainer(ctx context.Context, id string, in ContainerChange, actor string) (Container, error) {
	if snapshotReentry(ctx, s) {
		return Container{}, ErrConflict
	}
	if ctx == nil || in.ExpectedRevision == 0 || !slices.Contains([]string{"start", "stop", "newest", "remove"}, in.Action) {
		return Container{}, ErrInvalid
	}
	work, r, c, err := s.beginContainer(ctx, id, in.Action, in.ExpectedRevision, actor, in.Reason)
	if err != nil {
		return Container{}, err
	}
	defer s.endContainer(id)
	switch in.Action {
	case "newest":
		next := c.Settings
		next.Command, next.EnvNames = slices.Clone(next.Command), slices.Clone(next.EnvNames)
		err = s.bringIn(work, r, c, next)
	case "remove":
		err = s.removeContainer(work, r, c)
	default:
		err = s.switchContainer(work, r, c, in.Action == "start")
	}
	if err != nil {
		return Container{}, err
	}
	return s.Container(context.WithoutCancel(ctx), id)
}

// switchContainer starts or stops the app. The record is changed first: after
// a crash the next start of the broker does what it says.
func (s *store) switchContainer(ctx context.Context, r record, c containerRecord, on bool) error {
	before := c.Stopped
	c = c.settled()
	c.Stopped = !on
	s.mu.Lock()
	err := s.saveContainer(c)
	s.mu.Unlock()
	switch {
	case err != nil:
	case on:
		if err = s.containers.Install(ctx, s.containerBox(r, c.Settings), c.Settings); err == nil {
			err = s.containers.Start(ctx, r.Account.UID, true)
		}
	default:
		err = s.containers.Stop(ctx, r.Account.UID, s.endsAll(r))
	}
	if err == nil {
		c.Revision++
		return s.closeContainer(r, c, nil)
	}
	c.Stopped = before
	if s.left(c.AccountID) {
		err = &ContainerError{Step: StepLeft}
	}
	if on && before {
		back, cancel := context.WithTimeout(context.WithoutCancel(ctx), containerBackTime)
		defer cancel()
		if s.containers.Stop(back, r.Account.UID, s.endsAll(r)) != nil {
			logCleanup(r.Account.ID, "stop the app that did not start", ErrUnavailable)
		}
	}
	return s.closeContainer(r, c, err)
}

// removeContainer gives the domain back to public_html, then removes the app.
// app-data stays: it is the website's.
func (s *store) removeContainer(ctx context.Context, r record, c containerRecord) error {
	s.mu.Lock()
	items, err := s.mutationReady(ctx)
	if err == nil {
		var half bool
		if half, err = s.freeDomain(ctx, items, r, c); half {
			s.mu.Unlock()
			return unfinished(r, "site list without the app", err)
		}
	}
	if err != nil {
		defer s.mu.Unlock()
		if s.containerWork[c.AccountID].over {
			return unfinished(r, "remove an app whose last change is unfinished", err)
		}
		// Nothing is changed, and every render until now had the app: another
		// account's unfinished operation holds up every change, or the web
		// server refused the config.
		if errors.Is(err, ErrWebRejected) {
			err = &ContainerError{Step: StepWeb}
		}
		c.endPending("failed", stepOf(err))
		if e := s.saveContainer(c); e != nil {
			return unfinished(r, "record that the change was undone", e)
		}
		return err
	}
	s.mu.Unlock()
	return s.dropContainer(ctx, r, c.AccountID)
}

// freeDomain writes the site list without the app that is being removed. s.mu
// is held, so no other render comes between the record and the list. After an
// error with half false the domain is whose it was; with half true the config
// may be half written.
func (s *store) freeDomain(ctx context.Context, items []record, r record, c containerRecord) (half bool, err error) {
	if err := s.saveContainer(c.settled()); err != nil {
		return false, err
	}
	err = s.applySites(ctx, items, r.Account.ID)
	// After a refusal the old config is back.
	return err != nil && !errors.Is(err, ErrWebRejected), err
}

// ---- What the account's own changes do to its app ------------------------------
//
// Each is called with s.mu held, by an operation that has begun.

// endsAll ends everything the website runs, for an app that does not stop
// when told to (containerSystem.Stop).
func (s *store) endsAll(r record) func(context.Context) error {
	return func(ctx context.Context) error { return s.native.EndProcesses(ctx, r) }
}

// stopApp ends the app before the account's processes are ended: systemd
// would start it again at once.
func (s *store) stopApp(ctx context.Context, r record) error {
	if _, has := s.apps[r.Account.ID]; !has {
		return nil
	}
	return s.containers.Stop(context.WithoutCancel(ctx), r.Account.UID, s.endsAll(r))
}

// deleteUser removes the account's user and home (nativeSystem.Delete), and
// its app with them. When nothing was removed the app runs again. A stop that
// fails does not keep the account: Delete ends every process of the user
// itself, and removes nothing while one is left.
func (s *store) deleteUser(ctx context.Context, r *record) error {
	if err := s.stopApp(ctx, *r); err != nil {
		logCleanup(r.Account.ID, "stop the app before the user goes", err)
	}
	err := s.native.Delete(ctx, *r, s.homeMoved(r))
	switch {
	case err == nil:
		s.forgetApp(ctx, *r)
	case errors.Is(err, errAccountBusy), errors.Is(err, errNothingRemoved):
		s.resumeApp(ctx, *r)
	}
	return err
}

// resumeApp starts it again as its record says, and does not wait for it.
func (s *store) resumeApp(ctx context.Context, r record) {
	c, has := s.apps[r.Account.ID]
	if !has || c.Stopped || !c.serves() || r.Account.State != "active" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	err := s.containers.Install(ctx, s.containerBox(r, c.Settings), c.Settings)
	if err == nil {
		err = s.containers.Start(ctx, r.Account.UID, false)
	}
	if err != nil {
		logCleanup(r.Account.ID, "start the app", err)
	}
}

// appAside is for a restore into the home, which writes over files that the
// app has open: stop ends the app before that, start has it run again if its
// record says so. stop is nil for an account without an app. The restore holds
// the account busy, so nothing else changes the app meanwhile, and s.mu is not
// held for the stop.
func (s *store) appAside(ctx context.Context, r record) (stop func() error, start func()) {
	id := r.Account.ID
	s.mu.Lock()
	c, has := s.apps[id]
	s.mu.Unlock()
	if !has {
		return nil, func() {}
	}
	aside := false
	stop = func() error {
		aside = true
		if s.containers.Stop(ctx, c.UID, s.endsAll(r)) != nil {
			return &BackupError{Step: "place", Detail: "The website's app in a container could not be stopped, and it may write to the same files, so nothing was restored. Press Stop on the website's page, then try again."}
		}
		return nil
	}
	start = func() {
		if !aside {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		items, err := s.records()
		if r, found := accountRecord(items, id); err == nil && found {
			s.resumeApp(ctx, r)
		} else {
			logCleanup(id, "start the app after the restore", ErrUnavailable)
		}
	}
	return stop, start
}

// sites is webSites with the apps that have a website's domain now.
func (s *store) sites(items []record, except string, access map[string]siteAccess) []olsweb.Site {
	sites := webSites(items, except, access)
	// The firewall's own setting of each website (store_firewall.go).
	for id := range s.fwSites {
		for i := range sites {
			if sites[i].Name == siteName(id) {
				sites[i].WAF = s.siteWAF(id)
			}
		}
	}
	for id, c := range s.apps {
		if !c.serves() {
			continue
		}
		for i := range sites {
			if sites[i].Name == siteName(id) {
				sites[i].App = containerApp(c.UID, c.Name)
			}
		}
	}
	return sites
}

// limitApp writes the account's new limits to its app, which runs on. While
// the account is busy the limits cannot change (setPlan refuses that), and a
// change of the app has units of its own on the disk, which stay.
func (s *store) limitApp(ctx context.Context, r record) {
	c, has := s.apps[r.Account.ID]
	if !has || c.Settings.Image == "" || c.Pending != nil || s.installing[r.Account.ID] {
		return
	}
	if err := s.containers.Install(context.WithoutCancel(ctx), s.containerBox(r, c.Settings), c.Settings); err != nil {
		logCleanup(r.Account.ID, "give the app its new limits", err)
	}
}

// forgetApp removes what is left of the app of a deleted account; its home,
// with the image in it, is gone already. What cannot go now is swept at the
// broker's next start.
func (s *store) forgetApp(ctx context.Context, r record) {
	if _, has := s.apps[r.Account.ID]; !has {
		return
	}
	delete(s.apps, r.Account.ID)
	if errors.Join(s.containers.Uninstall(context.WithoutCancel(ctx), r.Account.UID, s.endsAll(r)), s.containers.KeepEnv(r.Account.ID, 0)) != nil {
		logCleanup(r.Account.ID, "remove the units and the file of the app", ErrUnavailable)
	}
}

// ---- At the start of the broker ---------------------------------------------------

// finishContainersAtStart settles every app. The error says that something is
// left to do.
func (s *store) finishContainersAtStart(ctx context.Context) error {
	if s.containers == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.records()
	if err != nil {
		return err
	}
	// First, or one goes on writing into a folder that settleApp removed.
	failed := s.containers.EndDownloads(ctx)
	held := map[int]bool{}
	render := false
	for _, id := range sortedApps(s.apps) {
		c := s.apps[id]
		r, found := accountRecord(items, id)
		if !found || r.Account.UID != c.UID {
			delete(s.apps, id)
			failed = errors.Join(failed, s.containers.KeepEnv(id, 0))
			continue // Sweep removes its units
		}
		changed, err := s.settleApp(ctx, r, c)
		failed, render = errors.Join(failed, err), render || changed
		if _, has := s.apps[id]; has {
			held[c.UID] = true
		}
	}
	failed = errors.Join(failed, s.containers.Sweep(ctx, held))
	if render && s.web != nil {
		if items, err := s.mutationReady(ctx); err != nil {
			failed = errors.Join(failed, err)
		} else {
			failed = errors.Join(failed, s.applySites(ctx, items, ""))
		}
	}
	return failed
}

// settleApp brings a change that is half done to an end and makes the units
// agree with the record. An app that runs and whose units are right is not
// touched. render says that the site list has to be written again. s.mu is
// held, and no change of the app runs.
func (s *store) settleApp(ctx context.Context, r record, c containerRecord) (render bool, err error) {
	id := c.AccountID
	status, err := s.containers.Status(ctx, c.UID, c.Settings.Port)
	if err != nil {
		return false, err
	}
	// The website is on its way out: its app does not start again, and goes
	// with it (deleteUser) or comes back with it (resumeApp).
	if p := r.Pending; p != nil && (p.Action == "delete" || p.Action == "state" && p.Target == "suspended") {
		if status.State == "stopped" {
			return false, nil
		}
		return false, s.containers.Stop(ctx, c.UID, s.endsAll(r))
	}
	interrupted := c.Pending != nil
	if interrupted && (c.Pending.Action == "remove" || c.Settings.Image == "") {
		// Its domain is public_html's in every render from here on.
		if err := s.containers.Uninstall(ctx, c.UID, s.endsAll(r)); err != nil {
			return false, err
		}
		if err := s.containers.Clear(ctx, s.containerBox(r, c.Settings)); err != nil {
			logCleanup(id, "remove the image from "+containerFolder, err)
		}
		if err := s.containers.KeepEnv(id, 0); err != nil {
			return false, err
		}
		delete(s.apps, id)
		return true, nil
	}
	if err := s.containers.Install(ctx, s.containerBox(r, c.Settings), c.Settings); err != nil {
		return false, err
	}
	switch run := r.Account.State == "active" && !c.Stopped; {
	case run && (interrupted || status.State == "stopped"):
		err = s.containers.Start(ctx, c.UID, false)
	case !run && status.State != "stopped":
		err = s.containers.Stop(ctx, c.UID, s.endsAll(r))
	}
	if err != nil || !interrupted {
		return false, err
	}
	end := "interrupted"
	if c.Pending.Settled {
		end = "succeeded"
		c.Revision++
	}
	c.endPending(end, "")
	if err := s.saveContainer(c); err != nil {
		return false, err
	}
	return true, s.containers.KeepEnv(id, c.Settings.Env)
}

// settleNow is settleApp for one app outside the broker's start, with the
// site list. Until all of it is done the record stays as it was.
func (s *store) settleNow(ctx context.Context, items []record, r record, c containerRecord) error {
	removes := c.removes()
	if removes {
		// The domain first, as in removeContainer: with a config that is
		// refused the app stays where it is.
		if _, err := s.freeDomain(ctx, items, r, c); err != nil {
			return err
		}
		c = c.settled()
	}
	render, err := s.settleApp(ctx, r, c)
	if err == nil && render && !removes {
		err = s.applySites(ctx, items, c.AccountID)
	}
	if _, has := s.apps[c.AccountID]; err != nil && has {
		s.apps[c.AccountID] = c
		_ = s.containers.Save(c)
	}
	return err
}

func sortedApps(apps map[string]containerRecord) []string {
	ids := make([]string, 0, len(apps))
	for id := range apps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
