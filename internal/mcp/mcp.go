// Package mcp speaks the Model Context Protocol, by which an AI assistant
// asks a program for what it knows: the part of it a server needs that only
// offers tools. It answers one POST at a time and keeps nothing between two of
// them: no session, no stream, no request of its own.
//
// The protocol has two forms, and clients of both are in use. Since revision
// 2026-07-28 each request names its version and the handshake is gone; before,
// a client starts with initialize. This speaks both (basic/versioning calls
// that a dual-era server): a request whose _meta names a version is answered
// by the new rules, every other one by the old.
//
// Who may ask is not decided here. The panel's API (internal/api/mcp.go)
// checks the host, the origin and the API token first, and gives Serve only
// the tools that token may use.
package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The revisions spoken. 2025-03-26 is left out because it requires batches,
// which this refuses, as every revision since does.
const (
	Current  = "2026-07-28"
	lastOld  = "2025-11-25"
	firstOld = "2025-06-18"
)

var spoken = []string{Current, lastOld, firstOld}

const (
	// MaxBody bounds a request; maxResult what a tool may answer.
	MaxBody   = 64 << 10
	maxResult = 256 << 10
	readWait  = 5 * time.Second
	// A client may keep the list of tools this long. Which ones a token may
	// use changes only when the panel does.
	listKept = 5 * time.Minute
)

// JSON-RPC's own codes, and the two the protocol adds.
const (
	parseError         = -32700
	invalidRequest     = -32600
	methodNotFound     = -32601
	invalidParams      = -32602
	internalError      = -32603
	headerMismatch     = -32020
	unsupportedVersion = -32022
)

const (
	metaVersion      = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaServer       = "io.modelcontextprotocol/serverInfo"
)

// Server is what a client is told about the server.
type Server struct {
	Name, Title, Version, Instructions string
}

// Tool is one thing a client may ask for. Every tool here only reads.
type Tool struct {
	Name, Title, Description string
	Arguments                []Argument
	// Output is the JSON Schema of what Call answers.
	Output json.RawMessage
	// Call answers a value that becomes one JSON object, or an error: a
	// *Refusal is told to the client, anything else is not.
	Call func(ctx context.Context, arguments Values) (any, error)
}

// Refusal is why a tool has no answer, in words for the person who asked.
type Refusal struct{ Text string }

func (r *Refusal) Error() string { return r.Text }

type object = map[string]any
type raw = map[string]json.RawMessage

// message is a request or a notification (which has no id).
type message struct {
	id     json.RawMessage
	method string
	params raw
	meta   raw
}

// problem is a JSON-RPC error and the HTTP status it goes with.
type problem struct {
	status, code int
	text         string
	data         any
}

var wholeID = regexp.MustCompile(`^-?[0-9]{1,18}$`)

// Serve answers one HTTP request with these tools.
func (s Server) Serve(w http.ResponseWriter, r *http.Request, tools []Tool) {
	if r.Method != http.MethodPost {
		MethodNotAllowed(w)
		return
	}
	body, p := readBody(w, r)
	var m message
	if p == nil {
		m, p = parse(body)
	}
	if p != nil {
		fail(w, m.id, p)
		return
	}
	// The version this request is answered by: the one its _meta names, and
	// before that existed, the one in the header.
	modern, p := version(r, m)
	if p != nil {
		fail(w, m.id, p)
		return
	}
	if m.id == nil {
		// A notification has no answer. None asks this server for anything.
		if !strings.HasPrefix(m.method, "notifications/") {
			fail(w, nil, &problem{400, invalidRequest, "A request needs an id. Only notifications go without one.", nil})
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, p := s.answer(r.Context(), m, modern, tools)
	if p != nil {
		if !modern && p.code != internalError {
			// Before 2026-07-28 a JSON-RPC error is an ordinary answer.
			p.status = http.StatusOK
		}
		fail(w, m.id, p)
		return
	}
	if modern {
		result["resultType"] = "complete"
		result["_meta"] = object{metaServer: object{"name": s.Name, "title": s.Title, "version": s.Version}}
	}
	write(w, http.StatusOK, object{"jsonrpc": "2.0", "id": m.id, "result": result})
}

// MethodNotAllowed answers what is not a POST: there is no stream to GET and
// no session to DELETE.
func MethodNotAllowed(w http.ResponseWriter) {
	w.Header().Set("Allow", http.MethodPost)
	w.WriteHeader(http.StatusMethodNotAllowed)
}

// Fail answers a request that never became a JSON-RPC message, with the HTTP
// status as its code: the protocol keeps its own numbers below -32000.
func Fail(w http.ResponseWriter, status int, text string) {
	fail(w, nil, &problem{status, status, text, nil})
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, *problem) {
	kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" || params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
		return nil, &problem{415, 415, "Send the request as application/json.", nil}
	}
	tooLarge := &problem{413, 413, "The request is larger than " + strconv.Itoa(MaxBody>>10) + " KB.", nil}
	if r.ContentLength > MaxBody {
		return nil, tooLarge
	}
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(time.Now().Add(readWait))
	defer control.SetReadDeadline(time.Time{})
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBody+1))
	switch {
	case err != nil:
		return nil, &problem{400, invalidRequest, "The request could not be read.", nil}
	case len(body) > MaxBody:
		return nil, tooLarge
	}
	return body, nil
}

