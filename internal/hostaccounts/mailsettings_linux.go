package hostaccounts

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"time"
)

// A mailbox's automatic reply and spam handling in Stalwart 1.4.0: its
// VacationResponse, its two lists of senders, and one mail rule. All four
// are parts of one Sieve script that Stalwart writes and runs. A call names
// the mailbox's account, and what it changes is written in one step.
const (
	vacationObject      = "VacationResponse"
	ruleObject          = "x:MailRule"
	safeSenderObject    = "x:SafeSender"
	blockedSenderObject = "x:BlockedSender"

	// inboxRule names the rule that leaves mail that looks like spam in the
	// inbox. Any other rule was not made here and stays as it is.
	inboxRule = "Sifruno: spam goes to the inbox"
	// spamPercent is where Stalwart calls a message spam and puts it in
	// Junk: its filter's score, out of a hundred.
	spamPercent = 50

	// exchangePath is where Exchange's web services are while they are on.
	exchangePath = "/EWS/Exchange.asmx"
)

// settingsCredentials is the one place where the second key is read: root's
// file, made by the installer, for a service account of its own that may
// act for any mailbox, in these settings and in nothing else.
// ErrMailSettingsOff when it is not there. No other operation uses this key
// and these use no other, so a refusal is never tried again with the
// broker's first key, nor one of that key's with this one.
func (p *stalwartJMAP) settingsCredentials() (string, *tls.Config, error) {
	return p.keyFile("settings.key", ErrMailSettingsOff)
}

// exchangeOff is nil when Stalwart answers 404 where Exchange's web services
// would be, as it does only while Exchange is off. With Exchange on, the
// second key could read and send mail as any mailbox, whatever its role
// says. The installer writes it off and looks at each run; this looks before
// each use, for what was changed in between. The key is not sent with it.
func (p *stalwartJMAP) exchangeOff(ctx context.Context, tlsConfig *tls.Config) error {
	status, _, err := p.send(ctx, tlsConfig, exchangePath, "", "text/xml", nil)
	switch {
	case err != nil || status == 429 || status >= 500:
		// Nothing was said of Exchange, so the key is not used either.
		return ErrUnavailable
	case status != 404:
		return ErrExchangeOn
	}
	return nil
}

// settings sends the method calls with the second key, once it is sure that
// Exchange is off. When Stalwart does not know that key, or does not let it
// do this, it is ErrMailSettingsOff too. After either of the two nothing was
// changed, and the installer's next run makes it good.
func (p *stalwartJMAP) settings(ctx context.Context, calls ...jmapCall) ([]json.RawMessage, error) {
	key, tlsConfig, err := p.settingsCredentials()
	if err != nil {
		return nil, err
	}
	if err = p.exchangeOff(ctx, tlsConfig); err != nil {
		return nil, err
	}
	status, raw, err := p.post(ctx, tlsConfig, "Bearer "+key, calls)
	switch {
	case err != nil:
		return nil, err
	case status == 401 || status == 403:
		return nil, ErrMailSettingsOff
	case status != 200:
		return nil, ErrUnavailable
	}
	answers, err := jmapAnswers(raw, calls)
	if err == errStalwartForbidden {
		err = ErrMailSettingsOff
	}
	return answers, err
}

// jmapMailRule is the part of a mail rule this client asks for.
type jmapMailRule struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsEnabled  bool   `json:"isEnabled"`
	Conditions struct {
		All map[string]struct {
			Type    string  `json:"@type"`
			Percent float64 `json:"percent"`
		} `json:"matchAll"`
	} `json:"conditions"`
	Actions struct {
		AddKeywords map[string]bool `json:"addKeywords"`
	} `json:"actions"`
}

// works is whether the rule does what inboxRule says: someone may have
// changed it.
func (r jmapMailRule) works() bool {
	c, one := r.Conditions.All["0"]
	return r.IsEnabled && len(r.Conditions.All) == 1 && one && c.Type == "SpamScore" && c.Percent == spamPercent && r.Actions.AddKeywords["$notjunk"]
}

