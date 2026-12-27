package aihelp

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/logclean"
	"sifruno/internal/netguard"
)

const (
	// AskTimeout and ListTimeout bound a whole request.
	AskTimeout  = 60 * time.Second
	ListTimeout = 10 * time.Second

	// Room for a model's own thinking before the answer of a few hundred
	// words.
	maxTokens      = 8000
	maxAnswerBytes = 20 << 10
	maxBodyBytes   = 4 << 20
	maxModels      = 1000

	// The date of Claude's API the requests are written for.
	claudeVersion = "2026-10-21"
)

// What went wrong, for the panel to say in words.
const (
	ErrorKey         = "key"         // the key was refused
	ErrorCredit      = "credit"      // no credit or a spending limit
	ErrorBusy        = "busy"        // too many requests, or overloaded
	ErrorModel       = "model"       // the model, or the path, is not there
	ErrorUnreachable = "unreachable" // no answer
	ErrorBlocked     = "blocked"     // an address the panel does not connect to
	ErrorPort        = "port"        // a port on this server it does not connect to
	ErrorRefused     = "refused"     // the model declined
	ErrorTooLong     = "too_long"    // it ran out of room before any text
	ErrorReply       = "reply"       // any other answer
)

// Error is a request that brought no answer. Technical holds the step and,
// shortened and without the key, what the service said.
type Error struct{ Kind, Technical string }

func (e *Error) Error() string { return "aihelp: " + e.Kind + ": " + e.Technical }

// Client makes the requests. The zero value is ready.
type Client struct {
	// DeniedPorts are more ports on this server never connected to: the
	// panel's own listeners.
	DeniedPorts []int
	// SiteUsers are the user IDs of the hosting accounts, whose programs'
	// ports are not connected to.
	SiteUsers func(context.Context) ([]int, error)

	// For this package's tests: Claude's address and the roots it is checked
	// against.
	claude string
	roots  *x509.CertPool
}

// Answer is what the model wrote, as plain text.
type Answer struct {
	Text string
	// Cut is set when the model or the panel stopped it before its end.
	Cut bool
	// raw is the text as it came, for Suggestions: taking hidden characters
	// out first would mend a line that is not in the form.
	raw string
}

func (c *Client) baseURL(s Settings) string {
	if s.Kind == KindClaude && c.claude != "" {
		return c.claude
	}
	return s.base()
}

// call makes one request and returns the body of a 2xx answer.
func (c *Client) call(ctx context.Context, s Settings, method, path string, body any, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	step := method + " " + path
	var send io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, &Error{ErrorReply, step + ": the request could not be written"}
		}
		send = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.baseURL(s)+path, send)
	if err != nil {
		return nil, &Error{ErrorReply, step + ": the address cannot be used"}
	}
	r.Header.Set("User-Agent", "Sifruno")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if s.Kind == KindClaude {
		r.Header.Set("x-api-key", s.Key)
		r.Header.Set("anthropic-version", claudeVersion)
	} else if s.Key != "" {
		r.Header.Set("Authorization", "Bearer "+s.Key)
	}
	// No proxy from the environment: the check below must see the service's
	// own address. TLS is always checked.
	transport := &http.Transport{
		DialContext:       (&net.Dialer{Timeout: ListTimeout, Control: c.guard(ctx, s, r.URL.Scheme == "http")}).DialContext,
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: c.roots},
		DisableKeepAlives: true,
		ForceAttemptHTTP2: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(r)
	if err != nil {
		return nil, c.transportError(s, step, err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes+1))
	if err != nil {
		return nil, c.transportError(s, step, err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, statusError(s, step, response.StatusCode, raw)
	}
	if len(raw) > maxBodyBytes {
		return nil, &Error{ErrorReply, step + ": the answer is larger than the panel reads"}
	}
	return raw, nil
}

func (c *Client) transportError(s Settings, step string, err error) error {
	switch {
	case errors.Is(err, ErrPort):
		var op *net.OpError
		if errors.As(err, &op) {
			err = op.Err
		}
		return &Error{ErrorPort, step + ": " + strings.TrimPrefix(err.Error(), "aihelp: ")}
	case errors.Is(err, netguard.ErrBlocked):
		return &Error{ErrorBlocked, step + ": the address is one the panel does not connect to"}
	case errors.Is(err, context.DeadlineExceeded):
		return &Error{ErrorUnreachable, step + ": no answer in time"}
	}
	// Go's error names the whole URL; the cause inside it is enough.
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	return &Error{ErrorUnreachable, step + ": " + shorten(scrub(err.Error(), s.Key))}
}

// statusError reads an error answer. Claude and OpenAI both answer
// {"error": {"message": ...}}; others a text of their own.
func statusError(s Settings, step string, status int, raw []byte) error {
	var v struct {
		Error json.RawMessage `json:"error"`
	}
	var e struct {
		Type    string `json:"type"`
		Code    any    `json:"code"`
		Message string `json:"message"`
	}
	said := ""
	if json.Unmarshal(raw, &v) == nil && json.Unmarshal(v.Error, &e) == nil {
		said = e.Message
	} else if json.Unmarshal(v.Error, &said) != nil {
		said = string(raw[:min(len(raw), 2048)])
	}
	kind := ErrorReply
	code, _ := e.Code.(string)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		kind = ErrorKey
	case status == http.StatusPaymentRequired || code == "insufficient_quota" || e.Type == "insufficient_quota" || e.Type == "billing_error":
		kind = ErrorCredit
	case status == http.StatusTooManyRequests || status == 529 || status == http.StatusServiceUnavailable:
		kind = ErrorBusy
	case status == http.StatusNotFound:
		kind = ErrorModel
	}
	technical := step + " answered HTTP " + strconv.Itoa(status)
	if status >= 300 && status < 400 {
		technical += " (a redirect, which the panel does not follow: the key would go with it)"
	}
	if said = shorten(scrub(said, s.Key)); said != "" {
		technical += ": " + said
	}
	return &Error{kind, technical}
}

