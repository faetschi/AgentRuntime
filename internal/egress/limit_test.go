package egress

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

func TestBodyChecks(t *testing.T) {
	captureLogs(t)
	var got string
	e, _ := setup(t, realKey, "", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	})
	if err := e.keys.Set("legal", aikeys.Key{Provider: aikeys.Gateway, Secret: "sk-bf-virtual", Use: []string{"openai", "azure/gpt-x", "or/meta/llama"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.keys.Assign("it", "legal"); err != nil {
		t.Fatal(err)
	}
	base, token := aiServer(t, e), secret.LLMToken("it")
	post := func(path, body string, header ...string) (int, string) {
		t.Helper()
		got = ""
		req, _ := http.NewRequest("POST", base+path, strings.NewReader(body))
		req.Header.Set("x-api-key", token)
		for i := 0; i < len(header); i += 2 {
			req.Header.Add(header[i], header[i+1])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	const chat, responses = "/gateway/openai/chat/completions", "/gateway/openai/responses"
	usage := `"stream_options":{"include_usage":true}`
	for path, body := range map[string]string{
		chat:      ` { "model" : "gpt" , "stream":true,` + usage + `, "messages":[{"content":"\u0041 ü","x":1,"x":2}] } `,
		responses: `{"model":"gpt","stream":true,"store":false,"previous_response_id":null,"background":false}`,
	} {
		if status, answer := post(path, body); status != 200 || got != body {
			t.Errorf("%s: %d %s, forwarded %q", path, status, answer, got)
		}
	}
	if status, _ := post(chat, `{"model":"gpt"}`); status != 200 {
		t.Error("not streamed", status)
	}
	for _, body := range []string{
		`{"model":"gpt","stream":true}`,
		`{"model":"gpt","stream":true,"stream_options":{}}`,
		`{"model":"gpt","stream":true,"stream_options":{"include_usage":false}}`,
		`{"model":"gpt","stream":true,"stream_options":null}`,
		`{"model":"gpt","stream":1,` + usage + `}`,
		`{"model":"gpt","stream":true,` + usage + `,"stream_options":{}}`,
		`{"model":"gpt","stream":false,"stream":true}`,
		`{"model":"gpt","stream":true,"stream_options":{"include_usage":true,"include_usage":false}}`,
		`{"model":"gpt","stream":true,"stream_options":{"include_usage":true,"Include_Usage":false}}`,
		`{"model":"gpt","Stream":true}`,
		`{"model":"gpt","\u0073tream":true}`,
		`{"model":"gpt","ſtream":true}`,
		`{"model":"gpt"}{"stream":true}`,
		`{"model":"gpt"} x`,
		`[{"model":"gpt"}]`,
		`{"model":"gpt",}`,
		`{"model":"gpt"`,
		``,
		`{}`,
		`{"model":"azure/gpt-x"}`,
	} {
		status, answer := post(chat, body)
		if status < 400 || got != "" || !strings.Contains(answer, `{"error":{`) || !strings.Contains(answer, `"type":"invalid_request_error"`) {
			t.Errorf("%s: %d %s", body, status, answer)
		}
	}
	if _, answer := post(chat, `{"model":"gpt","stream":true}`); !strings.Contains(answer, "include_usage") {
		t.Error("unclear:", answer)
	}
	for _, body := range []string{`{"model":"gpt","previous_response_id":"resp_1"}`, `{"model":"gpt","conversation":"c"}`, `{"model":"gpt","background":true}`} {
		if status, _ := post(responses, body); status != 400 || got != "" {
			t.Error(body, status)
		}
	}

	// the key's use list
	if status, _ := post(chat, `{"model":"gpt-x"}`, "x-model-provider", "azure"); status != 200 {
		t.Error("named model", status)
	}
	if status, _ := post(chat, `{"model":"meta/llama"}`, "x-model-provider", "or"); status != 200 {
		t.Error("named model with a slash", status)
	}
	for _, c := range []struct {
		path, body string
		header     []string
	}{
		{chat, `{"model":"gpt-y"}`, []string{"x-model-provider", "azure"}},
		{chat, `{"model":"gpt-x"}`, []string{"x-model-provider", "other"}},
		{chat, `{"model":"gpt-x"}`, []string{"x-model-provider", "azure", "x-model-provider", "other"}},
		{chat, `{"model":"gpt-x"}`, []string{"x-model-provider", ""}},
		{responses, `{"model":"gpt-x"}`, []string{"x-model-provider", "azure"}},
		{"/gateway/anthropic/v1/messages", `{"model":"claude"}`, nil},
		{"/gateway/google/models/g:generateContent", `{}`, nil},
	} {
		if status, _ := post(c.path, c.body, c.header...); status != 403 || got != "" {
			t.Errorf("%s %s %v: %d", c.path, c.body, c.header, status)
		}
	}
	if status, _ := post(chat, `{"model":"gpt"}`, "Content-Encoding", "gzip"); status != 415 || got != "" {
		t.Error("compressed", status)
	}
	if status, _ := post(chat, `{"model":"gpt","x":"`+strings.Repeat("a", maxBody)+`"}`); status != 413 || got != "" {
		t.Error("too large", status)
	}
	named := func(n int) string { // of n names, all but one tiny
		var b strings.Builder
		for i := range n - 1 {
			fmt.Fprintf(&b, `"%x":0,`, i)
		}
		return "{" + b.String() + `"model":"gpt"}`
	}
	if status, _ := post(chat, named(maxNames)); status != 200 {
		t.Error("the most names", status)
	}
	if status, _ := post(chat, named(maxNames+1)); status != 400 || got != "" {
		t.Error("too many names", status)
	}
	if status, _ := post(chat, `{"model":"gpt","stream":true,"stream_options":`+strings.Replace(named(maxNames), `"model":"gpt"`, `"include_usage":true,"a":0`, 1)+`}`); status != 400 || got != "" {
		t.Error("too many names inside", status)
	}
	if status, _ := post(chat, `{"model":"gpt"}`); status != 200 {
		t.Error("the last one", status)
	}
	eventually(t, "not given back", func() bool { return e.buffered.Used("it") == 0 && e.requests.Used("it") == 0 })
}

// eventually waits for a state: a handler gives back only after the client has the answer.
func eventually(t *testing.T, failed string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(failed)
		}
	}
}

func TestLimits(t *testing.T) {
	logs := captureLogs(t)
	release := make(chan struct{})
	e, f := setup(t, realKey, "test", func(http.ResponseWriter, *http.Request) { <-release })
	e.requests.Max, e.tunnels.Max = 1, 1
	base, token := aiServer(t, e), secret.LLMToken("it")
	first := make(chan int, 1)
	go func() {
		status, _ := send(t, base, "POST", "/opencode/chat/completions", "x-api-key", token)
		first <- status
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if e.requests.Used("it") == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first request did not arrive")
		}
	}
	if status, _ := send(t, base, "POST", "/opencode/chat/completions", "x-api-key", token); status != 429 {
		t.Error("second AI request", status)
	}
	close(release)
	if status := <-first; status != 200 {
		t.Error(status)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	f.target = ln.Addr().String()
	lookups := 0
	e.reverse = func(context.Context, string) ([]string, error) { lookups++; return []string{"ar-i-it.ar-n-it."}, nil }
	p := httptest.NewServer(e.proxy())
	defer p.Close()
	proxy := p.Listener.Addr().String()
	c, _, status := connect(t, proxy, "example.com:443", "")
	if status != 200 {
		t.Fatal(status)
	}
	if _, _, status := connect(t, proxy, "example.com:443", ""); status != 429 {
		t.Error("second tunnel", status)
	}
	// Unresolvable and private look the same to the caller, not in the log.
	c.Close()
	e.tunnels.Max = 10
	answers := []string{}
	for _, host := range []string{"nothing.invalid", "private.example"} {
		req, _ := http.NewRequest("GET", "http://"+proxy, nil)
		req.URL.Opaque = "http://" + host + "/"
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		answers = append(answers, res.Status+string(b))
	}
	if answers[0] != answers[1] || !strings.HasPrefix(answers[0], "403") {
		t.Error(answers)
	}
	if l := logs.String(); !strings.Contains(l, "name does not resolve") || !strings.Contains(l, "address is not public") {
		t.Error(l)
	}
	if lookups != 1 {
		t.Error("reverse lookups:", lookups)
	}
}

func TestBodyMemory(t *testing.T) {
	captureLogs(t)
	var got string
	e, _ := setup(t, realKey, "test", func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	})
	base, token := aiServer(t, e), secret.LLMToken("it")
	post := func(body io.Reader) int {
		t.Helper()
		req, _ := http.NewRequest("POST", base+"/opencode/responses", body)
		req.Header.Set("x-api-key", token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	held := func() int64 { return e.held.Used("") }
	chunked := func(s string) io.Reader { return io.MultiReader(strings.NewReader(s)) } // of unknown length

	for _, size := range []int{10, 64 << 10, 1 << 20} {
		body := `{"input":"` + strings.Repeat("a", size) + `"}`
		if status := post(chunked(body)); status != 200 || got != body {
			t.Error("chunked", size, status, len(got))
		}
	}
	fits := `{"input":"` + strings.Repeat("a", maxBody-12) + `"}`
	if status := post(chunked(fits)); status != 200 || len(got) != maxBody {
		t.Error("exactly the most", status, len(got))
	}
	if status := post(chunked(fits + " ")); status != 413 {
		t.Error("one byte more", status)
	}

	// Announcing much and sending little claims little.
	eventually(t, "not given back", func() bool { return held() == 0 })
	in, out := io.Pipe()
	done := make(chan int)
	go func() { done <- post(in) }()
	io.WriteString(out, `{"input":`)
	eventually(t, "the slow request did not arrive", func() bool { return held() != 0 })
	if n := held(); n > 64<<10 {
		t.Error("claimed", n)
	}
	// All instances share one limit.
	e.held.Max = 100 << 10
	if status := post(strings.NewReader(`{"input":"b"}`)); status != 429 {
		t.Error("beyond the common limit", status)
	}
	io.WriteString(out, `"c"}`)
	out.Close()
	if status := <-done; status != 200 {
		t.Error("the slow one", status)
	}
	eventually(t, "the slow one was not given back", func() bool { return held() == 0 })
	if status := post(strings.NewReader(`{"input":"b"}`)); status != 200 {
		t.Error("after the slow one", status)
	}
	eventually(t, "not given back", func() bool { return held() == 0 })
}

func TestUpstreamLimits(t *testing.T) {
	captureLogs(t)
	var open atomic.Int64
	e, f := setup(t, realKey, "", nil)
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n, _ := strconv.Atoi(r.URL.Query().Get("header")); n > 0 {
			w.Header().Set("X-Long", strings.Repeat("x", n))
		}
	}))
	up.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		switch s {
		case http.StateNew:
			open.Add(1)
		case http.StateClosed:
			open.Add(-1)
		}
	}
	up.Start()
	defer up.Close()
	f.target = up.Listener.Addr().String()
	c, _ := proxyClient(t, e)
	get := func(url string) int {
		t.Helper()
		res, err := c.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if status := get("http://example.com/?header=20000"); status != 200 {
		t.Error("a large header", status)
	}
	if status := get("http://example.com/?header=40000"); status != 502 {
		t.Error("a header beyond the limit", status)
	}
	// The caller chooses the names, so each could leave connections behind.
	for i := range 300 {
		host := fmt.Sprintf("h%d.example", i)
		f.mu.Lock()
		f.names[host] = f.names["example.com"]
		f.mu.Unlock()
		if status := get("http://" + host + "/"); status != 200 {
			t.Fatal(host, status)
		}
	}
	for deadline := time.Now().Add(5 * time.Second); open.Load() > 100; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("left open:", open.Load())
		}
	}
}
