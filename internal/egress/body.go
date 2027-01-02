package egress

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

const (
	maxBody  = 32 << 20 // of a checked request; room for long conversations with images
	bodyTime = time.Minute
	maxNames = 1000 // in a checked object; real requests have some dozens, and millions take seconds
)

// checkBody looks into the requests where the path alone does not say enough: all to the gateway but Google's, whose
// model is in the path, and every OpenAI Responses request. An accepted body is forwarded byte for byte, and its memory
// given back once it was read to the end. When ok, call done once the request is over; otherwise it has been answered.
func (e *egress) checkBody(w http.ResponseWriter, r *http.Request, log *slog.Logger, instance string, key aikeys.Key) (done func(), ok bool) {
	provider, rest, _ := strings.Cut(r.URL.Path[1:], "/")
	refuse := func(status int, param, message string) (func(), bool) {
		log.Warn("refused", "allowed", false, "reason", message)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"message": "egress: " + message, "type": "invalid_request_error", "param": param, "code": nil}})
		return nil, false
	}

	api, custom := "", ""
	if provider == aikeys.Gateway {
		api, rest, _ = strings.Cut(rest, "/")
		if values := r.Header.Values("X-Model-Provider"); len(values) > 0 {
			custom = values[0]
			// A gateway provider of the company is spoken to as OpenAI Chat Completions, as models.json does.
			if len(values) != 1 || custom == "" || api != "openai" || rest != "chat/completions" ||
				!slices.ContainsFunc(key.Use, func(u string) bool { return strings.HasPrefix(u, custom+"/") }) {
				return refuse(http.StatusForbidden, "x-model-provider", "this AI key does not allow that model provider")
			}
		} else if !slices.Contains(key.Use, api) {
			return refuse(http.StatusForbidden, "", "this AI key does not allow the "+api+" API")
		}
	}
	responses := rest == "responses" || rest == "responses/compact"
	if !responses && (api == "" || api == "google") {
		return func() {}, true
	}

	if enc := r.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		return refuse(http.StatusUnsupportedMediaType, "", "send the request uncompressed")
	}
	if r.ContentLength > maxBody {
		return refuse(http.StatusRequestEntityTooLarge, "", "the request is larger than 32 MB")
	}
	var size int64
	give := sync.OnceFunc(func() {
		e.buffered.Give(instance, size)
		e.held.Give("", size)
	})
	defer func() {
		if !ok {
			give()
		}
	}()
	body, err := e.readBody(w, r, func(more int64) bool {
		if !e.buffered.Take(instance, more) {
			return false
		}
		if !e.held.Take("", more) {
			e.buffered.Give(instance, more)
			return false
		}
		size += more
		return true
	})
	switch {
	case errors.Is(err, errTooMuch):
		return refuse(http.StatusTooManyRequests, "", "too much data in AI requests at once")
	case errors.Is(err, errTooLarge):
		return refuse(http.StatusRequestEntityTooLarge, "", "the request is larger than 32 MB")
	case err != nil:
		return refuse(http.StatusBadRequest, "", "the request body could not be read")
	}
	top, err := e.object(body)
	if err != nil {
		return refuse(http.StatusBadRequest, "", "the request body must be one JSON object with at most 1000 names, none repeated")
	}
	unset := func(name string) bool { v := string(top[name]); return v == "" || v == "null" || v == "false" }

	if responses {
		// Both reach what is stored under the key, which other teams may share.
		for _, name := range []string{"previous_response_id", "conversation"} {
			if !unset(name) {
				return refuse(http.StatusBadRequest, name, name+" is not supported here: send the conversation in input")
			}
		}
		if !unset("background") { // its usage could only be read later, by a GET that is refused
			return refuse(http.StatusBadRequest, "background", "background responses are not supported here")
		}
	}
	if api != "" {
		var model string
		if json.Unmarshal(top["model"], &model) != nil || model == "" {
			return refuse(http.StatusBadRequest, "model", "the request names no model")
		}
		// A slash in a model of the built-in providers could make the gateway choose another provider.
		if custom == "" && strings.Contains(model, "/") || custom != "" && !slices.Contains(key.Use, custom+"/"+model) {
			return refuse(http.StatusForbidden, "model", "this AI key does not allow that model")
		}
	}
	if api == "openai" && rest == "chat/completions" && !unset("stream") {
		options, err := e.object(top["stream_options"])
		if string(top["stream"]) != "true" || err != nil || string(options["include_usage"]) != "true" {
			return refuse(http.StatusBadRequest, "stream_options", `a streamed request needs "stream_options": {"include_usage": true}, so that its use is counted`)
		}
	}
	accepted := &checkedBody{r: bytes.NewReader(body), give: give}
	r.Body, r.ContentLength, r.TransferEncoding, r.Trailer = io.NopCloser(accepted), int64(len(body)), nil, nil
	return accepted.end, true
}