// scrub cuts the key, its usual encodings and any long piece of it out of a
// service's words, then whatever else looks like a secret.
func scrub(said, key string) string {
	if key != "" {
		b := []byte(key)
		forms := []string{key, url.QueryEscape(key), hex.EncodeToString(b), strings.ToUpper(hex.EncodeToString(b))}
		for _, e := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			forms = append(forms, e.EncodeToString(b), e.EncodeToString([]byte("Bearer "+key)))
		}
		// Services often print a key's first and last characters.
		if len(key) >= 12 {
			forms = append(forms, key[:6], key[len(key)-4:])
		}
		slices.SortStableFunc(forms, func(a, b string) int { return len(b) - len(a) })
		for _, form := range forms {
			said = strings.ReplaceAll(said, form, "[removed]")
		}
	}
	return strings.Join(logclean.Lines(strings.Split(said, "\n"), logclean.Names{}), " ")
}

func shorten(s string) string {
	const limit = 300
	s = strings.TrimSpace(plainText(s))
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "") + "…"
}

// plainText takes out what could change how text is shown: control
// characters other than line breaks and tabs, and formatting characters,
// bidirectional overrides among them. The joiners that some scripts need
// stay.
func plainText(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "?"), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\u200c' || r == '\u200d':
			return r
		case r == '\u2028' || r == '\u2029' || r == '\r':
			return '\n'
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
}

func answer(text string, cut bool) (Answer, error) {
	raw := text
	text = strings.TrimSpace(plainText(text))
	if len(text) > maxAnswerBytes {
		n := maxAnswerBytes
		for n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		text, cut = text[:n], true
	}
	if text == "" {
		if cut {
			return Answer{}, &Error{ErrorTooLong, "the model used its whole answer before writing any text"}
		}
		return Answer{}, &Error{ErrorReply, "the answer holds no text"}
	}
	return Answer{Text: text, Cut: cut, raw: raw}, nil
}

// Models is the IDs the service lists.
func (c *Client) Models(ctx context.Context, s Settings) ([]string, error) {
	path := "/v1/models"
	if s.Kind == KindClaude {
		// One page of the most it gives.
		path += "?limit=1000"
	}
	raw, err := c.call(ctx, s, http.MethodGet, path, nil, ListTimeout)
	if err != nil {
		return nil, err
	}
	var v struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return nil, &Error{ErrorReply, "GET /v1/models: the answer is not a list of models"}
	}
	out := []string{}
	for _, m := range v.Data {
		if validModel(m.ID) && len(out) < maxModels && !slices.Contains(out, m.ID) {
			out = append(out, m.ID)
		}
	}
	if len(out) == 0 {
		return nil, &Error{ErrorReply, "GET /v1/models: the list names no model"}
	}
	return out, nil
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Ask sends text to the saved model, once, and returns what it wrote. No
// tools are offered: the model can only answer.
func (c *Client) Ask(ctx context.Context, s Settings, text string) (Answer, error) {
	messages := []message{{Role: "user", Content: text}}
	if s.Kind == KindClaude {
		return c.askClaude(ctx, s, messages)
	}
	raw, err := c.call(ctx, s, http.MethodPost, "/v1/chat/completions", struct {
		Model     string    `json:"model"`
		MaxTokens int       `json:"max_completion_tokens"`
		Messages  []message `json:"messages"`
	}{s.Model, maxTokens, messages}, AskTimeout)
	if err != nil {
		return Answer{}, err
	}
	var v struct {
		Choices []struct {
			Message struct {
				Content any    `json:"content"`
				Refusal string `json:"refusal"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &v) != nil || len(v.Choices) == 0 {
		return Answer{}, &Error{ErrorReply, "POST /v1/chat/completions: the answer is not in the chat format"}
	}
	choice := v.Choices[0]
	content, _ := choice.Message.Content.(string)
	if choice.Message.Refusal != "" || choice.FinishReason == "content_filter" && content == "" {
		return Answer{}, &Error{ErrorRefused, shorten(scrub(choice.Message.Refusal, s.Key))}
	}
	return answer(content, choice.FinishReason == "length")
}

func (c *Client) askClaude(ctx context.Context, s Settings, messages []message) (Answer, error) {
	// No thinking or sampling fields: current models refuse or do not need
	// them.
	raw, err := c.call(ctx, s, http.MethodPost, "/v1/messages", struct {
		Model     string    `json:"model"`
		MaxTokens int       `json:"max_tokens"`
		Messages  []message `json:"messages"`
	}{s.Model, maxTokens, messages}, AskTimeout)
	if err != nil {
		return Answer{}, err
	}
	var v struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return Answer{}, &Error{ErrorReply, "POST /v1/messages: the answer is not in Claude's format"}
	}
	if v.StopReason == "refusal" {
		return Answer{}, &Error{ErrorRefused, "stop_reason: refusal"}
	}
	var text strings.Builder
	for _, block := range v.Content {
		// Thinking and every other kind of block is not the answer.
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return answer(text.String(), v.StopReason == "max_tokens" || v.StopReason == "model_context_window_exceeded")
}
