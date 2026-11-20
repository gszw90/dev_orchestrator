package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dev_orchestrator/internal/config"
)

type answer struct {
	OK bool `json:"ok"`
}

func parseAnswer(out *answer) func([]byte) error {
	return func(b []byte) error {
		if err := json.Unmarshal(b, out); err != nil {
			return err
		}
		if !out.OK {
			return errors.New("not ok")
		}
		return nil
	}
}

func openAIServer(t *testing.T, replies ...string) *httptest.Server {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("bad request %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		reply := replies[min(n, len(replies)-1)]
		n++
		if reply == "500" {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": reply}}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 4},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func anthropicServer(t *testing.T, reply string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "k" || !strings.Contains(string(body), `"system"`) {
			t.Errorf("bad request %s %s", r.URL.Path, body)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"content": []any{map[string]any{"type": "text", "text": reply}},
			"usage":   map[string]any{"input_tokens": 1, "output_tokens": 2},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func client(t *testing.T, use, fallback string, providers map[string]config.Provider) (*Client, *[]Call) {
	c, err := New(config.LLM{Use: use, Fallback: fallback, MaxRetries: 1, Providers: providers, Timeout: 5e9})
	if err != nil {
		t.Fatal(err)
	}
	c.backoff = 0
	return c, &[]Call{}
}

func record(calls *[]Call) func(Call) { return func(c Call) { *calls = append(*calls, c) } }

func TestRetriesInvalidOutputThenSucceeds(t *testing.T) {
	srv := openAIServer(t, `{"ok":false}`, "```json\n{\"ok\":true}\n```")
	c, calls := client(t, "a", "", map[string]config.Provider{"a": {Protocol: "openai", BaseURL: srv.URL, APIKey: "k", Model: "m"}})
	var out answer
	if err := c.Complete(context.Background(), "sys", "user", parseAnswer(&out), record(calls)); err != nil || !out.OK {
		t.Fatalf("out=%v err=%v", out, err)
	}
	if got := string((*calls)[0].Status) + "," + string((*calls)[1].Status); got != "invalid_output,ok" {
		t.Fatalf("statuses = %s", got)
	}
	if (*calls)[1].InputTokens != 3 {
		t.Fatal("usage not recorded")
	}
}

func TestFallsBackToAnthropic(t *testing.T) {
	bad := openAIServer(t, "500")
	good := anthropicServer(t, `{"ok":true}`)
	c, calls := client(t, "a", "b", map[string]config.Provider{
		"a": {Protocol: "openai", BaseURL: bad.URL, APIKey: "k", Model: "m"},
		"b": {Protocol: "anthropic", BaseURL: good.URL, APIKey: "k", Model: "m"},
	})
	var out answer
	if err := c.Complete(context.Background(), "sys", "user", parseAnswer(&out), record(calls)); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 3 || (*calls)[2].Provider != "b" {
		t.Fatalf("calls = %+v", *calls)
	}
}

func TestAllFail(t *testing.T) {
	bad := openAIServer(t, "500")
	c, calls := client(t, "a", "", map[string]config.Provider{"a": {Protocol: "openai", BaseURL: bad.URL, APIKey: "k", Model: "m"}})
	if err := c.Complete(context.Background(), "sys", "user", parseAnswer(&answer{}), record(calls)); err == nil {
		t.Fatal("want error")
	}
	if len(*calls) != 2 || (*calls)[0].Status != "error" {
		t.Fatalf("calls = %+v", *calls)
	}
}

// A protocol without an adapter must fail at startup, not on the first call.
func TestNewRejectsUnknownProtocol(t *testing.T) {
	if _, err := New(config.LLM{Providers: map[string]config.Provider{"a": {Protocol: "gemini"}}}); err == nil {
		t.Fatal("want error")
	}
}

// Cancelling ctx during the retry backoff must stop at once instead of sleeping and calling again.
func TestCancelStopsRetryBackoff(t *testing.T) {
	srv := openAIServer(t, "500")
	c, calls := client(t, "a", "", map[string]config.Provider{"a": {Protocol: "openai", BaseURL: srv.URL, APIKey: "k", Model: "m"}})
	c.backoff = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	err := c.Complete(ctx, "sys", "user", parseAnswer(&answer{}), func(call Call) { record(calls)(call); cancel() })
	if !errors.Is(err, context.Canceled) || len(*calls) != 1 {
		t.Fatalf("err = %v, calls = %d; want context.Canceled after 1 call", err, len(*calls))
	}
}

// A retry after invalid output must tell the model what was wrong, or it repeats the same answer.
func TestRetryAfterInvalidOutputCarriesTheError(t *testing.T) {
	var users []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
		}
		json.NewDecoder(r.Body).Decode(&body)
		users = append(users, body.Messages[len(body.Messages)-1].Content)
		reply := `{"ok":false}`
		if len(users) > 1 {
			reply = `{"ok":true}`
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}}})
	}))
	t.Cleanup(srv.Close)
	c, calls := client(t, "a", "", map[string]config.Provider{"a": {Protocol: "openai", BaseURL: srv.URL, APIKey: "k", Model: "m"}})
	var out answer
	if err := c.Complete(context.Background(), "sys", "user", parseAnswer(&out), record(calls)); err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 || users[0] != "user" || !strings.HasPrefix(users[1], "user") || !strings.Contains(users[1], "not ok") {
		t.Fatalf("user messages = %q", users)
	}
}
