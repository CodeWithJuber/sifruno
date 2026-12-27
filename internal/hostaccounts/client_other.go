//go:build !linux

package hostaccounts

import (
	"context"
	"net"
)

func connectBroker(context.Context, string) (net.Conn, error) { return nil, ErrUnavailable }
func RunBroker(context.Context, BrokerOptions) error          { return ErrUnavailable }
func RunBrokerWithWeb(context.Context, BrokerOptions, WebPreviewFactory, *WebOptions) error {
	return ErrUnavailable
}
func RunBrokerWithDNSSecond(context.Context, BrokerOptions, WebPreviewFactory, *WebOptions, DNSSecond) error {
	return ErrUnavailable
}

func RunBrokerWithWebPreview(context.Context, BrokerOptions, WebPreviewFactory) error {
	return ErrUnavailable
}