// checkedBody gives its memory back at the last byte, as the answer may stream for many minutes after it. Closing it
// must not: the transport closes a body it has not read yet and then sends it on another connection. And over HTTP/2 it
// closes one it has read only when the answer ends.
type checkedBody struct {
	mu   sync.Mutex // the transport may still read when the request is over
	r    *bytes.Reader
	give func()
}

func (b *checkedBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.r == nil {
		return 0, http.ErrBodyReadAfterClose
	}
	n, err := b.r.Read(p)
	if b.r.Len() == 0 {
		b.r.Reset(nil)
		b.give()
	}
	return n, err
}

func (b *checkedBody) end() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.r = nil
	b.give()
}

var (
	errTooMuch  = errors.New("no memory left for the body")
	errTooLarge = errors.New("body too large")
)

// readBody asks take for memory only as data arrives, so a caller can't claim it by announcing a large body.
func (e *egress) readBody(w http.ResponseWriter, r *http.Request, take func(int64) bool) ([]byte, error) {
	// Nor hold it by sending slowly.
	conn := http.NewResponseController(w)
	_ = conn.SetReadDeadline(time.Now().Add(bodyTime))
	defer conn.SetReadDeadline(time.Time{})
	var body []byte
	for {
		if len(body) == cap(body) {
			if len(body) == maxBody {
				if n, err := io.ReadFull(r.Body, make([]byte, 1)); n > 0 {
					return nil, errTooLarge
				} else if err != io.EOF {
					return nil, err
				}
				return body, nil
			}
			next := min(max(2*cap(body), 64<<10), maxBody)
			if !take(int64(next - cap(body))) {
				return nil, errTooMuch
			}
			grown := make([]byte, len(body), next)
			copy(grown, body)
			body = grown
		}
		n, err := r.Body.Read(body[len(body):cap(body)])
		body = body[:len(body)+n]
		if err == io.EOF {
			return body, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// object reads exactly one JSON object. It refuses what parsers disagree about: repeated names, also in another case
// (Go's decoder ignores case), and a name checked here that is not written in lower case.
func (e *egress) object(raw []byte) (map[string]json.RawMessage, error) {
	e.parsing.Lock()
	defer e.parsing.Unlock()
	bad := errors.New("not an unambiguous JSON object")
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, bad
	}
	out := map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		name, isName := t.(string)
		if err != nil || !isName {
			return nil, bad
		}
		folded := strings.ToLower(strings.ToUpper(name))
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, bad
		}
		if _, seen := out[folded]; seen || len(out) == maxNames || name != folded && slices.Contains(checked, folded) {
			return nil, bad
		}
		out[folded] = value
	}
	if _, err := dec.Token(); err != nil { // the closing brace
		return nil, bad
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, bad
	}
	return out, nil
}

var checked = []string{"model", "stream", "stream_options", "include_usage", "previous_response_id", "conversation", "background"}