// parse reads one message. Its keys are compared as they are written: Go's own
// decoding would also take "Method" for "method".
func parse(body []byte) (message, *problem) {
	var m message
	if !utf8.Valid(body) || !json.Valid(body) {
		return m, &problem{400, parseError, "The request is not valid JSON.", nil}
	}
	if bytes.TrimSpace(body)[0] == '[' {
		return m, &problem{400, invalidRequest, "Send one message in each request: batches are not supported.", nil}
	}
	var fields raw
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		return m, &problem{400, invalidRequest, "The request must be one JSON-RPC message.", nil}
	}
	if id, given := fields["id"]; given {
		if !validID(id) {
			return m, &problem{400, invalidRequest, "The id must be a string of at most 256 characters or a whole number.", nil}
		}
		m.id = id
	}
	if text, ok := readText(fields["jsonrpc"]); !ok || text != "2.0" {
		return m, &problem{400, invalidRequest, `The request must say "jsonrpc": "2.0".`, nil}
	}
	method, ok := readText(fields["method"])
	if !ok || method == "" {
		// An answer has no method. This server asks nothing, so it waits for
		// none.
		return m, &problem{400, invalidRequest, "The request names no method.", nil}
	}
	m.method = method
	if given, sent := fields["params"]; sent {
		if json.Unmarshal(given, &m.params) != nil || m.params == nil {
			return m, &problem{400, invalidParams, "params must be an object.", nil}
		}
	}
	if given, sent := m.params["_meta"]; sent {
		if json.Unmarshal(given, &m.meta) != nil || m.meta == nil {
			return m, &problem{400, invalidParams, "_meta must be an object.", nil}
		}
	}
	return m, nil
}

func validID(id json.RawMessage) bool {
	if text, ok := readText(id); ok {
		return len(text) <= 256
	}
	return wholeID.Match(id)
}

// readText is a JSON string, and only that: null is not one.
func readText(value json.RawMessage) (string, bool) {
	var text *string
	if len(value) == 0 || json.Unmarshal(value, &text) != nil || text == nil {
		return "", false
	}
	return *text, true
}

// version says whether the request is answered by the rules of Current. The
// headers repeat what the body says so that a proxy can read them; where they
// differ, two programs would understand two requests, so that is refused.
func version(r *http.Request, m message) (modern bool, _ *problem) {
	header := r.Header.Get("MCP-Protocol-Version")
	given, named := m.meta[metaVersion]
	if !named {
		switch {
		case header == Current:
			return true, &problem{400, invalidParams, "params._meta must name " + metaVersion + ".", nil}
		case m.method != "initialize" && header != "" && !slices.Contains(spoken, header):
			return false, versionProblem(header)
		}
		return false, nil
	}
	asked, ok := readText(given)
	if !ok {
		return true, &problem{400, invalidParams, metaVersion + " must be a string.", nil}
	}
	if header != asked {
		return true, mismatch("MCP-Protocol-Version")
	}
	if !slices.Contains(spoken, asked) {
		return true, versionProblem(asked)
	}
	if asked != Current {
		return false, nil
	}
	if values := r.Header.Values("Mcp-Method"); len(values) != 1 || values[0] != m.method {
		return true, mismatch("Mcp-Method")
	}
	if m.method == "tools/call" {
		name, _ := readText(m.params["name"])
		values := r.Header.Values("Mcp-Name")
		if len(values) != 1 {
			return true, mismatch("Mcp-Name")
		}
		if sent, ok := headerValue(values[0]); !ok || sent != name {
			return true, mismatch("Mcp-Name")
		}
	}
	var capabilities raw
	if json.Unmarshal(m.meta[metaCapabilities], &capabilities) != nil || capabilities == nil {
		return true, &problem{400, invalidParams, "params._meta must hold the object " + metaCapabilities + ".", nil}
	}
	return true, nil
}

