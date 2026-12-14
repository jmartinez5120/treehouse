// Package gh talks to GitHub with the token from `gh auth token`: REST with
// ETag caching for polling (304s don't count against the rate limit) and one
// GraphQL query for PR reviews, mergeability and check rollups.
package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client is a small GitHub API client.
type Client struct {
	Owner, Name string
	Host        string // github.com or GHE host
	apiBase     string
	token       string
	http        *http.Client

	mu    sync.Mutex
	cache map[string]cached
	Rate  RateLimit
}

type cached struct {
	etag string
	body []byte
}

// RateLimit from the last response headers.
type RateLimit struct {
	Limit, Remaining int
	Reset            time.Time
}

var reRemote = regexp.MustCompile(`^(?:https?://|ssh://)?(?:[^@/]+@)?([^/:]+)(?::\d+)?[/:]([^/]+)/([^/]+?)(?:\.git)?/?$`)

// ParseRemote extracts host, owner and repo from a git remote URL.
func ParseRemote(u string) (host, owner, name string, ok bool) {
	m := reRemote.FindStringSubmatch(strings.TrimSpace(u))
	if m == nil {
		return "", "", "", false
	}
	host = m[1]
	if host == "ssh.github.com" {
		host = "github.com"
	}
	return host, m[2], m[3], true
}

// New builds a client for a remote URL. It fails when gh is missing or not
// logged in; the TUI then runs without GitHub.
func New(remoteURL string) (*Client, error) {
	host, owner, name, ok := ParseRemote(remoteURL)
	if !ok {
		if remoteURL == "" {
			return nil, fmt.Errorf("no remote")
		}
		return nil, fmt.Errorf("remote %q is not a GitHub URL", remoteURL)
	}
	out, err := exec.Command("gh", "auth", "token", "--hostname", host).Output()
	if err != nil {
		return nil, errors.New("gh not signed in (run: gh auth login)")
	}
	c := &Client{
		Owner: owner, Name: name, Host: host,
		token: strings.TrimSpace(string(out)),
		http:  &http.Client{Timeout: 30 * time.Second},
		cache: map[string]cached{},
	}
	if host == "github.com" {
		c.apiBase = "https://api.github.com"
	} else {
		c.apiBase = "https://" + host + "/api/v3"
	}
	return c, nil
}

// Slug is owner/name.
func (c *Client) Slug() string { return c.Owner + "/" + c.Name }

func (c *Client) repoPath(p string) string {
	return "/repos/" + c.Owner + "/" + c.Name + p
}

// get fetches a REST path with ETag caching. changed=false on 304.
func (c *Client) get(ctx context.Context, path string) (body []byte, changed bool, err error) {
	u := c.apiBase + path
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	c.mu.Lock()
	prev, has := c.cache[u]
	c.mu.Unlock()
	if has && prev.etag != "" {
		req.Header.Set("If-None-Match", prev.etag)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	c.noteRate(resp)
	if resp.StatusCode == http.StatusNotModified && has {
		return prev.body, false, nil
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, false, err
	}
	if resp.StatusCode >= 300 {
		return nil, false, apiError(resp.StatusCode, b)
	}
	c.mu.Lock()
	c.cache[u] = cached{etag: resp.Header.Get("ETag"), body: b}
	c.mu.Unlock()
	return b, true, nil
}

func (c *Client) send(ctx context.Context, method, path string, payload any) ([]byte, error) {
	var rd io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		rd = bytes.NewReader(b)
	}
	u := path
	if !strings.HasPrefix(u, "http") {
		u = c.apiBase + path
	}
	req, _ := http.NewRequestWithContext(ctx, method, u, rd)
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	c.noteRate(resp)
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return b, apiError(resp.StatusCode, b)
	}
	return b, nil
}

func apiError(code int, b []byte) error {
	var m struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(b, &m)
	if m.Message == "" {
		m.Message = http.StatusText(code)
	}
	return fmt.Errorf("github %d: %s", code, m.Message)
}

