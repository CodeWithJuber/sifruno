package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

var testServer = Server{Name: "sifruno", Title: "Sifruno", Version: "v1.2.3", Instructions: "Ask about the websites."}

func testTools() []Tool {
	return []Tool{
		{Name: "greet", Title: "Greet", Description: "Greets.", Output: json.RawMessage(`{"type":"object"}`),
			Arguments: []Argument{{Name: "who", Description: "Whom.", Max: 10, Required: true}, {Name: "times", Description: "How often.", Whole: true, Min: 1, Max: 3}},
			Call: func(_ context.Context, v Values) (any, error) {
				switch v.Text("who") {
				case "nobody":
					return nil, &Refusal{"There is nobody to greet."}
				case "broken":
					return nil, errors.New("secret detail")
				case "all":
					return object{"text": strings.Repeat("x", maxResult)}, nil
				}
				return object{"text": strings.Repeat("hi "+v.Text("who"), v.Whole("times", 1))}, nil
			}},
		{Name: "now", Title: "Now", Description: "Nothing to say.", Call: func(context.Context, Values) (any, error) { return object{"ok": true}, nil }},
	}
}

type answer struct {
	JSONRPC string
	ID      json.RawMessage
	Result  map[string]any
	Error   *struct {
		Code    int
		Message string
		Data    map[string]any
	}
}

func post(body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	testServer.Serve(w, r, testTools())
	return w
}

func read(t *testing.T, w *httptest.ResponseRecorder) answer {
	t.Helper()
	var a answer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.JSONRPC != "2.0" || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("not a JSON-RPC answer: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	return a
}

// modern is a request of revision 2026-07-28 with the headers it needs.
func modern(method, params string) (string, []string) {
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	if params != "" {
		params += ","
	}
	headers := []string{"MCP-Protocol-Version", Current, "Mcp-Method", method}
	var named struct{ Name string }
	_ = json.Unmarshal([]byte("{"+params+`"x":0}`), &named)
	if method == "tools/call" {
		headers = append(headers, "Mcp-Name", named.Name)
	}
	return `{"jsonrpc":"2.0","id":"a-1","method":"` + method + `","params":{` + params + meta + `}}`, headers
}

func TestHandshakeOfOlderClients(t *testing.T) {
	for asked, want := range map[string]string{"2025-11-25": "2025-11-25", "2025-06-18": "2025-06-18", "2025-03-26": "2025-11-25", "2099-01-01": "2025-11-25", Current: "2025-11-25"} {
		w := post(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"` + asked + `","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
		a := read(t, w)
		if w.Code != 200 || a.Error != nil || a.Result["protocolVersion"] != want || a.Result["instructions"] != testServer.Instructions || string(a.ID) != "0" {
			t.Fatalf("%s: %d %s", asked, w.Code, w.Body.String())
		}
		if !reflect.DeepEqual(a.Result["capabilities"], map[string]any{"tools": map[string]any{}}) || a.Result["serverInfo"].(map[string]any)["version"] != "v1.2.3" || a.Result["resultType"] != nil {
			t.Fatalf("%s: %s", asked, w.Body.String())
		}
		if w.Header().Get("Mcp-Session-Id") != "" {
			t.Fatal("a session was made")
		}
	}
	if w := post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, "MCP-Protocol-Version", "2025-11-25", "Mcp-Session-Id", "ignored"); w.Code != 202 || w.Body.Len() != 0 {
		t.Fatalf("initialized: %d %q", w.Code, w.Body.String())
	}
	if w := post(`{"jsonrpc":"2.0","id":2,"method":"ping"}`, "MCP-Protocol-Version", "2025-11-25"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"id":2,"jsonrpc":"2.0","result":{}}` {
		t.Fatalf("ping: %d %s", w.Code, w.Body.String())
	}
}

func TestToolsOfBothForms(t *testing.T) {
	call, callHeaders := modern("tools/call", `"name":"greet","arguments":{"who":"Ana","times":2}`)
	list, listHeaders := modern("tools/list", "")
	for form, sent := range map[string][2]*httptest.ResponseRecorder{
		"old": {post(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "MCP-Protocol-Version", "2025-06-18"),
			post(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"greet","arguments":{"who":"Ana","times":2},"_meta":{"progressToken":1}}}`)},
		"new": {post(list, listHeaders...), post(call, callHeaders...)},
	} {
		listed, called := read(t, sent[0]), read(t, sent[1])
		if sent[0].Code != 200 || sent[1].Code != 200 || listed.Error != nil || called.Error != nil {
			t.Fatalf("%s: %s %s", form, sent[0].Body, sent[1].Body)
		}
		tools := listed.Result["tools"].([]any)
		first := tools[0].(map[string]any)
		if len(tools) != 2 || first["name"] != "greet" || first["outputSchema"] == nil || first["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Fatalf("%s: %s", form, sent[0].Body)
		}
		schema, _ := json.Marshal(first["inputSchema"])
		if want := `{"additionalProperties":false,"properties":{"times":{"description":"How often.","maximum":3,"minimum":1,"type":"integer"},"who":{"description":"Whom.","maxLength":10,"minLength":1,"type":"string"}},"required":["who"],"type":"object"}`; string(schema) != want {
			t.Fatalf("schema: %s", schema)
		}
		if schema, _ := json.Marshal(tools[1].(map[string]any)["inputSchema"]); string(schema) != `{"additionalProperties":false,"type":"object"}` {
			t.Fatalf("a tool without arguments: %s", schema)
		}
		content := called.Result["content"].([]any)[0].(map[string]any)
		if called.Result["isError"] != false || content["type"] != "text" || content["text"] != `{"text":"hi Anahi Ana"}` ||
			!reflect.DeepEqual(called.Result["structuredContent"], map[string]any{"text": "hi Anahi Ana"}) {
			t.Fatalf("%s: %s", form, sent[1].Body)
		}
		for _, a := range []answer{listed, called} {
			info, _ := a.Result["_meta"].(map[string]any)
			if (form == "new") != (a.Result["resultType"] == "complete" && info[metaServer] != nil) {
				t.Fatalf("%s: resultType and _meta: %v", form, a.Result)
			}
		}
		if (form == "new") != (listed.Result["ttlMs"] == 300000.0 && listed.Result["cacheScope"] == "private") {
			t.Fatalf("%s: how long the list may be kept: %v", form, listed.Result)
		}
	}
	body, headers := modern("server/discover", "")
	w := post(body, headers...)
	a := read(t, w)
	if w.Code != 200 || !reflect.DeepEqual(a.Result["supportedVersions"], []any{Current, "2025-11-25", "2025-06-18"}) || a.Result["ttlMs"] == nil || a.Result["cacheScope"] != "private" || string(a.ID) != `"a-1"` {
		t.Fatalf("discover: %s", w.Body)
	}
}

