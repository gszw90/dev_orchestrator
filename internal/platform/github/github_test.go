package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	gh "github.com/google/go-github/v93/github"

	"dev_orchestrator/internal/enum"
)

func run(status, conclusion string) *gh.CheckRun {
	return &gh.CheckRun{Name: new("ci"), Status: &status, Conclusion: &conclusion}
}

func combined(states ...string) *gh.CombinedStatus {
	c := &gh.CombinedStatus{}
	for _, s := range states {
		c.Statuses = append(c.Statuses, &gh.RepoStatus{State: new(s), Context: new("ext")})
	}
	return c
}

func TestAggregate(t *testing.T) {
	cases := []struct {
		name   string
		runs   []*gh.CheckRun
		status *gh.CombinedStatus
		want   enum.CIState
	}{
		{"nothing yet", nil, combined(), enum.CINone},
		{"all green", []*gh.CheckRun{run("completed", "success"), run("completed", "skipped")}, combined("success"), enum.CISuccess},
		{"running", []*gh.CheckRun{run("in_progress", "")}, combined(), enum.CIPending},
		{"status pending", nil, combined("pending"), enum.CIPending},
		{"failed run wins over pending", []*gh.CheckRun{run("completed", "timed_out"), run("queued", "")}, combined(), enum.CIFailure},
		{"status error", []*gh.CheckRun{run("completed", "success")}, combined("error"), enum.CIFailure},
	}
	for _, c := range cases {
		if got, _ := Aggregate(c.runs, c.status); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestCommentOnceSkipsWhenMarkerExists(t *testing.T) {
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts++
			w.Write([]byte(`{}`))
			return
		}
		json.NewEncoder(w).Encode([]map[string]string{{"body": "done <!-- dev-orchestrator:k1 -->"}})
	}))
	defer srv.Close()
	c, _ := New("t", srv.URL+"/")
	ctx := context.Background()
	if err := c.CommentOnce(ctx, "o/r", 1, "x", "<!-- dev-orchestrator:k1 -->"); err != nil || posts != 0 {
		t.Fatalf("posts=%d err=%v", posts, err)
	}
	if err := c.CommentOnce(ctx, "o/r", 1, "x", "<!-- dev-orchestrator:k2 -->"); err != nil || posts != 1 {
		t.Fatalf("posts=%d err=%v", posts, err)
	}
}

func TestMergeConflictStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["sha"] != "abc" || body["merge_method"] != "squash" {
			t.Errorf("body = %v", body)
		}
		w.WriteHeader(http.StatusConflict)
		w.Write([]byte(`{"message":"Head branch was modified"}`))
	}))
	defer srv.Close()
	c, _ := New("t", srv.URL+"/")
	_, err := c.SquashMerge(context.Background(), "o/r", 1, "abc")
	if StatusCode(err) != http.StatusConflict {
		t.Fatalf("err = %v", err)
	}
}