func versionProblem(asked string) *problem {
	return &problem{400, unsupportedVersion, "Unsupported protocol version", object{"supported": spoken, "requested": asked}}
}

func mismatch(header string) *problem {
	return &problem{400, headerMismatch, "The header " + header + " is missing or does not say what the request says.", nil}
}

// headerValue undoes the form a value takes that a header cannot carry as it
// is: =?base64?...?=.
func headerValue(s string) (string, bool) {
	inner, found := strings.CutPrefix(s, "=?base64?")
	if !found || !strings.HasSuffix(inner, "?=") {
		return s, true
	}
	plain, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(inner, "?="))
	return string(plain), err == nil
}

func (s Server) answer(ctx context.Context, m message, modern bool, tools []Tool) (object, *problem) {
	switch {
	case m.method == "server/discover" && modern:
		return object{"supportedVersions": spoken, "capabilities": object{"tools": object{}}, "instructions": s.Instructions,
			"ttlMs": listKept.Milliseconds(), "cacheScope": "private"}, nil
	case m.method == "initialize" && !modern:
		asked, ok := readText(m.params["protocolVersion"])
		if !ok {
			return nil, &problem{400, invalidParams, "initialize must name a protocolVersion.", nil}
		}
		// A version this does not speak is answered with one it does; the
		// client then decides whether it goes on.
		if asked == Current || !slices.Contains(spoken, asked) {
			asked = lastOld
		}
		return object{"protocolVersion": asked, "capabilities": object{"tools": object{}},
			"serverInfo": object{"name": s.Name, "title": s.Title, "version": s.Version}, "instructions": s.Instructions}, nil
	case m.method == "ping" && !modern:
		return object{}, nil
	case m.method == "tools/list":
		if _, sent := m.params["cursor"]; sent {
			return nil, &problem{400, invalidParams, "The list of tools has one page, so it takes no cursor.", nil}
		}
		list := make([]object, len(tools))
		for i, t := range tools {
			list[i] = t.describe()
		}
		result := object{"tools": list}
		if modern {
			result["ttlMs"], result["cacheScope"] = listKept.Milliseconds(), "private"
		}
		return result, nil
	case m.method == "tools/call":
		return call(ctx, m, tools)
	}
	return nil, &problem{404, methodNotFound, "Method not found", nil}
}

// describe is a tool as tools/list shows it.
func (t Tool) describe() object {
	out := object{"name": t.Name, "title": t.Title, "description": t.Description, "inputSchema": inputSchema(t.Arguments),
		"annotations": object{"title": t.Title, "readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}}
	if t.Output != nil {
		out["outputSchema"] = t.Output
	}
	return out
}

func call(ctx context.Context, m message, tools []Tool) (object, *problem) {
	name, ok := readText(m.params["name"])
	if !ok {
		return nil, &problem{400, invalidParams, "tools/call must name a tool.", nil}
	}
	i := slices.IndexFunc(tools, func(t Tool) bool { return t.Name == name })
	if i < 0 {
		return nil, &problem{400, invalidParams, "Unknown tool, or one this API token may not use. tools/list names those it may.", nil}
	}
	// What is wrong with the arguments goes to the model as the tool's answer,
	// so that it can put it right.
	values, err := readArguments(tools[i].Arguments, m.params["arguments"])
	var answer any
	if err == nil {
		answer, err = tools[i].Call(ctx, values)
	}
	var refusal *Refusal
	switch {
	case errors.As(err, &refusal):
		return refused(refusal.Text), nil
	case err != nil:
		return nil, &problem{500, internalError, "The panel could not answer. Try again; if it stays like this, check the Sifruno service log.", nil}
	}
	text, err := json.Marshal(answer)
	if err != nil {
		return nil, &problem{500, internalError, "The panel's answer could not be written.", nil}
	}
	if len(text) > maxResult {
		return refused("The answer is too large to send. Ask for less: fewer lines, or one website."), nil
	}
	return object{"content": []object{{"type": "text", "text": string(text)}}, "structuredContent": json.RawMessage(text), "isError": false}, nil
}

func refused(text string) object {
	return object{"content": []object{{"type": "text", "text": text}}, "isError": true}
}

func fail(w http.ResponseWriter, id json.RawMessage, p *problem) {
	detail := object{"code": p.code, "message": p.text}
	if p.data != nil {
		detail["data"] = p.data
	}
	out := object{"jsonrpc": "2.0", "error": detail}
	if id != nil {
		out["id"] = id
	}
	write(w, p.status, out)
}

func write(w http.ResponseWriter, status int, body object) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
