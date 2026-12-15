package gh

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// PR is a pull request with its review and check state.
type PR struct {
	Root           string // repository it belongs to (set by the UI)
	Number         int
	Title          string
	Branch, Base   string
	Author         string
	State          string // OPEN | MERGED | CLOSED
	Draft          bool
	URL            string
	HeadSHA        string
	Created        time.Time
	Updated        time.Time
	Merged         time.Time
	Mergeable      string // MERGEABLE | CONFLICTING | UNKNOWN
	MergeState     string // CLEAN | BEHIND | DIRTY | BLOCKED | UNSTABLE | DRAFT | HAS_HOOKS | UNKNOWN
	ReviewDecision string // APPROVED | CHANGES_REQUESTED | REVIEW_REQUIRED | ""
	Requested      []string
	RequestedAt    time.Time
	Approvals      int
	ApprovedBy     []string
	Checks         []Check
}

// Check is one check run or status context.
type Check struct {
	Name       string
	Status     string // QUEUED | IN_PROGRESS | COMPLETED (status contexts map to these)
	Conclusion string // SUCCESS | FAILURE | ... ; empty while running
	Started    time.Time
	Completed  time.Time
}

// Passed / failed / running counts.
func (p PR) CheckCounts() (pass, fail, running, total int) {
	for _, c := range p.Checks {
		total++
		switch {
		case c.Status != "COMPLETED":
			running++
		case c.Conclusion == "SUCCESS" || c.Conclusion == "NEUTRAL" || c.Conclusion == "SKIPPED":
			pass++
		default:
			fail++
		}
	}
	return
}

// Run is a workflow run.
type Run struct {
	Root       string // repository it belongs to (set by the UI)
	ID         int64
	Number     int
	Name       string // workflow name
	File       string // ci.yml
	Branch     string
	Event      string
	Status     string // queued | in_progress | completed | waiting | requested | pending
	Conclusion string // success | failure | cancelled | ...
	SHA        string
	Actor      string
	URL        string
	Created    time.Time
	Started    time.Time
	Updated    time.Time
	PRs        []int
	Jobs       []Job // filled for interesting runs
}

// Job is one job of a run.
type Job struct {
	ID         int64
	Name       string
	Status     string
	Conclusion string
	Started    time.Time
	Completed  time.Time
	Steps      []Step
	URL        string
}

// Step of a job.
type Step struct {
	Number     int
	Name       string
	Status     string
	Conclusion string
	Started    time.Time
	Completed  time.Time
}

// FeedItem is one line of the GitHub event feed.
type FeedItem struct {
	When time.Time
	Text string
	Bad  bool // conflicts, failures
}

// Snapshot is everything one poll produced.
type Snapshot struct {
	At        time.Time
	Viewer    string
	PRs       []PR
	Runs      []Run
	Feed      []FeedItem
	Rate      RateLimit
	Minutes   Minutes
	MinutesAt time.Time
	Calls     int // REST + GraphQL requests this poll (304s included)
	Err       error
}

const prQuery = `query($owner:String!,$name:String!){
  viewer{login}
  repository(owner:$owner,name:$name){
    pullRequests(first:30, orderBy:{field:UPDATED_AT,direction:DESC}, states:[OPEN,MERGED]){ nodes{
      number title isDraft state url createdAt updatedAt mergedAt headRefName baseRefName headRefOid
      author{login} mergeable mergeStateStatus reviewDecision
      timelineItems(last:5, itemTypes:[REVIEW_REQUESTED_EVENT]){nodes{... on ReviewRequestedEvent{createdAt}}}
      reviewRequests(first:10){nodes{requestedReviewer{... on User{login} ... on Team{slug organization{login}}}}}
      latestReviews(first:10){nodes{state author{login}}}
      commits(last:1){nodes{commit{statusCheckRollup{contexts(first:50){nodes{
        __typename
        ... on CheckRun{name status conclusion startedAt completedAt}
        ... on StatusContext{context state createdAt}
      }}}}}}
    }}
  }
}`

