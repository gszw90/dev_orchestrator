// Package github wraps the GitHub REST and GraphQL calls the workflow needs.
package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"time"

	gh "github.com/google/go-github/v93/github"
)

// Client is a go-github client authenticated as the gh CLI user.
type Client struct {
	gh *gh.Client
}

// TokenFromGH reads the token of the logged-in gh CLI user.
func TokenFromGH(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "gh", "auth", "token").Output()
	if err != nil {
		return "", fmt.Errorf("gh auth token: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// New builds a client; baseURL is empty for github.com and set in tests.
func New(token, baseURL string) (*Client, error) {
	opts := []gh.ClientOptionsFunc{gh.WithAuthToken(token), gh.WithTimeout(60 * time.Second)}
	if baseURL != "" {
		opts = append(opts, gh.WithURLs(&baseURL, &baseURL))
	}
	c, err := gh.NewClient(opts...)
	if err != nil {
		return nil, fmt.Errorf("github client: %w", err)
	}
	return &Client{gh: c}, nil
}

func split(repo string) (string, string) {
	owner, name, _ := strings.Cut(repo, "/")
	return owner, name
}

// StatusCode returns the HTTP status of a GitHub API error, or 0.
func StatusCode(err error) int {
	var e *gh.ErrorResponse
	if errors.As(err, &e) && e.Response != nil {
		return e.Response.StatusCode
	}
	return 0
}

// ListIssues returns issues (not PRs); since nil lists open issues only.
func (c *Client) ListIssues(ctx context.Context, repo string, since *time.Time) ([]*gh.Issue, error) {
	owner, name := split(repo)
	opts := &gh.IssueListByRepoOptions{State: "open", Sort: "updated", Direction: "asc"}
	if since != nil {
		opts.State, opts.Since = "all", *since
	}
	opts.ListOptions.PerPage = 100
	var out []*gh.Issue
	for {
		page, resp, err := c.gh.Issues.ListByRepo(ctx, owner, name, opts)
		if err != nil {
			return nil, fmt.Errorf("list issues %s: %w", repo, err)
		}
		for _, is := range page {
			if !is.IsPullRequest() {
				out = append(out, is)
			}
		}
		if resp.NextPage == 0 {
			return out, nil
		}
		opts.ListOptions.Page = resp.NextPage
	}
}

// ListComments returns up to 100 issue comments.
func (c *Client) ListComments(ctx context.Context, repo string, number int) ([]*gh.IssueComment, error) {
	owner, name := split(repo)
	comments, _, err := c.gh.Issues.ListComments(ctx, owner, name, number, &gh.IssueListCommentsOptions{ListOptions: gh.ListOptions{PerPage: 100}})
	if err != nil {
		return nil, fmt.Errorf("list comments %s#%d: %w", repo, number, err)
	}
	return comments, nil
}

// GetIssue fetches one issue.
func (c *Client) GetIssue(ctx context.Context, repo string, number int) (*gh.Issue, error) {
	owner, name := split(repo)
	is, _, err := c.gh.Issues.Get(ctx, owner, name, number)
	if err != nil {
		return nil, fmt.Errorf("get issue %s#%d: %w", repo, number, err)
	}
	return is, nil
}

// CloseIssue closes an issue as completed.
func (c *Client) CloseIssue(ctx context.Context, repo string, number int) error {
	owner, name := split(repo)
	_, _, err := c.gh.Issues.Update(ctx, owner, name, number, gh.UpdateIssueRequest{State: new("closed"), StateReason: new("completed")})
	if err != nil {
		return fmt.Errorf("close issue %s#%d: %w", repo, number, err)
	}
	return nil
}

// CommentOnce posts body unless a comment already contains marker.
func (c *Client) CommentOnce(ctx context.Context, repo string, number int, body, marker string) error {
	comments, err := c.ListComments(ctx, repo, number)
	if err != nil {
		return err
	}
	for _, cm := range comments {
		if strings.Contains(cm.GetBody(), marker) {
			return nil
		}
	}
	owner, name := split(repo)
	if _, _, err := c.gh.Issues.CreateComment(ctx, owner, name, number, gh.IssueCommentRequest{Body: body}); err != nil {
		return fmt.Errorf("comment %s#%d: %w", repo, number, err)
	}
	return nil
}

// FindPR returns the PR whose head is branch in the same repo, or nil.
func (c *Client) FindPR(ctx context.Context, repo, branch string) (*gh.PullRequest, error) {
	owner, name := split(repo)
	prs, _, err := c.gh.PullRequests.List(ctx, owner, name, &gh.PullRequestListOptions{State: "all", Head: owner + ":" + branch})
	if err != nil {
		return nil, fmt.Errorf("find pr %s %s: %w", repo, branch, err)
	}
	if len(prs) == 0 {
		return nil, nil
	}
	return prs[0], nil
}

// CreateDraftPR opens a draft PR.
func (c *Client) CreateDraftPR(ctx context.Context, repo, title, body, head, base string) (*gh.PullRequest, error) {
	owner, name := split(repo)
	pr, _, err := c.gh.PullRequests.Create(ctx, owner, name, gh.CreatePullRequest{
		Title: &title, Body: &body, Head: head, Base: base, Draft: new(true),
	})
	if err != nil {
		return nil, fmt.Errorf("create pr %s: %w", repo, err)
	}
	return pr, nil
}

// GetPR fetches one PR.
func (c *Client) GetPR(ctx context.Context, repo string, number int) (*gh.PullRequest, error) {
	owner, name := split(repo)
	pr, _, err := c.gh.PullRequests.Get(ctx, owner, name, number)
	if err != nil {
		return nil, fmt.Errorf("get pr %s#%d: %w", repo, number, err)
	}
	return pr, nil
}

// MarkReady turns a draft PR into ready for review (GraphQL only).
func (c *Client) MarkReady(ctx context.Context, nodeID string) error {
	body := map[string]any{
		"query":     `mutation($id: ID!) { markPullRequestReadyForReview(input: {pullRequestId: $id}) { clientMutationId } }`,
		"variables": map[string]string{"id": nodeID},
	}
	req, err := c.gh.NewRequest(ctx, http.MethodPost, "graphql", body)
	if err != nil {
		return err
	}
	var resp struct {
		Errors []struct{ Message string } `json:"errors"`
	}
	if _, err := c.gh.Do(req, &resp); err != nil {
		return fmt.Errorf("mark pr ready: %w", err)
	}
	if len(resp.Errors) > 0 {
		return fmt.Errorf("mark pr ready: %s", resp.Errors[0].Message)
	}
	return nil
}

// SquashMerge merges only if the PR head still equals sha.
func (c *Client) SquashMerge(ctx context.Context, repo string, number int, sha string) (string, error) {
	owner, name := split(repo)
	res, _, err := c.gh.PullRequests.Merge(ctx, owner, name, number, "", &gh.PullRequestOptions{MergeMethod: "squash", SHA: sha})
	if err != nil {
		return "", fmt.Errorf("merge %s#%d: %w", repo, number, err)
	}
	return res.GetSHA(), nil
}

// DeleteBranch deletes a remote branch; a missing branch is not an error.
func (c *Client) DeleteBranch(ctx context.Context, repo, branch string) error {
	owner, name := split(repo)
	_, err := c.gh.Git.DeleteRef(ctx, owner, name, "heads/"+branch)
	if err != nil && StatusCode(err) != http.StatusUnprocessableEntity && StatusCode(err) != http.StatusNotFound {
		return fmt.Errorf("delete branch %s %s: %w", repo, branch, err)
	}
	return nil
}

// CI states.
const (
	CISuccess = "success"
	CIFailure = "failure"
	CIPending = "pending"
	CINone    = "none" // no checks reported yet
)

// CIState aggregates check runs and commit statuses for sha.
func (c *Client) CIState(ctx context.Context, repo, sha string) (string, string, error) {
	owner, name := split(repo)
	runs, _, err := c.gh.Checks.ListCheckRunsForRef(ctx, owner, name, sha, &gh.ListCheckRunsOptions{ListOptions: gh.ListOptions{PerPage: 100}})
	if err != nil {
		return "", "", fmt.Errorf("check runs %s@%s: %w", repo, sha, err)
	}
	status, _, err := c.gh.Repositories.GetCombinedStatus(ctx, owner, name, sha, nil)
	if err != nil {
		return "", "", fmt.Errorf("commit status %s@%s: %w", repo, sha, err)
	}
	state, detail := Aggregate(runs.CheckRuns, status)
	return state, detail, nil
}

// Aggregate implements spec §4.8; detail names the failing checks.
func Aggregate(runs []*gh.CheckRun, status *gh.CombinedStatus) (string, string) {
	var failed []string
	pending := false
	for _, r := range runs {
		switch {
		case r.GetStatus() != "completed":
			pending = true
		case slices.Contains([]string{"failure", "cancelled", "timed_out", "action_required"}, r.GetConclusion()):
			failed = append(failed, r.GetName()+": "+r.GetConclusion())
		}
	}
	statuses := status.Statuses
	for _, s := range statuses {
		switch s.GetState() {
		case "failure", "error":
			failed = append(failed, s.GetContext()+": "+s.GetDescription())
		case "pending":
			pending = true
		}
	}
	switch {
	case len(failed) > 0:
		return CIFailure, strings.Join(failed, "\n")
	case pending:
		return CIPending, ""
	case len(runs) == 0 && len(statuses) == 0:
		return CINone, ""
	}
	return CISuccess, ""
}
