//go:build !linux

package main

import (
	"errors"
	"io"
)

// These commands use the account and website types of the server side,
// which build on Linux only. The rest of panelctl works on any system.
var errLinuxOnly = errors.New("accounts, customers, websites and whm-token commands are not in this build of panelctl, because hosting runs on Linux only. Nothing was done. Run them on the Linux server that runs the panel.")

func runAccounts([]string, string, string, io.Writer, io.Writer) error  { return errLinuxOnly }
func runWebsites([]string, string, string, io.Writer, io.Writer) error  { return errLinuxOnly }
func runCustomers([]string, string, string, io.Writer, io.Writer) error { return errLinuxOnly }
func runWHMToken([]string, string, io.Writer, io.Writer) error          { return errLinuxOnly }
