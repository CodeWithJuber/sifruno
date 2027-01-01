package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
)

// How many mailboxes, databases and domains a plan lets the customers of a
// website have (plans.Plan.Most). It is asked when one is added, so a change
// of the plan counts from the next addition on, and a website that has more
// keeps them. An admin's own session and an API token are not held to it, as
// with a plan's tools.

// planThing is one thing a plan can count, in the words a customer reads.
type planThing struct {
	many, one string
	most      func(plans.Counts) int
}

var (
	planMailboxes = planThing{"mailboxes", "mailbox", func(c plans.Counts) int { return c.Mailboxes }}
	planDatabases = planThing{"databases", "database", func(c plans.Counts) int { return c.Databases }}
	planDomains   = planThing{"extra domains", "extra domain", func(c plans.Counts) int { return c.Domains }}
)

func (t planThing) count(n int) string {
	if n == 1 {
		return "1 " + t.one
	}
	return fmt.Sprintf("%d %s", n, t.many)
}

// planRoom refuses one more of a thing to a customer or a reseller whose
// website has as many as its plan allows. has is asked only when the plan
// names a number. When the plan cannot be read the addition is refused, as a
// tool of an unread plan is.
func planRoom(ctx context.Context, o Options, account hostaccounts.Account, thing planThing, has func() (int, error)) error {
	if mayNameOthers(ctx) || o.Plans == nil || account.Plan == "" || account.Plan == "default" {
		return nil
	}
	saved, err := o.Plans.Read()
	if err != nil {
		log.Printf("plans: how many %s a website can have: %v", thing.many, err)
		return huma.Error503ServiceUnavailable(planToolUnknown)
	}
	plan, ok := plans.Named(saved.Plans, account.Plan)
	most := thing.most(plan.Most)
	if !ok || most == 0 {
		return nil
	}
	n, err := has()
	if err != nil || n < most {
		return err
	}
	return huma.Error409Conflict(fmt.Sprintf("This website's plan allows %s, and it has %d, so nothing was added. Remove one you do not need, or ask your host for a larger plan.", thing.count(most), n), errors.New("plan: no room for another "+thing.one))
}

// extraDomains counts the domains a website has beside its main one. A name
// with and without "www." is one domain, as it is for the web server.
func extraDomains(main string, aliases []string) int {
	names := map[string]bool{}
	for _, alias := range aliases {
		names[strings.TrimPrefix(alias, "www.")] = true
	}
	delete(names, strings.TrimPrefix(main, "www."))
	return len(names)
}

// oneByOne keeps a count and the addition made on it together: two additions
// to one website wait for each other. Mailboxes and domains need none, since
// a customer's changes of email run one at a time and a domain is added at
// the website's revision.
type oneByOne struct{ sites sync.Map }

func (o *oneByOne) hold(accountID string) (release func()) {
	lock, _ := o.sites.LoadOrStore(accountID, new(sync.Mutex))
	lock.(*sync.Mutex).Lock()
	return lock.(*sync.Mutex).Unlock
}
