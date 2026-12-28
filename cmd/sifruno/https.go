package main

import (
	"crypto/tls"
	"net/http"
	"time"
)

// httpsTLS is what the panel's HTTPS listeners, its own and phpMyAdmin's,
// offer a browser. HTTP/2 comes first: the panel's page is about thirty files,
// and over HTTP/1.1 a browser opens connection after connection for them. With
// the self-signed certificate Chromium starts the style sheet over for every
// one of those connections, gives up at the 32nd (ERR_TOO_MANY_RETRIES), and
// shows the page without its design. Over HTTP/2 all files share one.
func httpsTLS(cert tls.Certificate) *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}}
}

// httpsServer is the server behind such a listener. A handler that takes
// longer extends its own request's deadlines.
func httpsServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr: addr, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 120 * time.Second,
		// Longer than the minute after which an open tab checks its session,
		// so that check does not meet a connection that is just being closed.
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 16 << 10,
		// How much of an upload may be under way. Go's 1 MiB would hold a
		// backup file to 20 MB/s from 50 ms away.
		HTTP2: &http.HTTP2Config{MaxReceiveBufferPerConnection: 8 << 20, MaxReceiveBufferPerStream: 4 << 20},
	}
}