func TestWhatIsRefused(t *testing.T) {
	call, callHeaders := modern("tools/call", `"name":"greet","arguments":{"who":"Ana"}`)
	list, listHeaders := modern("tools/list", "")
	with := func(headers []string, name, value string) []string {
		out := []string{}
		for i := 0; i < len(headers); i += 2 {
			if headers[i] != name {
				out = append(out, headers[i], headers[i+1])
			} else if value != "" {
				out = append(out, name, value)
			}
		}
		return out
	}
	future, futureHeaders := strings.Replace(list, Current, "2099-01-01", 1), with(listHeaders, "MCP-Protocol-Version", "2099-01-01")
	ping, pingHeaders := modern("ping", "")
	initialize, initializeHeaders := modern("initialize", `"protocolVersion":"2025-11-25"`)
	cursor, cursorHeaders := modern("tools/list", `"cursor":"x"`)
	unknown, unknownHeaders := modern("tools/call", `"name":"restart"`)
	for name, c := range map[string]struct {
		body    string
		headers []string
		status  int
		code    int
		id      string
	}{
		"not JSON":                        {`{"jsonrpc":`, nil, 400, parseError, ""},
		"empty":                           {``, nil, 400, parseError, ""},
		"not UTF-8":                       {"{\"jsonrpc\":\"2.0\",\"id\":\"\xff\",\"method\":\"ping\"}", nil, 400, parseError, ""},
		"a batch":                         {`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, nil, 400, invalidRequest, ""},
		"null":                            {`null`, nil, 400, invalidRequest, ""},
		"a text":                          {`"ping"`, nil, 400, invalidRequest, ""},
		"another JSON-RPC":                {`{"jsonrpc":"1.0","id":1,"method":"ping"}`, nil, 400, invalidRequest, "1"},
		"a null id":                       {`{"jsonrpc":"2.0","id":null,"method":"ping"}`, nil, 400, invalidRequest, ""},
		"an id with a fraction":           {`{"jsonrpc":"2.0","id":1.5,"method":"ping"}`, nil, 400, invalidRequest, ""},
		"an object as id":                 {`{"jsonrpc":"2.0","id":{},"method":"ping"}`, nil, 400, invalidRequest, ""},
		"a long id":                       {`{"jsonrpc":"2.0","id":"` + strings.Repeat("x", 257) + `","method":"ping"}`, nil, 400, invalidRequest, ""},
		"an answer":                       {`{"jsonrpc":"2.0","id":1,"result":{}}`, nil, 400, invalidRequest, "1"},
		"another spelling of method":      {`{"jsonrpc":"2.0","id":1,"Method":"ping"}`, nil, 400, invalidRequest, "1"},
		"params in a list":                {`{"jsonrpc":"2.0","id":1,"method":"ping","params":[]}`, nil, 400, invalidParams, "1"},
		"_meta in a list":                 {`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":[]}}`, nil, 400, invalidParams, "1"},
		"a call without an id":            {`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"now"}}`, nil, 400, invalidRequest, ""},
		"old: an unknown method":          {`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, nil, 200, methodNotFound, "1"},
		"old: server/discover":            {`{"jsonrpc":"2.0","id":1,"method":"server/discover"}`, nil, 200, methodNotFound, "1"},
		"old: an unknown tool":            {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"restart"}}`, nil, 200, invalidParams, "1"},
		"old: no tool":                    {`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`, nil, 200, invalidParams, "1"},
		"old: initialize names nothing":   {`{"jsonrpc":"2.0","id":1,"method":"initialize"}`, nil, 200, invalidParams, "1"},
		"old: a version nobody knows":     {`{"jsonrpc":"2.0","id":1,"method":"ping"}`, []string{"MCP-Protocol-Version", "1999-01-01"}, 400, unsupportedVersion, "1"},
		"old: 2025-03-26 needs batches":   {`{"jsonrpc":"2.0","id":1,"method":"ping"}`, []string{"MCP-Protocol-Version", "2025-03-26"}, 400, unsupportedVersion, "1"},
		"new: only the header says so":    {`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, listHeaders, 400, invalidParams, "1"},
		"new: no version header":          {list, with(listHeaders, "MCP-Protocol-Version", ""), 400, headerMismatch, `"a-1"`},
		"new: another version header":     {list, with(listHeaders, "MCP-Protocol-Version", "2025-11-25"), 400, headerMismatch, `"a-1"`},
		"new: no method header":           {list, with(listHeaders, "Mcp-Method", ""), 400, headerMismatch, `"a-1"`},
		"new: another method header":      {list, with(listHeaders, "Mcp-Method", "Tools/List"), 400, headerMismatch, `"a-1"`},
		"new: no name header":             {call, with(callHeaders, "Mcp-Name", ""), 400, headerMismatch, `"a-1"`},
		"new: another name header":        {call, with(callHeaders, "Mcp-Name", "now"), 400, headerMismatch, `"a-1"`},
		"new: a name header not readable": {call, with(callHeaders, "Mcp-Name", "=?base64?!?="), 400, headerMismatch, `"a-1"`},
		"new: two method headers":         {list, append([]string{"Mcp-Method", "tools/list"}, listHeaders...), 400, headerMismatch, `"a-1"`},
		"new: a version nobody knows":     {future, futureHeaders, 400, unsupportedVersion, `"a-1"`},
		"new: no capabilities":            {strings.Replace(list, `,"io.modelcontextprotocol/clientCapabilities":{}`, "", 1), listHeaders, 400, invalidParams, `"a-1"`},
		"new: ping is gone":               {ping, pingHeaders, 404, methodNotFound, `"a-1"`},
		"new: initialize is gone":         {initialize, initializeHeaders, 404, methodNotFound, `"a-1"`},
		"new: a second page":              {cursor, cursorHeaders, 400, invalidParams, `"a-1"`},
		"new: an unknown tool":            {unknown, unknownHeaders, 400, invalidParams, `"a-1"`},
	} {
		w := post(c.body, c.headers...)
		if a := read(t, w); w.Code != c.status || a.Error == nil || a.Error.Code != c.code || a.Error.Message == "" || string(a.ID) != c.id || a.Result != nil {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if a := read(t, post(future, futureHeaders...)); a.Error.Data["requested"] != "2099-01-01" || len(a.Error.Data["supported"].([]any)) != 3 {
		t.Fatalf("the versions are not named: %+v", a.Error)
	}
	// A name in the form for what a header cannot hold is the same name.
	if w := post(call, with(callHeaders, "Mcp-Name", "=?base64?"+base64.StdEncoding.EncodeToString([]byte("greet"))+"?=")...); w.Code != 200 {
		t.Fatalf("an encoded name: %s", w.Body)
	}
}

func TestOtherRequests(t *testing.T) {
	serve := func(method, kind, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
		if kind != "" {
			r.Header.Set("Content-Type", kind)
		}
		w := httptest.NewRecorder()
		testServer.Serve(w, r, testTools())
		return w
	}
	for _, method := range []string{"GET", "HEAD", "DELETE", "PUT", "PATCH", "OPTIONS"} {
		if w := serve(method, "", ""); w.Code != 405 || w.Header().Get("Allow") != "POST" || w.Body.Len() != 0 {
			t.Errorf("%s: %d %v", method, w.Code, w.Header())
		}
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for _, kind := range []string{"", "text/plain", "application/x-www-form-urlencoded", "application/json; charset=latin1", "text/event-stream"} {
		if w := serve("POST", kind, ping); w.Code != 415 || read(t, w).Error.Code != 415 {
			t.Errorf("%q: %d", kind, w.Code)
		}
	}
	if w := serve("POST", "application/json; charset=UTF-8", ping); w.Code != 200 {
		t.Errorf("with its charset: %d", w.Code)
	}
	full := ping + strings.Repeat(" ", MaxBody-len(ping))
	if w := serve("POST", "application/json", full); w.Code != 200 {
		t.Errorf("%d bytes: %d", len(full), w.Code)
	}
	if w := serve("POST", "application/json", full+" "); w.Code != 413 {
		t.Errorf("%d bytes: %d", len(full)+1, w.Code)
	}
	// Without a length, only reading says how long it is.
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(full+" "))
	r.ContentLength = -1
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	testServer.Serve(w, r, nil)
	if w.Code != 413 {
		t.Errorf("chunked: %d", w.Code)
	}
}

// What is wrong with a call's arguments, and what a tool refuses, is the
// tool's answer: the model reads it. What broke is not.
func TestToolErrors(t *testing.T) {
	call := func(name, arguments string) *httptest.ResponseRecorder {
		if arguments != "" {
			arguments = `,"arguments":` + arguments
		}
		return post(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `"` + arguments + `}}`)
	}
	for _, c := range []struct{ name, arguments, says string }{
		{"greet", ``, "who is missing"},
		{"greet", `{}`, "who is missing"},
		{"greet", `null`, "who is missing"},
		{"greet", `["Ana"]`, "one object"},
		{"greet", `{"who":""}`, "1 to 10 characters"},
		{"greet", `{"who":null}`, "1 to 10 characters"},
		{"greet", `{"who":5}`, "1 to 10 characters"},
		{"greet", `{"who":"12345678901"}`, "1 to 10 characters"},
		{"greet", `{"Who":"Ana"}`, "only these arguments: who, times"},
		{"greet", `{"who":"Ana","command":"rm"}`, "only these arguments"},
		{"greet", `{"who":"Ana","times":0}`, "from 1 to 3"},
		{"greet", `{"who":"Ana","times":4}`, "from 1 to 3"},
		{"greet", `{"who":"Ana","times":1.5}`, "from 1 to 3"},
		{"greet", `{"who":"Ana","times":"2"}`, "from 1 to 3"},
		{"greet", `{"who":"Ana","times":null}`, "from 1 to 3"},
		{"greet", `{"who":"nobody"}`, "nobody to greet"},
		{"greet", `{"who":"all"}`, "too large"},
		{"now", `{"x":1}`, "takes no arguments"},
	} {
		w := call(c.name, c.arguments)
		a := read(t, w)
		if w.Code != 200 || a.Error != nil || a.Result["isError"] != true || a.Result["structuredContent"] != nil || !strings.Contains(w.Body.String(), c.says) {
			t.Errorf("%s %s: %d %s", c.name, c.arguments, w.Code, w.Body.String())
		}
	}
	if w := call("greet", `{"who":"broken"}`); w.Code != 500 || read(t, w).Error.Code != internalError || strings.Contains(w.Body.String(), "secret") {
		t.Errorf("a tool that broke: %d %s", w.Code, w.Body.String())
	}
	for _, none := range []string{``, `null`, `{}`} {
		if w := call("now", none); w.Code != 200 || read(t, w).Result["isError"] != false {
			t.Errorf("no arguments (%q) for a tool without any: %s", none, w.Body)
		}
	}
	w := httptest.NewRecorder()
	Fail(w, http.StatusTooManyRequests, "Wait.")
	if a := read(t, w); w.Code != 429 || a.Error.Code != 429 || a.ID != nil {
		t.Errorf("Fail: %s", w.Body)
	}
}

func TestSchema(t *testing.T) {
	type inner struct {
		Size *uint64 `json:"size,omitempty" doc:"Bytes."`
	}
	got := Schema(struct {
		Name  string    `json:"name"`
		On    bool      `json:"on"`
		Part  float64   `json:"part"`
		Ends  time.Time `json:"ends,omitzero"`
		Items []inner   `json:"items"`
	}{})
	if want := `{"additionalProperties":false,"properties":{"ends":{"format":"date-time","type":"string"},"items":{"items":{"additionalProperties":false,"properties":{"size":{"description":"Bytes.","type":"integer"}},"required":[],"type":"object"},"type":"array"},"name":{"type":"string"},"on":{"type":"boolean"},"part":{"type":"number"}},"required":["name","on","part","items"],"type":"object"}`; string(got) != want {
		t.Fatalf("%s", got)
	}
}
