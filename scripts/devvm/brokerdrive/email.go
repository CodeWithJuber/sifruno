package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"sifruno/internal/hostaccounts"
)

// emailOptions are the flags the email commands read.
type emailOptions struct {
	id, domain, mailbox    string
	version                string
	revision               uint64
	allowanceMB, quotaMB   uint32
	passwordFile, certFile string
	keyFiles, to           []string
	reply                  hostaccounts.AutomaticReply
	textFile, folder       string
	never, always          []string
	actor                  string
}

// emailService is the client's email surface.
type emailService interface {
	Email(ctx context.Context, id string) (hostaccounts.EmailDomain, error)
	EnableEmail(ctx context.Context, id string, in hostaccounts.EnableEmailInput, actor string) (hostaccounts.EmailDomain, error)
	SetEmailAllowance(ctx context.Context, id string, in hostaccounts.EmailAllowanceInput, actor string) (hostaccounts.EmailDomain, error)
	DisableEmail(ctx context.Context, id string, in hostaccounts.DisableEmailInput, actor string) (hostaccounts.EmailDomain, error)
	CreateMailbox(ctx context.Context, id string, in hostaccounts.CreateMailboxInput, actor string) (hostaccounts.EmailDomain, error)
	SetMailboxPassword(ctx context.Context, id string, in hostaccounts.MailboxPasswordInput, actor string) (hostaccounts.EmailDomain, error)
	SetMailboxQuota(ctx context.Context, id string, in hostaccounts.MailboxQuotaInput, actor string) (hostaccounts.EmailDomain, error)
	DeleteMailbox(ctx context.Context, id string, in hostaccounts.DeleteMailboxInput, actor string) (hostaccounts.EmailDomain, error)
	SetForwarder(ctx context.Context, id string, in hostaccounts.ForwarderInput, actor string) (hostaccounts.EmailDomain, error)
	DeleteForwarder(ctx context.Context, id string, in hostaccounts.DeleteForwarderInput, actor string) (hostaccounts.EmailDomain, error)
	SetCatchAll(ctx context.Context, id string, in hostaccounts.CatchAllInput, actor string) (hostaccounts.EmailDomain, error)
	MailboxSettings(ctx context.Context, id, name string) (hostaccounts.MailboxSettings, error)
	SetReply(ctx context.Context, id string, in hostaccounts.ReplyInput, actor string) (hostaccounts.MailboxSettings, error)
	SetSpam(ctx context.Context, id string, in hostaccounts.SpamInput, actor string) (hostaccounts.MailboxSettings, error)
}

var errNoEmail = errors.New("this client has no email surface")

// email runs one of the email commands, as the panel would, and names the
// address a forwarder was refused for or the websites whose forwarders are in
// its way.
func email(ctx context.Context, service hostaccounts.Service, command string, o emailOptions) (any, error) {
	result, err := emailCommand(ctx, service, command, o)
	var refused *hostaccounts.ForwardAddressError
	if errors.As(err, &refused) && refused.Address != "" {
		err = fmt.Errorf("%w (%s)", err, refused.Address)
	}
	var named *hostaccounts.ForwarderNamedError
	if errors.As(err, &named) && named.By != nil {
		err = fmt.Errorf("%w (%s)", err, strings.Join(named.By.Domains, ", "))
	}
	return result, err
}

