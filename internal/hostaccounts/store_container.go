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
	Stop(ctx context.Context, uid int) error
	Uninstall(ctx context.Context, uid int) error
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
// and the web server's config all follow from it, so whatever a stopped
// broker left half done, the next start makes the server match the record.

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
		return ErrRecovery
	}
	s.apps[c.AccountID] = c
	return nil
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
	system := s.containers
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
	if c.Pending != nil {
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
// account busy until endInstall.
func (s *store) beginContainer(ctx context.Context, id, action string, revision uint64, actor, reason string) (record, containerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	none := func(err error) (record, containerRecord, error) { return record{}, containerRecord{}, err }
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
	case has && c.Pending != nil && !s.installing[id]:
		// A change that could not be put on the disk or to an end; the
		// broker's next start ends it.
		return none(ErrRecovery)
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
	if !has {
		name, err := randomID()
		if err != nil {
			return none(err)
		}
		c = containerRecord{Version: 1, AccountID: id, UID: r.Account.UID, Name: name, CreatedAt: time.Now().UTC(), Events: []containerEvent{}}
	}
	c.Pending = &containerPending{Action: action, Actor: actor, Reason: reason, At: time.Now().UTC()}
	if err := s.saveContainer(c); err != nil {
		return none(err)
	}
	if s.installing == nil {
		s.installing = map[string]bool{}
	}
	s.installing[id] = true
	return r, c, nil
}

func (s *store) SetContainer(ctx context.Context, id string, in ContainerInput, actor string) (Container, error) {
	if snapshotReentry(ctx, s) {
		return Container{}, ErrConflict
	}
	if ctx == nil || !validContainerInput(in) {
		return Container{}, ErrInvalid
	}
	r, c, err := s.beginContainer(ctx, id, "set", in.ExpectedRevision, actor, in.Reason)
	if err != nil {
		return Container{}, err
	}
	defer s.endInstall(id)
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), ContainerTime)
	defer cancel()
	next := containerSettings{Image: in.Image, Port: in.Port, Command: slices.Clone(in.Command), Env: c.Settings.Env + 1}
	if err := s.nextEnv(c, in.Env, &next); err != nil {
		return Container{}, s.putBack(work, r, c, err, false)
	}
	if err := s.bringIn(work, r, c, next); err != nil {
		return Container{}, err
	}
	return s.Container(work, id)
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
		return err
	}
	if next.ImageID, err = s.containers.Pull(ctx, box, next.Image); err != nil {
		return s.putBack(ctx, r, c, err, false)
	}
	if c.Pending.Action == "newest" && next.ImageID == c.Settings.ImageID {
		// It is the newest already. One that runs is not disturbed; one that
		// does not may have lost its image, which is there again now.
		if status, err := s.containers.Status(ctx, box.UID, next.Port); err == nil && status.State == "running" {
			return s.endContainer(c, "succeeded")
		}
	}
	err = s.containers.Install(ctx, box, next)
	if err == nil {
		// The old app ends first: neither its last lines nor systemd's count
		// of how often it ended are the new one's.
		err = s.containers.Stop(ctx, box.UID)
	}
	since := time.Now()
	if err == nil {
		err = s.containers.Start(ctx, box.UID, true)
	}
	if err == nil {
		err = s.containers.Listens(ctx, box.UID, next.Port, since, containerListenTime)
	}
	if err != nil {
		return s.putBack(ctx, r, c, err, true)
	}
	if err := s.takeDomain(ctx, r, &c, next); err != nil {
		if errors.Is(err, ErrRecovery) {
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
// gives the app the website's domain. On an error but ErrRecovery c is as it
// was before.
func (s *store) takeDomain(ctx context.Context, r record, c *containerRecord, next containerSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.mutationReady(ctx)
	if err != nil {
		return err
	}
	before := *c
	first := c.Settings.Image == ""
	pending := *c.Pending
	pending.Next, pending.Settled = nil, true
	c.Settings, c.Stopped, c.Pending = next, false, &pending
	if err := s.saveContainer(*c); err != nil {
		return err
	}
	if first {
		switch err := s.applySites(ctx, items, r.Account.ID); {
		case errors.Is(err, ErrWebRejected):
			*c = before
			if err := s.saveContainer(*c); err != nil {
				return err
			}
			return &ContainerError{Step: StepWeb}
		case err != nil:
			// The config may be half written: the next start of the broker
			// writes it again, with the app.
			logRecovery("container", r, "site list", err)
			return ErrRecovery
		}
	}
	c.Revision++
	c.endPending("succeeded", "")
	return s.saveContainer(*c)
}

func (s *store) endContainer(c containerRecord, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.endPending(status, "")
	return s.saveContainer(c)
}

// putBack ends a change that failed for cause: the app runs again as the
// record in force says, or, where there was none yet, everything goes. The
// answer is cause. ended says whether the old app was ended for the new one;
// one that was not runs on undisturbed.
func (s *store) putBack(ctx context.Context, r record, c containerRecord, cause error, ended bool) error {
	var failed *ContainerError
	step := ""
	if errors.As(cause, &failed) {
		step = failed.Step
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
			err = s.containers.Stop(ctx, box.UID)
		}
		if err == nil && !c.Stopped {
			err = s.containers.Start(ctx, box.UID, true)
		}
	}
	if err != nil {
		// It is as it was before the change, and does not start: its page
		// shows that, and systemd goes on trying.
		logCleanup(r.Account.ID, "start the app again as it was", err)
	}
	if s.containers.KeepEnv(c.AccountID, c.Settings.Env) != nil || s.containers.KeepImage(ctx, box, c.Settings.ImageID) != nil {
		logCleanup(r.Account.ID, "remove the image or environment that did not work", ErrUnavailable)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c.endPending("failed", step)
	if err := s.saveContainer(c); err != nil {
		return err
	}
	return cause
}

// dropContainer removes everything an app left but app-data, its record last.
func (s *store) dropContainer(ctx context.Context, r record, id string) error {
	if err := s.containers.Uninstall(ctx, r.Account.UID); err != nil {
		logRecovery("container", r, "remove the units", err)
		return ErrRecovery
	}
	if err := s.containers.Clear(ctx, s.containerBox(r, containerSettings{})); err != nil {
		logCleanup(id, "remove the image from "+containerFolder, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.containers.KeepEnv(id, 0) != nil {
		return ErrRecovery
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
	r, c, err := s.beginContainer(ctx, id, in.Action, in.ExpectedRevision, actor, in.Reason)
	if err != nil {
		return Container{}, err
	}
	defer s.endInstall(id)
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), ContainerTime)
	defer cancel()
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
	return s.Container(work, id)
}

// switchContainer starts or stops the app. The record is changed first: after
// a crash the next start of the broker does what it says.
func (s *store) switchContainer(ctx context.Context, r record, c containerRecord, on bool) error {
	before := c.Stopped
	pending := *c.Pending
	pending.Settled = true
	c.Stopped, c.Pending = !on, &pending
	s.mu.Lock()
	err := s.saveContainer(c)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if on {
		if err = s.containers.Install(ctx, s.containerBox(r, c.Settings), c.Settings); err == nil {
			err = s.containers.Start(ctx, r.Account.UID, true)
		}
	} else {
		err = s.containers.Stop(ctx, r.Account.UID)
	}
	if err != nil {
		c.Stopped = before
		if on && s.containers.Stop(ctx, r.Account.UID) != nil {
			logCleanup(r.Account.ID, "stop the app that did not start", ErrUnavailable)
		}
		var failed *ContainerError
		step := ""
		if errors.As(err, &failed) {
			step = failed.Step
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		c.endPending("failed", step)
		if s.saveContainer(c) != nil {
			return ErrRecovery
		}
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c.Revision++
	c.endPending("succeeded", "")
	return s.saveContainer(c)
}

// removeContainer gives the domain back to public_html, then removes the app.
// app-data stays: it is the website's.
func (s *store) removeContainer(ctx context.Context, r record, c containerRecord) error {
	s.mu.Lock()
	items, err := s.mutationReady(ctx)
	if err == nil {
		// c.Pending says "remove", so the site list has public_html again.
		err = s.applySites(ctx, items, r.Account.ID)
	}
	if err != nil {
		defer s.mu.Unlock()
		if !errors.Is(err, ErrWebRejected) && !errors.Is(err, errHoldsEveryChange) {
			logRecovery("container", r, "site list without the app", err)
			return ErrRecovery
		}
		c.endPending("failed", StepWeb)
		if s.saveContainer(c) != nil {
			return ErrRecovery
		}
		if errors.Is(err, ErrWebRejected) {
			return &ContainerError{Step: StepWeb}
		}
		return err
	}
	s.mu.Unlock()
	return s.dropContainer(ctx, r, c.AccountID)
}

// ---- What the account's own changes do to its app ------------------------------
//
// Each is called with s.mu held, by an operation that has begun.

// stopApp ends the app before the account's processes are ended: systemd
// would start it again at once.
func (s *store) stopApp(ctx context.Context, r record) error {
	if _, has := s.apps[r.Account.ID]; !has {
		return nil
	}
	return s.containers.Stop(context.WithoutCancel(ctx), r.Account.UID)
}

// deleteUser removes the account's user and home (nativeSystem.Delete), and
// its app with them. When nothing was removed the app runs again.
func (s *store) deleteUser(ctx context.Context, r *record) error {
	if s.stopApp(ctx, *r) != nil {
		s.resumeApp(ctx, *r)
		return errNothingRemoved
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
	if !has || c.Stopped || c.Settings.Image == "" || r.Account.State != "active" {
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

// sites is webSites with the apps that have a website's domain now.
func (s *store) sites(items []record, except string, access map[string]siteAccess) []olsweb.Site {
	sites := webSites(items, except, access)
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

// limitApp writes the account's new limits to its app, which runs on.
func (s *store) limitApp(ctx context.Context, r record) {
	c, has := s.apps[r.Account.ID]
	if !has || c.Settings.Image == "" {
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
	if s.containers.Uninstall(context.WithoutCancel(ctx), r.Account.UID) != nil || s.containers.KeepEnv(r.Account.ID, 0) != nil {
		logCleanup(r.Account.ID, "remove the units and the file of the app", ErrUnavailable)
	}
}

// ---- At the start of the broker ---------------------------------------------------

// finishContainersAtStart ends what a stopped broker left half done, and
// makes units and record agree. An app that runs and whose units are right is
// not touched. The error says that something is left to do.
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
	var failed error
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
		interrupted := c.Pending != nil
		if interrupted && (c.Pending.Action == "remove" || c.Settings.Image == "") {
			// Its domain is public_html's in every render from here on.
			if e := s.containers.Uninstall(ctx, c.UID); e != nil {
				held[c.UID] = true
				failed = errors.Join(failed, e)
				continue
			}
			failed = errors.Join(failed, s.containers.Clear(ctx, s.containerBox(r, c.Settings)), s.containers.KeepEnv(id, 0))
			delete(s.apps, id)
			render = true
			continue
		}
		held[c.UID] = true
		box := s.containerBox(r, c.Settings)
		if e := s.containers.Install(ctx, box, c.Settings); e != nil {
			failed = errors.Join(failed, e)
			continue
		}
		run := r.Account.State == "active" && !c.Stopped
		status, e := s.containers.Status(ctx, c.UID, c.Settings.Port)
		switch {
		case e != nil:
			failed = errors.Join(failed, e)
		case run && (interrupted || status.State == "stopped"):
			failed = errors.Join(failed, s.containers.Start(ctx, c.UID, false))
		case !run && status.State != "stopped":
			failed = errors.Join(failed, s.containers.Stop(ctx, c.UID))
		}
		if interrupted {
			end := "interrupted"
			if c.Pending.Settled {
				end = "succeeded"
				c.Revision++
			}
			c.endPending(end, "")
			failed = errors.Join(failed, s.saveContainer(c), s.containers.KeepEnv(id, c.Settings.Env))
			render = true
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

func sortedApps(apps map[string]containerRecord) []string {
	ids := make([]string, 0, len(apps))
	for id := range apps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