func (c *Client) noteRate(resp *http.Response) {
	if resp.Header.Get("X-RateLimit-Resource") == "graphql" {
		return
	}
	lim, err1 := strconv.Atoi(resp.Header.Get("X-RateLimit-Limit"))
	rem, err2 := strconv.Atoi(resp.Header.Get("X-RateLimit-Remaining"))
	rst, err3 := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64)
	if err1 == nil && err2 == nil && err3 == nil {
		c.mu.Lock()
		c.Rate = RateLimit{Limit: lim, Remaining: rem, Reset: time.Unix(rst, 0)}
		c.mu.Unlock()
	}
}

// RateNow returns the latest rate limit seen.
func (c *Client) RateNow() RateLimit {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Rate
}

func (c *Client) graphql(ctx context.Context, q string, vars map[string]any, out any) error {
	u := c.apiBase + "/graphql"
	if c.Host != "github.com" {
		u = "https://" + c.Host + "/api/graphql"
	}
	b, err := c.send(ctx, "POST", u, map[string]any{"query": q, "variables": vars})
	if err != nil {
		return err
	}
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return err
	}
	if len(env.Errors) > 0 && len(env.Data) == 0 {
		return errors.New(env.Errors[0].Message)
	}
	return json.Unmarshal(env.Data, out)
}

// RerunFailed re-runs the failed jobs of a workflow run.
func (c *Client) RerunFailed(ctx context.Context, runID int64) error {
	_, err := c.send(ctx, "POST", c.repoPath(fmt.Sprintf("/actions/runs/%d/rerun-failed-jobs", runID)), nil)
	return err
}

// RequestReview asks a user (or org/team) to review a PR.
func (c *Client) RequestReview(ctx context.Context, number int, who string) error {
	who = strings.TrimPrefix(strings.TrimSpace(who), "@")
	payload := map[string]any{"reviewers": []string{who}}
	if i := strings.IndexByte(who, '/'); i >= 0 {
		payload = map[string]any{"team_reviewers": []string{who[i+1:]}}
	}
	_, err := c.send(ctx, "POST", c.repoPath(fmt.Sprintf("/pulls/%d/requested_reviewers", number)), payload)
	return err
}

// CreatePR opens a pull request; returns its number.
func (c *Client) CreatePR(ctx context.Context, head, base, title, body string, draft bool) (int, error) {
	b, err := c.send(ctx, "POST", c.repoPath("/pulls"), map[string]any{
		"head": head, "base": base, "title": title, "body": body, "draft": draft,
	})
	if err != nil {
		return 0, err
	}
	var pr struct {
		Number int `json:"number"`
	}
	_ = json.Unmarshal(b, &pr)
	return pr.Number, nil
}

// JobLog downloads the plain-text log of a finished job.
func (c *Client) JobLog(ctx context.Context, jobID int64) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", c.apiBase+c.repoPath(fmt.Sprintf("/actions/jobs/%d/logs", jobID)), nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		return "", apiError(resp.StatusCode, b)
	}
	return string(b), nil
}

// Minutes is Actions usage for the billing period, if the token can see it.
type Minutes struct {
	Used, Included int
	OK             bool
}

// ActionsMinutes tries the owner's billing endpoint (user or org).
func (c *Client) ActionsMinutes(ctx context.Context) Minutes {
	for _, p := range []string{"/orgs/" + c.Owner + "/settings/billing/actions", "/users/" + c.Owner + "/settings/billing/actions"} {
		b, _, err := c.get(ctx, p)
		if err != nil {
			continue
		}
		var m struct {
			Used     float64 `json:"total_minutes_used"`
			Included float64 `json:"included_minutes"`
		}
		if json.Unmarshal(b, &m) == nil {
			return Minutes{Used: int(m.Used), Included: int(m.Included), OK: true}
		}
	}
	return Minutes{}
}

// HTMLURL builds a web URL in the repo.
func (c *Client) HTMLURL(p string) string {
	return "https://" + c.Host + "/" + c.Owner + "/" + c.Name + p
}

func esc(s string) string { return url.PathEscape(s) }
