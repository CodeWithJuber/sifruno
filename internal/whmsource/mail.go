package whmsource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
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
// The answers hold other people's addresses. No error has a part of one.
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
		// it reads the same metadata.
		site, err = []byte(`{"metadata":{"result":0}}`), nil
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

// unquoted drops from an error what WHM sent in place of an answer.
func unquoted(err error) error {
	var failed *hostaccounts.MigrationError
	if errors.As(err, &failed) && failed.Step == "whm_output" {
		return &hostaccounts.MigrationError{Step: failed.Step, Detail: failed.Detail}
	}
	return err
}
