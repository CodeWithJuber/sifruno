package hostaccounts

import (
	"fmt"
	"io"
)

// Moving an account's mailboxes from the cPanel server its website came
// from: they are made here with the passwords people already have.

// copyKey is an app password that adds old mail to one mailbox, and nothing
// else: its id, and the secret, which is a credential. It is made while the
// mailbox still has a password the broker knows, since only the mailbox
// itself can make one.
type copyKey struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

// Format keeps the secret out of every fmt verb.
func (copyKey) Format(f fmt.State, _ rune) { io.WriteString(f, "(a copy key)") }
