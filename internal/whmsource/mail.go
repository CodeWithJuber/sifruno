package whmsource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"sifruno/internal/cpsource"
	"sifruno/internal/hostaccounts"
)

const (
	// mailTimeout bounds what WHM is asked for whether mailboxes can come
	// along, and forwardsTimeout the five questions about forwarders, which a
	// look does without when they take longer.
	mailTimeout     = 90 * time.Second
	forwardsTimeout = 30 * time.Second
)

// MailAnswers fetches what a look at the mailboxes of domain asks of cPanel, or
// with look false what bringing them does, for the broker, which reads each
// answer with the parsers it uses over SSH (internal/cpsource). domain may be
// any of an account's, and the account is the one WHM names.
//
// The functions, all of which only list, and what they take:
// WHM API 1 domainuserdata: https://api.docs.cpanel.net/openapi/whm/operation/domainuserdata/
// UAPI Email, through uapi_cpanel: https://api.docs.cpanel.net/specifications/cpanel.openapi/
// (both read 2026-12-26, version 11.140): list_pops_with_disk without
// parameters, the others with domain, list_default_address with user too.
//
// The answers hold other people's addresses. No error has a part of one, and
// WHM's own reason in it (Output) goes without the addresses in it.
func (c *Client) MailAnswers(ctx context.Context, domain string, look bool) (*hostaccounts.CPanelAnswers, error) {
	if !cpsource.ValidDomain(domain) {
		return nil, hostaccounts.ErrInvalid
	}
	work, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	var failed *hostaccounts.MigrationError
	site, err := c.call(work, "domainuserdata", url.Values{"domain": {domain}})
	if errors.As(err, &failed) && failed.Step == "whm_failed" {
		// WHM does not have the domain. The broker says so, as over SSH, where
		// it reads the same metadata. DomainReason has WHM's own words.
		var said siteAnswer
		said.Metadata.Reason = failed.Output
		site, err = json.Marshal(said)
	}
	if err == nil {
		site, err = passedOn(site, "domainuserdata")
	}
	if err != nil {
		return nil, unquoted(err)
	}
	answers := &hostaccounts.CPanelAnswers{Site: site}
	user, _, err := cpsource.ParseOwnerOf(site, domain)
	if err != nil {
		// There is nobody to ask about. The broker says what is wrong.
		return answers, nil
	}
	email := func(ctx context.Context, function string, params url.Values) (json.RawMessage, error) {
		raw, err := c.uapi(ctx, user, "Email", function, params)
		if err == nil {
			raw, err = passedOn(raw, "Email::"+function)
		}
		return raw, unquoted(err)
	}
	if answers.Mailboxes, err = email(work, "list_pops_with_disk", nil); err != nil {
		return nil, err
	}
	if !look {
		return answers, nil
	}
	work, cancel = context.WithTimeout(ctx, forwardsTimeout)
	defer cancel()
	for _, part := range []struct {
		to       *json.RawMessage
		function string
		params   url.Values
	}{
		{&answers.Forwarders, "list_forwarders", nil},
		{&answers.DefaultAddress, "list_default_address", url.Values{"user": {user}}},
		{&answers.DomainForwarder, "list_domain_forwarders", nil},
		{&answers.Autoresponders, "list_auto_responders", nil},
		{&answers.MailingLists, "list_lists", nil},
	} {
		if part.params == nil {
			part.params = url.Values{}
		}
		part.params.Set("domain", domain)
		// One that fails is left out, and the broker calls that part unread.
		// Once WHM cannot be reached it is not asked again.
		if *part.to, err = email(work, part.function, part.params); errors.As(err, &failed) && failed.Step == "whm_unreachable" {
			break
		}
	}
	return answers, nil
}

// passedOn is an answer as the request to the broker holds it: that takes no
// bytes that are not UTF-8, and writes <, > and & with six characters.
func passedOn(raw []byte, function string) (json.RawMessage, error) {
	out, err := json.Marshal(json.RawMessage(bytes.ToValidUTF8(raw, []byte("\uFFFD"))))
	if err != nil || len(out) > cpsource.MaxOutput {
		return nil, &hostaccounts.MigrationError{Step: "whm_output", Detail: "WHM's answer to " + function + " was larger than the panel reads."}
	}
	return out, nil
}

// siteAnswer is a domainuserdata without a domain, in WHM API 1's own form.
type siteAnswer struct {
	Metadata struct {
		Result int    `json:"result"`
		Reason string `json:"reason"`
	} `json:"metadata"`
}

// DomainReason is why WHM named no account for the domain, in its own words,
// for Technical details: something else than a missing domain can be the cause.
func DomainReason(site []byte) string {
	var said siteAnswer
	if json.Unmarshal(site, &said) != nil || said.Metadata.Result != 0 {
		return ""
	}
	return withoutAddresses(clean(said.Metadata.Reason, maxReasonText))
}

// withoutAddresses takes the words with an @ out of a reason that clean kept,
// and the last one of a reason that was cut, which can be half an address.
func withoutAddresses(reason string) string {
	words := strings.Fields(reason)
	if len(reason) >= maxReasonText {
		words = words[:len(words)-1]
	}
	for i, word := range words {
		if strings.Contains(word, "@") {
			words[i] = "(an address)"
		}
	}
	return strings.Join(words, " ")
}

// unquoted drops from an error what WHM sent in place of an answer, and the
// addresses in its reason.
func unquoted(err error) error {
	var failed *hostaccounts.MigrationError
	if !errors.As(err, &failed) || failed.Output == "" {
		return err
	}
	out := &hostaccounts.MigrationError{Step: failed.Step, Detail: failed.Detail}
	if failed.Step != "whm_output" {
		out.Output = withoutAddresses(failed.Output)
	}
	return out
}
