package aihelp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"sifruno/internal/netguard"
)

// Where the panel connects for AI help.
//
// The address of another service is the admin's to choose, and may be on this
// server: a model that runs here keeps the log here. The panel then POSTs a
// JSON body to /v1/chat/completions, or GETs /v1/models, under the chosen
// port, and shows the admin what came back, so the choice must not reach a
// service of this server that would answer to it. Hence, for an address on
// this server:
//
//   - only ports from 1024: the system's own services are below;
//   - never a port of the panel, the broker's services (PowerDNS, Stalwart),
//     MariaDB, the web servers or phpMyAdmin, nor one the panel was started
//     with;
//   - never a port a website's own program listens on. A customer's scheduled
//     job could take the port of the admin's model while it is down, and be
//     handed the key and the log of any website. This is asked before the
//     connection and again once it stands, before anything is sent: a program
//     may take the port in between.
//
// What is left is a program an admin or root started, which the admin could
// ask from a shell anyway. The rest is bounded by the request itself: no
// cookie or header of the panel goes with it, redirects are not followed,
// and an answer is shown only as text.
var servicePorts = []int{
	2082, 2083, 2086, 2087, 2095, 2096, // the control panels' own ports
	3306, 33060, // MariaDB
	4190,       // Sieve
	7080, 8088, // OpenLiteSpeed's own pages
	8080, 8082, 8443, 8444, // the panel, its sites listener, its HTTPS, phpMyAdmin
	8090,         // phpMyAdmin's loopback listener
	18053, 18054, // PowerDNS and Stalwart's management
	18443, // Apache behind the Compat tier
}

// ErrPort is a port on this server the panel does not connect to.
var ErrPort = errors.New("aihelp: a port on this server that AI help does not connect to")

// guard is the dialer's check, on the address it is about to use.
func (c *Client) guard(ctx context.Context, s Settings, plain bool) func(string, string, syscall.RawConn) error {
	return func(network, at string, raw syscall.RawConn) error {
		host, port, err := net.SplitHostPort(at)
		if err != nil {
			return netguard.ErrBlocked
		}
		ip := net.ParseIP(host)
		// Claude's address is fixed and never this server. Another service
		// may be.
		other := s.Kind == KindOther
		// c.claude is set only by this package's tests.
		if ip == nil || !netguard.Allowed(ip, other || c.claude != "") || plain && !ip.IsLoopback() {
			return netguard.ErrBlocked
		}
		// This server's own addresses are this server too.
		if other && (ip.IsLoopback() || c.own(ip)) {
			n, err := strconv.Atoi(port)
			if err != nil || n < 1024 || slices.Contains(servicePorts, n) || slices.Contains(c.DeniedPorts, n) {
				return ErrPort
			}
			return c.listener(ctx, n, 0)
		}
		return nil
	}
}

// dial connects for one request. It hands the connection over only when the
// program at its other end, on this server, is not a website's.
func (c *Client) dial(ctx context.Context, s Settings, plain bool) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: ListTimeout, Control: c.guard(ctx, s, plain)}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, address)
		if err != nil || s.Kind != KindOther {
			return conn, err
		}
		here, ok1 := conn.LocalAddr().(*net.TCPAddr)
		there, ok2 := conn.RemoteAddr().(*net.TCPAddr)
		if !ok1 || !ok2 {
			err = netguard.ErrBlocked
		} else if there.IP.IsLoopback() || c.own(there.IP) {
			err = c.listener(ctx, there.Port, here.Port)
		}
		if err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	}
}

func (c *Client) own(ip net.IP) bool {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	return slices.ContainsFunc(addresses, func(a net.Addr) bool {
		n, ok := a.(*net.IPNet)
		return ok && n.IP.Equal(ip)
	})
}

// listener refuses a port that a hosting account's program listens on, or,
// for a connection from the port from, whose other end such a program holds:
// it may have stopped listening once it had the connection. An owner without
// a name on this server is refused too: a program can take on an ID of its
// account's subordinate range, which no list of accounts holds.
func (c *Client) listener(ctx context.Context, port, from int) error {
	if c.SiteUsers == nil {
		return nil
	}
	var owners []int
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			continue // no such system here, so no hosting accounts either
		}
		if err != nil {
			return fmt.Errorf("%w: who listens there cannot be read", ErrPort)
		}
		found, err := listeners(f, port, from)
		f.Close()
		if err != nil {
			return fmt.Errorf("%w: who listens there cannot be read", ErrPort)
		}
		owners = append(owners, found...)
	}
	if len(owners) == 0 {
		return nil // nothing listens: the connection says so
	}
	users, err := c.SiteUsers(ctx)
	if err != nil {
		return fmt.Errorf("%w: the hosting accounts cannot be listed, so who listens there cannot be checked", ErrPort)
	}
	for _, uid := range owners {
		if slices.Contains(users, uid) {
			return fmt.Errorf("%w: a website's program listens there", ErrPort)
		}
		if _, err := user.LookupId(strconv.Itoa(uid)); err != nil {
			return fmt.Errorf("%w: a program of user ID %d listens there, which is no user of this server", ErrPort, uid)
		}
	}
	return nil
}

// listeners are the user IDs of the sockets that listen on port, and of the
// one there that is connected to the port from unless that is 0, from a table
// in the form of /proc/net/tcp. The kernel prints what listens first, so a
// program that accepts and stops listening meanwhile is in one or the other.
func listeners(table io.Reader, port, from int) ([]int, error) {
	var out []int
	lines := bufio.NewScanner(table)
	for first := true; lines.Scan(); first = false {
		fields := strings.Fields(lines.Text())
		// sl local_address rem_address st tx:rx tr:when retrnsmt uid ...
		if first || len(fields) < 8 || tablePort(fields[1]) != port {
			continue
		}
		if fields[3] != "0A" && (from == 0 || tablePort(fields[2]) != from) {
			continue
		}
		uid, err := strconv.Atoi(fields[7])
		if err != nil {
			return nil, err
		}
		out = append(out, uid)
	}
	return out, lines.Err()
}

// tablePort is the port of an address in the table, or -1.
func tablePort(address string) int {
	_, port, _ := strings.Cut(address, ":")
	n, err := strconv.ParseUint(port, 16, 16)
	if err != nil {
		return -1
	}
	return int(n)
}
