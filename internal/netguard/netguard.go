// Package netguard holds the rule for addresses the panel may open a
// connection to when an admin names the server: the alert webhook
// (internal/alerts) and outgoing email (internal/outmail). The check is made
// on the IP the dialer is about to use, so a name that resolves, or
// re-resolves, to a refused address is refused.
package netguard

import (
	"errors"
	"net"
	"syscall"
)

// ErrBlocked is the dial check's refusal.
var ErrBlocked = errors.New("netguard: the address is one the panel does not connect to")

// metadataAddresses are the cloud metadata services that do not sit at a
// link-local address, from each provider's own documentation: Amazon EC2
// over IPv6, Google Compute Engine over IPv6, and Alibaba Cloud ECS. They
// lie in private or shared ranges that are otherwise allowed, and nobody's
// chat or mail server lives at them.
var metadataAddresses = []net.IP{net.ParseIP("fd00:ec2::254"), net.ParseIP("fd20:ce::254"), net.ParseIP("100.100.100.200")}

// Allowed reports whether the panel may connect to ip: not loopback (unless
// allowLoopback, for tests), link-local (which covers the cloud metadata
// address 169.254.169.254), a cloud metadata address that is not link-local,
// unspecified, "this network" (0.0.0.0/8), broadcast or multicast. Other
// private network addresses are allowed: a host may run its own servers.
func Allowed(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return false
	}
	for _, metadata := range metadataAddresses {
		if ip.Equal(metadata) {
			return false
		}
	}
	if ip.IsLoopback() {
		return allowLoopback
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	if v4 := ip.To4(); v4 != nil && (v4[0] == 0 || v4.Equal(net.IPv4bcast)) {
		return false
	}
	return true
}

// Control is a net.Dialer.Control that refuses what Allowed refuses.
func Control(allowLoopback bool) func(string, string, syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil || !Allowed(net.ParseIP(host), allowLoopback) {
			return ErrBlocked
		}
		return nil
	}
}