func emailCommand(ctx context.Context, service hostaccounts.Service, command string, o emailOptions) (any, error) {
	if command == "mail-certificate-show" || command == "mail-certificate" {
		certificates, ok := service.(hostaccounts.MailCertificateService)
		if !ok {
			return nil, errNoEmail
		}
		if command == "mail-certificate-show" {
			return certificates.MailCertificate(ctx)
		}
		if len(o.keyFiles) != 1 {
			return nil, errors.New("mail-certificate needs --cert-file and one --key-file")
		}
		chain, err := os.ReadFile(o.certFile)
		if err != nil {
			return nil, err
		}
		key, err := os.ReadFile(o.keyFiles[0])
		if err != nil {
			return nil, err
		}
		return certificates.SetMailCertificate(ctx, hostaccounts.MailCertificateInput{CertPEM: string(chain), KeyPEM: string(key)}, o.actor)
	}
	mail, ok := service.(emailService)
	if !ok {
		return nil, errNoEmail
	}
	password := ""
	if o.passwordFile != "" {
		var err error
		if password, err = readSecret(o.passwordFile); err != nil {
			return nil, err
		}
	}
	// These are for the email as it is now, unless --email-version says what
	// it was when someone looked.
	if slices.Contains([]string{"mailbox-delete", "forwarder-change", "forwarder-delete", "catch-all"}, command) && o.version == "" {
		now, err := mail.Email(ctx, o.id)
		if err != nil {
			return nil, err
		}
		o.version = now.Version
	}
	if slices.Contains([]string{"mailbox-reply", "mailbox-spam"}, command) && o.version == "" {
		now, err := mail.MailboxSettings(ctx, o.id, o.mailbox)
		if err != nil {
			return nil, err
		}
		o.version = now.Version
	}
	switch command {
	case "email-show":
		return mail.Email(ctx, o.id)
	case "email-enable":
		return mail.EnableEmail(ctx, o.id, hostaccounts.EnableEmailInput{ExpectedRevision: o.revision, AllowanceMB: o.allowanceMB}, o.actor)
	case "email-allowance":
		return mail.SetEmailAllowance(ctx, o.id, hostaccounts.EmailAllowanceInput{ExpectedRevision: o.revision, AllowanceMB: o.allowanceMB}, o.actor)
	case "email-disable":
		return mail.DisableEmail(ctx, o.id, hostaccounts.DisableEmailInput{ExpectedRevision: o.revision, Domain: o.domain}, o.actor)
	case "mailbox-create":
		return mail.CreateMailbox(ctx, o.id, hostaccounts.CreateMailboxInput{ExpectedRevision: o.revision, Name: o.mailbox, Password: password, QuotaMB: o.quotaMB}, o.actor)
	case "mailbox-password":
		return mail.SetMailboxPassword(ctx, o.id, hostaccounts.MailboxPasswordInput{ExpectedRevision: o.revision, Name: o.mailbox, Password: password}, o.actor)
	case "mailbox-quota":
		return mail.SetMailboxQuota(ctx, o.id, hostaccounts.MailboxQuotaInput{ExpectedRevision: o.revision, Name: o.mailbox, QuotaMB: o.quotaMB}, o.actor)
	case "mailbox-delete":
		return mail.DeleteMailbox(ctx, o.id, hostaccounts.DeleteMailboxInput{ExpectedRevision: o.revision, ExpectedVersion: o.version, Name: o.mailbox}, o.actor)
	case "forwarder-create":
		return mail.SetForwarder(ctx, o.id, hostaccounts.ForwarderInput{ExpectedRevision: o.revision, Name: o.mailbox, New: true, To: o.to}, o.actor)
	case "forwarder-change":
		return mail.SetForwarder(ctx, o.id, hostaccounts.ForwarderInput{ExpectedRevision: o.revision, ExpectedVersion: o.version, Name: o.mailbox, To: o.to}, o.actor)
	case "forwarder-delete":
		return mail.DeleteForwarder(ctx, o.id, hostaccounts.DeleteForwarderInput{ExpectedRevision: o.revision, ExpectedVersion: o.version, Name: o.mailbox}, o.actor)
	case "catch-all":
		return mail.SetCatchAll(ctx, o.id, hostaccounts.CatchAllInput{ExpectedRevision: o.revision, ExpectedVersion: o.version, Name: o.mailbox}, o.actor)
	case "mailbox-settings":
		return mail.MailboxSettings(ctx, o.id, o.mailbox)
	case "mailbox-reply":
		if o.textFile != "" {
			text, err := os.ReadFile(o.textFile)
			if err != nil {
				return nil, err
			}
			o.reply.Text = string(text)
		}
		return mail.SetReply(ctx, o.id, hostaccounts.ReplyInput{ExpectedRevision: o.revision, ExpectedVersion: o.version, Name: o.mailbox, On: o.reply.On,
			Subject: o.reply.Subject, Text: o.reply.Text, FirstDay: o.reply.FirstDay, LastDay: o.reply.LastDay}, o.actor)
	case "mailbox-spam":
		return mail.SetSpam(ctx, o.id, hostaccounts.SpamInput{ExpectedRevision: o.revision, ExpectedVersion: o.version, Name: o.mailbox, Folder: o.folder,
			Never: append([]string{}, o.never...), Always: append([]string{}, o.always...)}, o.actor)
	}
	return nil, errors.New("not an email command: " + command)
}