// PollPRs runs the GraphQL query.
func (c *Client) PollPRs(ctx context.Context) (viewer string, prs []PR, err error) {
	var data struct {
		Viewer     struct{ Login string } `json:"viewer"`
		Repository struct {
			PullRequests struct {
				Nodes []struct {
					Number         int       `json:"number"`
					Title          string    `json:"title"`
					IsDraft        bool      `json:"isDraft"`
					State          string    `json:"state"`
					URL            string    `json:"url"`
					CreatedAt      time.Time `json:"createdAt"`
					UpdatedAt      time.Time `json:"updatedAt"`
					MergedAt       time.Time `json:"mergedAt"`
					HeadRefName    string    `json:"headRefName"`
					BaseRefName    string    `json:"baseRefName"`
					HeadRefOid     string    `json:"headRefOid"`
					Author         struct{ Login string }
					Mergeable      string `json:"mergeable"`
					MergeState     string `json:"mergeStateStatus"`
					ReviewDecision string `json:"reviewDecision"`
					TimelineItems  struct {
						Nodes []struct {
							CreatedAt time.Time `json:"createdAt"`
						}
					} `json:"timelineItems"`
					ReviewRequests struct {
						Nodes []struct {
							RequestedReviewer struct {
								Login        string `json:"login"`
								Slug         string `json:"slug"`
								Organization struct{ Login string }
							} `json:"requestedReviewer"`
						}
					} `json:"reviewRequests"`
					LatestReviews struct {
						Nodes []struct {
							State  string `json:"state"`
							Author struct{ Login string }
						}
					} `json:"latestReviews"`
					Commits struct {
						Nodes []struct {
							Commit struct {
								StatusCheckRollup *struct {
									Contexts struct {
										Nodes []struct {
											Typename    string    `json:"__typename"`
											Name        string    `json:"name"`
											Status      string    `json:"status"`
											Conclusion  string    `json:"conclusion"`
											StartedAt   time.Time `json:"startedAt"`
											CompletedAt time.Time `json:"completedAt"`
											Context     string    `json:"context"`
											State       string    `json:"state"`
											CreatedAt   time.Time `json:"createdAt"`
										}
									}
								} `json:"statusCheckRollup"`
							}
						}
					} `json:"commits"`
				}
			} `json:"pullRequests"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, prQuery, map[string]any{"owner": c.Owner, "name": c.Name}, &data); err != nil {
		return "", nil, err
	}
	for _, n := range data.Repository.PullRequests.Nodes {
		p := PR{
			Number: n.Number, Title: n.Title, Branch: n.HeadRefName, Base: n.BaseRefName,
			Author: n.Author.Login, State: n.State, Draft: n.IsDraft, URL: n.URL, HeadSHA: n.HeadRefOid,
			Created: n.CreatedAt, Updated: n.UpdatedAt, Merged: n.MergedAt,
			Mergeable: n.Mergeable, MergeState: n.MergeState, ReviewDecision: n.ReviewDecision,
		}
		for _, t := range n.TimelineItems.Nodes {
			if t.CreatedAt.After(p.RequestedAt) {
				p.RequestedAt = t.CreatedAt
			}
		}
		for _, r := range n.ReviewRequests.Nodes {
			rr := r.RequestedReviewer
			if rr.Login != "" {
				p.Requested = append(p.Requested, "@"+rr.Login)
			} else if rr.Slug != "" {
				p.Requested = append(p.Requested, "@"+rr.Organization.Login+"/"+rr.Slug)
			}
		}
		for _, r := range n.LatestReviews.Nodes {
			if r.State == "APPROVED" {
				p.Approvals++
				p.ApprovedBy = append(p.ApprovedBy, "@"+r.Author.Login)
			}
		}
		for _, cm := range n.Commits.Nodes {
			if cm.Commit.StatusCheckRollup == nil {
				continue
			}
			for _, ctxn := range cm.Commit.StatusCheckRollup.Contexts.Nodes {
				if ctxn.Typename == "CheckRun" {
					p.Checks = append(p.Checks, Check{Name: ctxn.Name, Status: ctxn.Status, Conclusion: ctxn.Conclusion, Started: ctxn.StartedAt, Completed: ctxn.CompletedAt})
				} else {
					ch := Check{Name: ctxn.Context, Started: ctxn.CreatedAt, Status: "COMPLETED"}
					switch ctxn.State {
					case "PENDING", "EXPECTED":
						ch.Status = "IN_PROGRESS"
					case "SUCCESS":
						ch.Conclusion = "SUCCESS"
					default:
						ch.Conclusion = "FAILURE"
					}
					p.Checks = append(p.Checks, ch)
				}
			}
		}
		prs = append(prs, p)
	}
	return data.Viewer.Login, prs, nil
}

type restRun struct {
	ID           int64     `json:"id"`
	RunNumber    int       `json:"run_number"`
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	HeadBranch   string    `json:"head_branch"`
	Event        string    `json:"event"`
	Status       string    `json:"status"`
	Conclusion   string    `json:"conclusion"`
	HeadSHA      string    `json:"head_sha"`
	HTMLURL      string    `json:"html_url"`
	CreatedAt    time.Time `json:"created_at"`
	RunStartedAt time.Time `json:"run_started_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	Actor        struct {
		Login string `json:"login"`
	} `json:"triggering_actor"`
	PullRequests []struct {
		Number int `json:"number"`
	} `json:"pull_requests"`
}

// PollRuns lists recent workflow runs (ETag-cached).
func (c *Client) PollRuns(ctx context.Context) ([]Run, bool, error) {
	b, changed, err := c.get(ctx, c.repoPath("/actions/runs?per_page=80"))
	if err != nil {
		return nil, false, err
	}
	var data struct {
		Runs []restRun `json:"workflow_runs"`
	}
	if err := json.Unmarshal(b, &data); err != nil {
		return nil, false, err
	}
	runs := make([]Run, 0, len(data.Runs))
	for _, r := range data.Runs {
		run := Run{
			ID: r.ID, Number: r.RunNumber, Name: r.Name, File: lastPath(r.Path), Branch: r.HeadBranch,
			Event: r.Event, Status: r.Status, Conclusion: r.Conclusion, SHA: r.HeadSHA, Actor: r.Actor.Login,
			URL: r.HTMLURL, Created: r.CreatedAt, Started: r.RunStartedAt, Updated: r.UpdatedAt,
		}
		for _, p := range r.PullRequests {
			run.PRs = append(run.PRs, p.Number)
		}
		runs = append(runs, run)
	}
	return runs, changed, nil
}

func lastPath(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		p = p[i+1:]
	}
	if i := strings.IndexByte(p, '@'); i >= 0 {
		p = p[:i]
	}
	return p
}

