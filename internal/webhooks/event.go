package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The events. A program that reads them may depend on these words, so one
// that is here stays.
const (
	WebsiteCreated     = "website.created"
	WebsiteSuspended   = "website.suspended"
	WebsiteResumed     = "website.resumed"
	WebsiteDeleted     = "website.deleted"
	WebsitePlanChanged = "website.plan_changed"
	CustomerCreated    = "customer.created"
	CustomerTurnedOff  = "customer.turned_off"
	CustomerTurnedOn   = "customer.turned_on"
	CustomerRemoved    = "customer.removed"
	BackupFailed       = "backup.failed"
	RestoreFinished    = "restore.finished"
	RestoreFailed      = "restore.failed"

	// testEvent is what Send a test sends; it cannot be ticked.
	testEvent = "webhook.test"
)

// Events are those an admin can tick, in the order the page shows them.
var Events = []string{
	WebsiteCreated, WebsiteSuspended, WebsiteResumed, WebsiteDeleted, WebsitePlanChanged,
	CustomerCreated, CustomerTurnedOff, CustomerTurnedOn, CustomerRemoved,
	BackupFailed, RestoreFinished, RestoreFailed,
}

// Who did it. A customer is also a reseller, and a person a customer lets in.
const (
	ByAdmin     = "admin"
	ByCustomer  = "customer"
	ByAPIToken  = "api_token"
	ByAutomatic = "automatic"
)

// Website names a website as the panel's own API does.
type Website struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
}

// Data is all a message can hold. There is no field for a password, a link,
// an email address, a file path, an IP address or a server's own words, and
// none may be added.
type Data struct {
	Website *Website `json:"website,omitempty"`
	// Customers are the user names of the customers who have the website.
	// Customer is the one a customer event is about.
	Customers []string `json:"customers,omitempty"`
	Customer  string   `json:"customer,omitempty"`
	// Kind says how a website was made: wordpress, php, app, copy (a test
	// copy), moved (from another server) or account (a hosting account, by
	// the older route or the WHM API).
	Kind string `json:"kind,omitempty"`
	// Plan is the name of a website's new plan.
	Plan string `json:"plan,omitempty"`
	// Restored says what came back: both, files, database or item (one file
	// or folder).
	Restored string `json:"restored,omitempty"`
	By       string `json:"by,omitempty"`
	Test     bool   `json:"test,omitempty"`
}

// Event is one thing that happened.
type Event struct {
	Type string
	Data Data
}

// subject is what the event is about, for the page's list.
func (e Event) subject() string {
	if e.Data.Website != nil {
		return e.Data.Website.Domain
	}
	return e.Data.Customer
}

// message is the body of a request.
type message struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Data      Data   `json:"data"`
}

func (e Event) body(at time.Time) []byte {
	// Strings and bools only: this cannot fail.
	raw, _ := json.Marshal(message{Type: e.Type, Timestamp: at.UTC().Format(time.RFC3339), Data: e.Data})
	return raw
}

// sign is the specification's signature of a message: "v1," and the base64
// HMAC-SHA256 of "id.timestamp.body" with the secret's bytes.
func sign(secret, id string, at int64, body []byte) (string, error) {
	key, err := secretKey(secret)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + strconv.FormatInt(at, 10) + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// header is a message's headers at the time of one try. The id is the same at
// every try; the timestamp is the try's, as the specification says, so that a
// program can refuse an old message that someone sends again.
func header(e Endpoint, id string, now time.Time, body []byte) (http.Header, error) {
	signatures := []string{}
	for _, secret := range e.secrets(now) {
		s, err := sign(secret, id, now.Unix(), body)
		if err != nil {
			return nil, err
		}
		signatures = append(signatures, s)
	}
	h := http.Header{}
	h.Set("User-Agent", "Sifruno-webhooks")
	h.Set("webhook-id", id)
	h.Set("webhook-timestamp", strconv.FormatInt(now.Unix(), 10))
	h.Set("webhook-signature", strings.Join(signatures, " "))
	return h, nil
}
