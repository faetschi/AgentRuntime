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

	"github.com/faetschi/agentruntime/internal/aikeys"
)

const maxBody = 32 << 20 // of a checked request; room for long conversations with images

// checkBody looks into the requests where the path alone does not say enough: all to the gateway but Google's, whose
// model is in the path, and every OpenAI Responses request. An accepted body is forwarded byte for byte. When ok, call
// done once the request is over; otherwise it has been answered.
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
	size := r.ContentLength
	if size < 0 {
		size = maxBody
	}
	if size > maxBody {
		return refuse(http.StatusRequestEntityTooLarge, "", "the request is larger than 32 MB")
	}
	if !e.buffered.take(instance, size) {
		return refuse(http.StatusTooManyRequests, "", "too much data in AI requests at once")
	}
	done = func() { e.buffered.give(instance, size) }
	release := done
	defer func() {
		if !ok {
			release()
		}
	}()
	buf := bytes.NewBuffer(make([]byte, 0, size+bytes.MinRead))
	_, err := buf.ReadFrom(http.MaxBytesReader(w, r.Body, size))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return refuse(http.StatusRequestEntityTooLarge, "", "the request is larger than 32 MB")
	}
	if err != nil {
		return refuse(http.StatusBadRequest, "", "the request body could not be read")
	}
	body := buf.Bytes()
	top, err := object(body)
	if err != nil {
		return refuse(http.StatusBadRequest, "", "the request body must be one JSON object without repeated names")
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
		options, err := object(top["stream_options"])
		if string(top["stream"]) != "true" || err != nil || string(options["include_usage"]) != "true" {
			return refuse(http.StatusBadRequest, "stream_options", `a streamed request needs "stream_options": {"include_usage": true}, so that its use is counted`)
		}
	}
	r.Body, r.ContentLength, r.TransferEncoding, r.Trailer = io.NopCloser(bytes.NewReader(body)), int64(len(body)), nil, nil
	return done, true
}

// object reads exactly one JSON object. It refuses what parsers disagree about: repeated names, also in another case
// (Go's decoder ignores case), and a name checked here that is not written in lower case.
func object(raw []byte) (map[string]json.RawMessage, error) {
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
		if _, seen := out[folded]; seen || name != folded && slices.Contains(checked, folded) {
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