// settingsList takes the objects out of a /get's answer, which must be for
// this mailbox.
func settingsList[T any](answer json.RawMessage, accountID string) ([]T, error) {
	var out struct {
		AccountID string `json:"accountId"`
		List      []T    `json:"list"`
	}
	if json.Unmarshal(answer, &out) != nil || out.AccountID != accountID || out.List == nil {
		return nil, ErrUnavailable
	}
	return out.List, nil
}

// stalwartVacation is a reply's answer as a stalwartReply. Stalwart has one
// for every mailbox, off when none was ever set.
func stalwartVacation(answer json.RawMessage, accountID string) (stalwartReply, error) {
	list, err := settingsList[struct {
		ID      string     `json:"id"`
		On      *bool      `json:"isEnabled"`
		From    *time.Time `json:"fromDate"`
		To      *time.Time `json:"toDate"`
		Subject string     `json:"subject"`
		Text    string     `json:"textBody"`
	}](answer, accountID)
	if err != nil || len(list) != 1 || list[0].ID != "singleton" || list[0].On == nil {
		return stalwartReply{}, ErrUnavailable
	}
	v := list[0]
	out := stalwartReply{On: *v.On, Subject: typedSubject(v.Subject), Text: v.Text}
	if v.From != nil {
		out.From = v.From.UTC()
	}
	if v.To != nil {
		out.To = v.To.UTC()
	}
	return out, nil
}

// MailSettings reads what the mailbox does by itself, in one request.
func (p *stalwartJMAP) MailSettings(ctx context.Context, accountID string) (stalwartSettings, error) {
	all := map[string]any{"accountId": accountID, "ids": nil}
	answers, err := p.settings(ctx,
		jmapCall{vacationObject + "/get", map[string]any{"accountId": accountID, "ids": []string{"singleton"}}},
		jmapCall{ruleObject + "/get", all}, jmapCall{safeSenderObject + "/get", all}, jmapCall{blockedSenderObject + "/get", all})
	if err != nil {
		return stalwartSettings{}, err
	}
	var out stalwartSettings
	if out.Reply, err = stalwartVacation(answers[0], accountID); err != nil {
		return stalwartSettings{}, err
	}
	rules, err := settingsList[jmapMailRule](answers[1], accountID)
	if err != nil {
		return stalwartSettings{}, err
	}
	for _, r := range rules {
		if !stalwartID.MatchString(r.ID) {
			return stalwartSettings{}, ErrUnavailable
		}
		if r.Name != inboxRule {
			out.OtherRules++
			continue
		}
		out.InboxRules = append(out.InboxRules, r.ID)
		out.Inbox = out.Inbox || r.works()
	}
	if out.Never, err = stalwartSenders(answers[2], accountID); err != nil {
		return stalwartSettings{}, err
	}
	if out.Always, err = stalwartSenders(answers[3], accountID); err != nil {
		return stalwartSettings{}, err
	}
	return out, nil
}

// stalwartSenders is one of the two lists: the id of each sender in it.
func stalwartSenders(answer json.RawMessage, accountID string) (map[string]string, error) {
	list, err := settingsList[struct {
		ID      string `json:"id"`
		Address string `json:"address"`
	}](answer, accountID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(list))
	for _, s := range list {
		if !stalwartID.MatchString(s.ID) || s.Address == "" {
			return nil, ErrUnavailable
		}
		out[s.Address] = s.ID
	}
	return out, nil
}

