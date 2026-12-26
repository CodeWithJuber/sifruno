package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// panelctl admin reset gets an admin back in who lost the password or the
// authenticator app. It runs on the server, as root or the panel's own user:
// it reads the access key from the panel's private folder and asks the
// running panel, which holds the admins in memory, to make the reset. The
// link is printed once and written nowhere.
func runAdmin(args []string, state, base string, out, errs io.Writer) error {
	const use = "usage: panelctl --state DIR admin reset --username NAME"
	if len(args) == 0 || args[0] != "reset" {
		return errors.New(use)
	}
	f := flag.NewFlagSet("admin reset", flag.ContinueOnError)
	f.SetOutput(errs)
	username := f.String("username", "", "The admin's username")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	name := *username
	if f.NArg() != 0 || name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\?#%`) {
		return errors.New(use)
	}
	client, err := newSiteClient(base)
	if err != nil {
		return err
	}
	key, err := readOperatorKey(state)
	if err != nil {
		return fmt.Errorf("%w. Run this as root on the server, with --state naming the panel's state folder (/var/lib/sifpanel/state where the installer put it)", err)
	}
	if err = client.login(key); err != nil {
		return fmt.Errorf("%w. Check that the panel is running and answers at %s", err, client.base)
	}
	// The session made for this one request ends with it.
	defer func() { _, _ = client.request(http.MethodPost, "/api/v1/session/logout", map[string]string{}) }()
	reset, err := client.resetAdmin(name)
	if err != nil {
		return err
	}
	link, local := reset.SetupLink, ""
	if strings.HasPrefix(link, "/") {
		// The panel has no HTTPS address: the link works on the server, or
		// from another computer through a forwarded port.
		link = client.base + link
		host := strings.TrimPrefix(strings.TrimPrefix(client.base, "http://"), "https://")
		port := host[strings.LastIndex(host, ":")+1:]
		local = fmt.Sprintf("\nThis address answers on the server only. From your own computer, forward the port first and open the same link there:\n  ssh -L %s:%s root@SERVER\n", port, host)
	}
	_, err = fmt.Fprintf(out, "The sign-in of admin %s was reset. Its old password, authenticator app and passkeys no longer work, and it is signed out everywhere. If other admins were still waiting to set up, their setup links stopped working too: make new ones in the panel, under Security › Admins.\n\nOpen this link to choose a new password and connect an authenticator app:\n  %s\n%s\nThe link works once, until %s. It is shown only here. If it is lost or too old, run this command again.\n",
		name, link, local, reset.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"))
	return err
}

type adminResetAnswer struct {
	SetupLink string    `json:"setup_link"`
	ExpiresAt time.Time `json:"expires_at"`
}

// resetAdmin is its own request because a refusal's reason (no admin yet, no
// such admin) is the answer the person needs, not the status.
func (c *siteClient) resetAdmin(username string) (adminResetAnswer, error) {
	var answer adminResetAnswer
	req, err := http.NewRequest(http.MethodPost, c.base+"/api/v1/session/admins/"+username+"/reset", bytes.NewReader([]byte("{}")))
	if err != nil {
		return answer, errors.New("--username must be an admin's username")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", c.base)
	req.Header.Set("X-CSRF-Token", c.csrf)
	unknown := errors.New("the panel's answer did not arrive, so the reset may have been made. Run the command again: it makes a new link")
	resp, err := c.client.Do(req)
	if err != nil {
		return answer, unknown
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if err != nil {
		return answer, unknown
	}
	if resp.StatusCode != http.StatusOK {
		var problem struct {
			Detail string `json:"detail"`
		}
		if json.Unmarshal(raw, &problem) != nil || problem.Detail == "" {
			return answer, fmt.Errorf("the panel did not make the reset (HTTP %d). If panelctl is newer than the running panel, restart the panel and try again", resp.StatusCode)
		}
		return answer, fmt.Errorf("%s (HTTP %d)", problem.Detail, resp.StatusCode)
	}
	if json.Unmarshal(raw, &answer) != nil || !strings.Contains(answer.SetupLink, "/setup#") {
		return answer, unknown
	}
	return answer, nil
}
