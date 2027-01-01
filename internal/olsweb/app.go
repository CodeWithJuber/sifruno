package olsweb

import (
	"bytes"
	"fmt"
	"regexp"
)

// AppSocketDir holds one socket per site whose app runs in a container. It is
// root's; each socket can be opened by the web server's user alone.
const AppSocketDir = "/run/sifruno-apps"

// App answers for a site in place of its files and its PHP: a program in a
// container, reached over a socket of its own.
type App struct {
	// Name is the external app's name, and a secret: OpenLiteSpeed looks the
	// target of a rewrite rule with the flag P up by name among the proxy apps
	// of every site (src/http/rewriteengine.cpp:1765 in 1.9.6), and any site's
	// .htaccess may hold such a rule. Whoever knows the name of another
	// website's app can show it under their own domain, past that website's
	// rules. So it is random, never made of the account, and stands in no file,
	// log or answer that a website or a login of the panel can read.
	Name string `json:"name"`
	// Socket is AppSocketDir/<uid>.sock.
	Socket string `json:"socket"`
}

var (
	appNamePattern   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	appSocketPattern = regexp.MustCompile(`^` + AppSocketDir + `/[1-9][0-9]{0,9}\.sock$`)
)

// checkApp never puts the name into its error.
func checkApp(field string, a *App) error {
	if a == nil {
		return nil
	}
	if !appNamePattern.MatchString(a.Name) {
		return fieldErr(field+".app.name", "must be 32 lowercase hex digits")
	}
	if !appSocketPattern.MatchString(a.Socket) {
		return fieldErr(field+".app.socket", "must be %s/<uid>.sock", AppSocketDir)
	}
	return nil
}

// renderApp writes the way to the site's app: the external app and the
// context that hands it every address of the site, and for WebSockets a
// block of their own, without which OpenLiteSpeed drops the upgrade. That
// block takes the socket's plain path; with uds:// before it OpenLiteSpeed
// 1.9.6 says "Cannot parse websocket target address".
//
// OpenLiteSpeed adds the visitor's address to X-Forwarded-For, after whatever
// the visitor wrote there. The app would have to know which one is true, so
// what the visitor sent goes first. On a WebSocket these lines do not run:
// there the last address is the true one. What address that is, OpenLiteSpeed
// decided before: the connection's own, or the one named by a proxy it
// trusts, Cloudflare or the ones in the server's own configuration, but not
// by the server itself (renderServer).
//
// The blocked networks are in the vhost's rewrite rules, which a WebSocket
// never meets: OpenLiteSpeed hands it on before them, after the access check
// of its context. So the context refuses them too (protect.go).
func renderApp(b *bytes.Buffer, a *App, blocked []string) {
	name := NamePrefix + a.Name
	b.WriteString("\nextprocessor " + name + " {\n")
	kv(b, "type", "proxy")
	kv(b, "address", "uds:/"+a.Socket)
	kv(b, "maxConns", "200")
	kv(b, "initTimeout", "60")
	kv(b, "retryTimeout", "0")
	kv(b, "persistConn", "0")
	// 0 sends each part of an answer on as it comes, so server-sent events
	// arrive when the app sends them.
	kv(b, "respBuffer", "0")
	b.WriteString("}\n")

	b.WriteString("\ncontext / {\n")
	kv(b, "type", "proxy")
	kv(b, "handler", name)
	kv(b, "addDefaultCharset", "off")
	kv(b, "extraHeaders", "<<<END_headers")
	b.WriteString("RequestHeader unset X-Forwarded-For\nRequestHeader unset X-Real-IP\nRequestHeader unset Forwarded\n")
	b.WriteString("  END_headers\n")
	if len(blocked) > 0 {
		b.WriteString("  accessControl  {\n")
		fmt.Fprintf(b, "    %-21s %s\n", "allow", "ALL")
		fmt.Fprintf(b, "    %-21s %s\n", "deny", addressList(blocked))
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")

	b.WriteString("\nwebsocket / {\n")
	kv(b, "address", a.Socket)
	b.WriteString("}\n")
}