// Replies reads the automatic replies of many mailboxes, by account id.
func (p *stalwartJMAP) Replies(ctx context.Context, accountIDs []string) (map[string]stalwartReply, error) {
	out := make(map[string]stalwartReply, len(accountIDs))
	for page := range slices.Chunk(accountIDs, stalwartCalls) {
		calls := make([]jmapCall, len(page))
		for i, id := range page {
			calls[i] = jmapCall{vacationObject + "/get", map[string]any{"accountId": id, "ids": []string{"singleton"}, "properties": []string{"id", "isEnabled", "fromDate", "toDate"}}}
		}
		answers, err := p.settings(ctx, calls...)
		if err != nil {
			return nil, err
		}
		for i, id := range page {
			if out[id], err = stalwartVacation(answers[i], id); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// SetReply turns the reply on with all it says, or off and no more. The
// text goes in as JSON strings; Stalwart makes the message of them.
func (p *stalwartJMAP) SetReply(ctx context.Context, accountID string, reply stalwartReply) error {
	patch := map[string]any{"isEnabled": reply.On}
	if reply.On {
		moment := func(t time.Time) any {
			if t.IsZero() {
				return nil
			}
			return t.UTC().Format(time.RFC3339)
		}
		patch = map[string]any{"isEnabled": true, "subject": headSubject(reply.Subject), "textBody": reply.Text, "htmlBody": nil,
			"fromDate": moment(reply.From), "toDate": moment(reply.To)}
	}
	return p.changeSettings(ctx, accountID, vacationObject, map[string]any{"update": map[string]any{"singleton": patch}}, func(out jmapSet) bool {
		_, done := out.Updated["singleton"]
		return done
	})
}

// SetSpam makes the change, each object's in one step. A sender that
// changes lists is for a moment on none or on both, which is his state
// before or after it. What a failure leaves is read by the next read, and
// the same change asked again makes the rest.
func (p *stalwartJMAP) SetSpam(ctx context.Context, accountID string, change spamChange) error {
	rule := map[string]any{"name": inboxRule, "isEnabled": true,
		"conditions": map[string]any{"matchAll": map[string]any{"0": map[string]any{"@type": "SpamScore", "percent": spamPercent}}},
		"actions":    map[string]any{"addKeywords": map[string]bool{"$notjunk": true}}}
	senders := func(addresses []string) (out []any) {
		for _, address := range addresses {
			out = append(out, map[string]string{"address": address})
		}
		return out
	}
	var rules []any
	if change.Inbox {
		rules = []any{rule}
	}
	changed := false
	for _, part := range []struct {
		object string
		remove []string
		add    []any
	}{
		{safeSenderObject, change.RemoveNever, senders(change.AddNever)},
		{blockedSenderObject, change.RemoveAlways, senders(change.AddAlways)},
		{ruleObject, change.RemoveRules, rules},
	} {
		if len(part.remove)+len(part.add) == 0 {
			continue
		}
		create := map[string]any{}
		for i, value := range part.add {
			create["n"+strconv.Itoa(i)] = value
		}
		err := p.changeSettings(ctx, accountID, part.object, map[string]any{"destroy": part.remove, "create": create}, func(out jmapSet) bool {
			for key := range maps.Keys(create) {
				if !stalwartID.MatchString(out.Created[key].ID) {
					return false
				}
			}
			return len(out.Destroyed) == len(part.remove) && !slices.ContainsFunc(part.remove, func(id string) bool { return !slices.Contains(out.Destroyed, id) })
		})
		if err != nil && changed {
			// The part before it was made: no longer a refusal that changed
			// nothing.
			return ErrUnavailable
		}
		if err != nil {
			return err
		}
		changed = true
	}
	return nil
}

// changeSettings runs one /set on the mailbox's settings; done is whether
// its answer names everything asked. Stalwart writes them all at once, and
// when another change came between, refuses each of them as "forbidden":
// that is ErrEmailStale, and nothing was changed. Any other refusal, or an
// answer that leaves something out, is ErrUnavailable.
func (p *stalwartJMAP) changeSettings(ctx context.Context, accountID, object string, args map[string]any, done func(jmapSet) bool) error {
	args["accountId"] = accountID
	answers, err := p.settings(ctx, jmapCall{object + "/set", args})
	if err != nil {
		return err
	}
	var out struct {
		AccountID string `json:"accountId"`
		jmapSet
	}
	if json.Unmarshal(answers[0], &out) != nil || out.AccountID != accountID {
		return ErrUnavailable
	}
	refused, stale := 0, 0
	for _, list := range []map[string]jmapRefusal{out.NotCreated, out.NotUpdated, out.NotDestroyed} {
		for _, why := range list {
			refused++
			if why.Type == "forbidden" {
				stale++
			}
		}
	}
	switch made := len(out.Created) + len(out.Updated) + len(out.Destroyed); {
	case refused > 0 && stale == refused && made == 0:
		return ErrEmailStale
	case refused > 0 || !done(out.jmapSet):
		return ErrUnavailable
	}
	return nil
}