// Jobs lists the jobs (with steps) of a run (ETag-cached).
func (c *Client) Jobs(ctx context.Context, runID int64) ([]Job, error) {
	b, _, err := c.get(ctx, c.repoPath(fmt.Sprintf("/actions/runs/%d/jobs?per_page=50", runID)))
	if err != nil {
		return nil, err
	}
	var data struct {
		Jobs []struct {
			ID          int64     `json:"id"`
			Name        string    `json:"name"`
			Status      string    `json:"status"`
			Conclusion  string    `json:"conclusion"`
			StartedAt   time.Time `json:"started_at"`
			CompletedAt time.Time `json:"completed_at"`
			HTMLURL     string    `json:"html_url"`
			Steps       []struct {
				Number      int       `json:"number"`
				Name        string    `json:"name"`
				Status      string    `json:"status"`
				Conclusion  string    `json:"conclusion"`
				StartedAt   time.Time `json:"started_at"`
				CompletedAt time.Time `json:"completed_at"`
			} `json:"steps"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(b, &data); err != nil {
		return nil, err
	}
	var jobs []Job
	for _, j := range data.Jobs {
		job := Job{ID: j.ID, Name: j.Name, Status: j.Status, Conclusion: j.Conclusion, Started: j.StartedAt, Completed: j.CompletedAt, URL: j.HTMLURL}
		for _, s := range j.Steps {
			job.Steps = append(job.Steps, Step{Number: s.Number, Name: s.Name, Status: s.Status, Conclusion: s.Conclusion, Started: s.StartedAt, Completed: s.CompletedAt})
		}
		jobs = append(jobs, job)
	}
	sort.SliceStable(jobs, func(i, k int) bool {
		a, b := jobs[i].Started, jobs[k].Started
		if a.IsZero() != b.IsZero() {
			return !a.IsZero()
		}
		return a.Before(b)
	})
	return jobs, nil
}

// PollFeed reads the repository event feed (ETag-cached).
func (c *Client) PollFeed(ctx context.Context, branchPR map[string]int) ([]FeedItem, error) {
	b, _, err := c.get(ctx, c.repoPath("/events?per_page=40"))
	if err != nil {
		return nil, err
	}
	var evs []struct {
		Type      string    `json:"type"`
		CreatedAt time.Time `json:"created_at"`
		Actor     struct {
			Login string `json:"login"`
		} `json:"actor"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(b, &evs); err != nil {
		return nil, err
	}
	var feed []FeedItem
	for _, e := range evs {
		var p struct {
			Action      string `json:"action"`
			Ref         string `json:"ref"`
			RefType     string `json:"ref_type"`
			Size        int    `json:"size"`
			Commits     []any  `json:"commits"`
			Number      int    `json:"number"`
			PullRequest struct {
				Number int  `json:"number"`
				Merged bool `json:"merged"`
				Draft  bool `json:"draft"`
				Base   struct {
					Ref string `json:"ref"`
				} `json:"base"`
			} `json:"pull_request"`
			Review struct {
				State string `json:"state"`
			} `json:"review"`
			Issue struct {
				Number int `json:"number"`
			} `json:"issue"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		who := "@" + e.Actor.Login
		var text string
		switch e.Type {
		case "PushEvent":
			br := strings.TrimPrefix(p.Ref, "refs/heads/")
			n := p.Size
			if n == 0 {
				n = len(p.Commits)
			}
			if pr, ok := branchPR[br]; ok {
				text = fmt.Sprintf("#%d %s pushed (%s)", pr, plural(n, "commit"), who)
			} else {
				text = fmt.Sprintf("%s %s pushed (%s)", br, plural(n, "commit"), who)
			}
		case "PullRequestEvent":
			num := p.PullRequest.Number
			switch {
			case p.Action == "closed" && p.PullRequest.Merged:
				text = fmt.Sprintf("%s ← #%d merged", p.PullRequest.Base.Ref, num)
			case p.Action == "opened" && p.PullRequest.Draft:
				text = fmt.Sprintf("#%d draft opened by %s", num, who)
			case p.Action == "opened", p.Action == "closed", p.Action == "reopened", p.Action == "ready_for_review":
				text = fmt.Sprintf("#%d %s by %s", num, strings.ReplaceAll(p.Action, "_", " "), who)
			}
		case "PullRequestReviewEvent":
			num := p.PullRequest.Number
			switch strings.ToLower(p.Review.State) {
			case "approved":
				text = fmt.Sprintf("#%d approved by %s", num, who)
			case "changes_requested":
				text = fmt.Sprintf("#%d changes requested by %s", num, who)
			default:
				text = fmt.Sprintf("#%d reviewed by %s", num, who)
			}
		case "PullRequestReviewCommentEvent":
			text = fmt.Sprintf("#%d review comment by %s", p.PullRequest.Number, who)
		case "IssueCommentEvent":
			text = fmt.Sprintf("#%d comment by %s", p.Issue.Number, who)
		case "CreateEvent":
			if p.RefType == "branch" {
				text = fmt.Sprintf("branch %s created by %s", p.Ref, who)
			}
		case "DeleteEvent":
			if p.RefType == "branch" {
				text = fmt.Sprintf("branch %s deleted by %s", p.Ref, who)
			}
		}
		if text != "" {
			feed = append(feed, FeedItem{When: e.CreatedAt, Text: text})
		}
	}
	return feed, nil
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return fmt.Sprintf("%d %ss", n, w)
}

// Poll does one full sync. prev lets it skip GraphQL when nothing moved.
func (c *Client) Poll(ctx context.Context, prev *Snapshot, branchPR map[string]int, jobsFor func([]Run) []int64) Snapshot {
	s := Snapshot{At: time.Now()}
	runs, runsChanged, err := c.PollRuns(ctx)
	s.Calls++
	if err != nil {
		s.Err = err
	}
	_, pullsChanged, perr := c.get(ctx, c.repoPath("/pulls?state=all&sort=updated&direction=desc&per_page=30"))
	s.Calls++
	if perr != nil && s.Err == nil {
		s.Err = perr
	}
	needGraph := prev == nil || prev.PRs == nil || runsChanged || pullsChanged || anyPending(prev) || prev.Err != nil
	if prev != nil && !needGraph {
		s.Viewer, s.PRs = prev.Viewer, prev.PRs
	} else {
		v, prs, err := c.PollPRs(ctx)
		s.Calls++
		if err != nil {
			if s.Err == nil {
				s.Err = err
			}
			if prev != nil {
				s.Viewer, s.PRs = prev.Viewer, prev.PRs
			}
		} else {
			s.Viewer, s.PRs = v, prs
		}
	}
	if runs == nil && prev != nil {
		runs = prev.Runs
	}
	if jobsFor != nil {
		want := map[int64]bool{}
		for _, id := range jobsFor(runs) {
			want[id] = true
		}
		for i := range runs {
			if want[runs[i].ID] {
				if jobs, err := c.Jobs(ctx, runs[i].ID); err == nil {
					runs[i].Jobs = jobs
				}
				s.Calls++
			}
		}
	}
	s.Runs = runs
	if bp := branchPR; bp != nil {
		for _, p := range s.PRs {
			bp[p.Branch] = p.Number
		}
		if feed, err := c.PollFeed(ctx, bp); err == nil {
			s.Feed = feed
		} else if prev != nil {
			s.Feed = prev.Feed
		}
		s.Calls++
	}
	if prev == nil || time.Since(prev.MinutesAt) > 10*time.Minute {
		s.Minutes, s.MinutesAt = c.ActionsMinutes(ctx), time.Now()
	} else {
		s.Minutes, s.MinutesAt = prev.Minutes, prev.MinutesAt
	}
	s.Rate = c.RateNow()
	return s
}

// anyPending: keep refreshing PR details while checks run or mergeability is
// still being computed (those don't change the REST ETags).
func anyPending(s *Snapshot) bool {
	for _, p := range s.PRs {
		if p.State != "OPEN" {
			continue
		}
		if p.Mergeable == "UNKNOWN" {
			return true
		}
		for _, c := range p.Checks {
			if c.Status != "COMPLETED" {
				return true
			}
		}
	}
	return false
}

var (
	reLogTS   = regexp.MustCompile(`^\d{4}-\d\d-\d\dT[\d:.]+Z ?`)
	reExit    = regexp.MustCompile(`Process completed with exit code (\d+)`)
	reFailing = regexp.MustCompile(`(?i)(\bFAIL\b|✗|✕|\berror\b|--- FAIL|panic:|●|AssertionError|expected|Traceback|exit code)`)
	reSummary = regexp.MustCompile(`(?i)^(Tests?:|Test Files|FAIL\s+\S+\s+\d|ok\s|=+ .*(failed|passed))`)
)

// Failure is what the failure pane shows for one failed job.
type Failure struct {
	Job      string
	Step     string
	ExitCode string
	Lines    []string // the interesting tail of the failing step
	Summary  string
	Full     string // whole cleaned log
}

// ExtractFailure pulls the failing step's useful lines out of a job log.
func ExtractFailure(job Job, log string) Failure {
	f := Failure{Job: job.Name}
	for _, s := range job.Steps {
		if s.Conclusion == "failure" {
			f.Step = s.Name
			break
		}
	}
	var clean []string
	for _, l := range strings.Split(strings.ReplaceAll(log, "\r", ""), "\n") {
		clean = append(clean, reLogTS.ReplaceAllString(l, ""))
	}
	f.Full = strings.Join(clean, "\n")
	// Isolate the failing step: the last ##[group]Run section before ##[error].
	end := len(clean)
	for i, l := range clean {
		if m := reExit.FindStringSubmatch(l); m != nil {
			f.ExitCode = m[1]
			end = i
			break
		}
	}
	start := 0
	for i := end - 1; i >= 0; i-- {
		if strings.HasPrefix(clean[i], "##[group]Run ") {
			start = i
			break
		}
	}
	section := clean[start:end]
	first := -1
	for i, l := range section {
		if strings.HasPrefix(l, "##[") {
			continue
		}
		if reFailing.MatchString(l) {
			first = i
			break
		}
	}
	if first < 0 {
		first = len(section) - 12
		if first < 0 {
			first = 0
		}
	}
	for _, l := range section[first:] {
		if strings.HasPrefix(l, "##[") {
			continue
		}
		if reSummary.MatchString(strings.TrimSpace(l)) {
			f.Summary = strings.TrimSpace(l)
		}
		if len(f.Lines) < 14 && strings.TrimSpace(l) != "" {
			f.Lines = append(f.Lines, l)
		}
	}
	return f
}
