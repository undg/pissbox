package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// DraftAction selects one pending inline thread or reply, never a published comment.
type DraftAction struct {
	Kind     string `json:"kind"`
	Body     string `json:"body"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Side     string `json:"side,omitempty"`
	ThreadID string `json:"threadId,omitempty"`
}

type draftActionResult struct {
	Index  int    `json:"index"`
	Status string `json:"status"`
	ID     string `json:"id,omitempty"`
	URL    string `json:"url,omitempty"`
}

type draftResult struct {
	ReviewID      string              `json:"reviewId,omitempty"`
	ReviewOutcome string              `json:"reviewOutcome"`
	Actions       []draftActionResult `json:"actions"`
	Complete      bool                `json:"complete"`
	BrowserOpened bool                `json:"browserOpened"`
	Error         string              `json:"error,omitempty"`
	BrowserError  string              `json:"browserError,omitempty"`
	ObservedHead  string              `json:"observedHead,omitempty"`
}

var headPattern = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
var nodePattern = regexp.MustCompile(`^[A-Za-z0-9_+/=-]{1,256}$`)

func validateDraft(r Request) error {
	if !headPattern.MatchString(r.ExpectedHead) || !headPattern.MatchString(r.ExpectedBase) || len(r.Actions) == 0 || len(r.Actions) > 10 {
		return errors.New("draft requires expectedHead and expectedBase (40 hex characters each) and 1..10 actions")
	}
	if r.State != "" || r.Kind != "" || r.Cursor != "" || r.Page != 0 || r.Limit != 0 || r.Offset != 0 {
		return errors.New("unsupported draft parameters")
	}
	total := 0
	for _, a := range r.Actions {
		total += len(a.Body)
		if strings.TrimSpace(a.Body) == "" || !utf8.ValidString(a.Body) || strings.ContainsRune(a.Body, 0) || len(a.Body) > 6000 {
			return errors.New("draft body must be nonempty UTF-8 text of at most 6000 bytes without NUL")
		}
		switch a.Kind {
		case "thread":
			if a.Path == "" || len(a.Path) > 1024 || strings.ContainsAny(a.Path, "\x00\r\n") || a.Line < 1 || a.Line > 2147483647 || (a.Side != "LEFT" && a.Side != "RIGHT") || a.ThreadID != "" {
				return errors.New("thread requires path, positive line and LEFT/RIGHT side; no threadId")
			}
		case "reply":
			if !nodePattern.MatchString(a.ThreadID) || a.Path != "" || a.Line != 0 || a.Side != "" {
				return errors.New("reply requires a GraphQL threadId; no path/line/side")
			}
		default:
			return errors.New("draft kind must be thread or reply")
		}
	}
	encoded, _ := json.Marshal(r)
	if total > 12000 || len(encoded) > 24000 {
		return errors.New("draft request too large; limit total bodies to 12000 bytes and encoded inputs to 24 KiB")
	}
	return nil
}

const draftSnapshotQuery = `query($owner:String!,$name:String!,$number:Int!) {
 viewer { login }
 repository(owner:$owner,name:$name) { pullRequest(number:$number) {
 id state headRefOid baseRefOid
 reviews(first:100,states:[PENDING]) { nodes { id state author { login } commit { oid } } pageInfo { hasNextPage } }
 reviewThreads(first:100) { nodes { id path line diffSide isOutdated
 comments(first:100) { nodes { id body author { login } } pageInfo { hasNextPage } }
 } pageInfo { hasNextPage } }
 } }
}`

type draftComment struct {
	ID     string `json:"id"`
	Body   string `json:"body"`
	Author actor  `json:"author"`
}

type pendingReview struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Author actor  `json:"author"`
	Commit struct {
		OID string `json:"oid"`
	} `json:"commit"`
}

type draftThread struct {
	ID       string                   `json:"id"`
	Path     string                   `json:"path"`
	Line     int                      `json:"line"`
	Side     string                   `json:"diffSide"`
	Outdated bool                     `json:"isOutdated"`
	Comments connection[draftComment] `json:"comments"`
}

type draftPR struct {
	ID      string                    `json:"id"`
	State   string                    `json:"state"`
	Head    string                    `json:"headRefOid"`
	Base    string                    `json:"baseRefOid"`
	Reviews connection[pendingReview] `json:"reviews"`
	Threads connection[draftThread]   `json:"reviewThreads"`
}

// Fixed queries and typed variables prevent repository text from changing operations.
func draftGraphQL(ctx context.Context, query string, variables map[string]any, dest any) error {
	payload, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return errors.New("invalid draft variables")
	}
	data, err := runInput(ctx, payload, nil, "api", "--hostname", "github.com", "graphql", "--input", "-")
	if err != nil {
		return err
	}
	var envelope struct {
		Data   json.RawMessage   `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(data, &envelope) != nil || len(envelope.Errors) != 0 || len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return errors.New("GitHub draft query failed or returned incomplete data; check host gh permissions")
	}
	if json.Unmarshal(envelope.Data, dest) != nil {
		return errors.New("invalid GitHub draft response")
	}
	return nil
}

func draftSnapshot(ctx context.Context, r Request) (*draftPR, string, error) {
	parts := strings.SplitN(r.Repo, "/", 2)
	var response struct {
		Viewer     actor `json:"viewer"`
		Repository struct {
			PR *draftPR `json:"pullRequest"`
		} `json:"repository"`
	}
	err := draftGraphQL(ctx, draftSnapshotQuery, map[string]any{"owner": parts[0], "name": parts[1], "number": r.Number}, &response)
	if err != nil {
		return nil, "", err
	}
	pr := response.Repository.PR
	if pr == nil || !nodePattern.MatchString(pr.ID) || !headPattern.MatchString(pr.Head) || !headPattern.MatchString(pr.Base) || response.Viewer.Login == "" || pr.Reviews.Nodes == nil || pr.Threads.Nodes == nil {
		return nil, "", errors.New("incomplete PR draft snapshot")
	}
	if pr.State != "OPEN" || !strings.EqualFold(pr.Head, r.ExpectedHead) || !strings.EqualFold(pr.Base, r.ExpectedBase) {
		return pr, "", errors.New("PR is not open or head/base changed; no further writes")
	}
	if pr.Reviews.PageInfo.HasNextPage || pr.Threads.PageInfo.HasNextPage {
		return pr, "", errors.New("draft checks exceed 100 reviews/threads; cannot safely write")
	}
	for _, t := range pr.Threads.Nodes {
		if t.ID == "" || t.Comments.Nodes == nil || t.Comments.PageInfo.HasNextPage {
			return pr, "", errors.New("incomplete thread comments or more than 100 comments; cannot safely write")
		}
	}
	pending := ""
	for _, review := range pr.Reviews.Nodes {
		if review.Author.Login != response.Viewer.Login {
			continue
		}
		if !nodePattern.MatchString(review.ID) || review.State != "PENDING" || !strings.EqualFold(review.Commit.OID, r.ExpectedHead) || pending != "" {
			return pr, "", errors.New("ambiguous pending review or review belongs to another commit; preserve it and reconcile in GitHub")
		}
		pending = review.ID
	}
	return pr, pending, nil
}

func checkDraftTargets(pr *draftPR, actions []DraftAction) error {
	for i, a := range actions {
		for j := 0; j < i; j++ {
			b := actions[j]
			if a.Kind == b.Kind && a.Path == b.Path && a.Line == b.Line && a.Side == b.Side && a.ThreadID == b.ThreadID && strings.TrimSpace(a.Body) == strings.TrimSpace(b.Body) {
				return errors.New("duplicate actions in draft request")
			}
		}
		found := false
		for _, t := range pr.Threads.Nodes {
			target := a.Kind == "reply" && a.ThreadID == t.ID
			if target {
				found = true
				if t.Outdated {
					return errors.New("reply target is outdated; clarify target before writing")
				}
			}
			if target || (a.Kind == "thread" && !t.Outdated && t.Path == a.Path && t.Line == a.Line && t.Side == a.Side) {
				for _, c := range t.Comments.Nodes {
					if strings.TrimSpace(c.Body) == strings.TrimSpace(a.Body) {
						return errors.New("possible duplicate comment; reconcile in GitHub before writing")
					}
				}
			}
		}
		if a.Kind == "reply" && !found {
			return errors.New("reply thread does not belong to this PR or is inaccessible")
		}
	}
	return nil
}

var hunkPattern = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// Only changed lines qualify. Missing/truncated/binary patches fail closed.
func patchHasLine(patch string, line int, side string) bool {
	old, next := 0, 0
	active := false
	for _, text := range strings.Split(patch, "\n") {
		if m := hunkPattern.FindStringSubmatch(text); m != nil {
			old, _ = strconv.Atoi(m[1])
			next, _ = strconv.Atoi(m[3])
			active = true
			continue
		}
		if !active || text == "" {
			continue
		}
		switch text[0] {
		case '-':
			if side == "LEFT" && old == line {
				return true
			}
			old++
		case '+':
			if side == "RIGHT" && next == line {
				return true
			}
			next++
		case ' ':
			old++
			next++
		case '\\':
		default:
			active = false
		}
	}
	return false
}

func checkDraftLines(ctx context.Context, r Request) error {
	hasThread := false
	for _, a := range r.Actions {
		hasThread = hasThread || a.Kind == "thread"
	}
	if !hasThread {
		return nil
	}
	endpoint := fmt.Sprintf("repos/%s/pulls/%d/files?per_page=100&page=1", r.Repo, r.Number)
	data, err := run(ctx, "api", "--hostname", "github.com", "--method", "GET", endpoint)
	if err != nil {
		return err
	}
	var files []struct {
		Filename string `json:"filename"`
		Patch    string `json:"patch"`
	}
	if json.Unmarshal(data, &files) != nil || files == nil || len(files) >= 100 {
		return errors.New("missing or oversized changed-file list; cannot safely validate draft lines")
	}
	for _, a := range r.Actions {
		if a.Kind != "thread" {
			continue
		}
		valid := false
		for _, f := range files {
			if f.Filename == a.Path && patchHasLine(f.Patch, a.Line, a.Side) {
				valid = true
			}
		}
		if !valid {
			return errors.New("thread target is not a verifiable changed line in the current PR diff")
		}
	}
	return nil
}

const createDraftReview = `mutation($input:AddPullRequestReviewInput!) { addPullRequestReview(input:$input) { pullRequestReview { id state commit { oid } } } }`
const createDraftThread = `mutation($input:AddPullRequestReviewThreadInput!) { addPullRequestReviewThread(input:$input) { thread { id comments(first:1) { nodes { id url pullRequestReview { id state } } } } } }`
const createDraftReply = `mutation($input:AddPullRequestReviewThreadReplyInput!) { addPullRequestReviewThreadReply(input:$input) { comment { id url pullRequestReview { id state } } } }`

type writtenDraftComment struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Review struct {
		ID    string `json:"id"`
		State string `json:"state"`
	} `json:"pullRequestReview"`
}

func writeDraftAction(ctx context.Context, review string, a DraftAction) (string, string, error) {
	input := map[string]any{"pullRequestReviewId": review, "body": a.Body}
	query := createDraftReply
	if a.Kind == "thread" {
		query = createDraftThread
		input["path"] = a.Path
		input["line"] = a.Line
		input["side"] = a.Side
	}
	if a.Kind == "reply" {
		input["pullRequestReviewThreadId"] = a.ThreadID
	}
	var result struct {
		Thread struct {
			Thread struct {
				ID       string                          `json:"id"`
				Comments connection[writtenDraftComment] `json:"comments"`
			} `json:"thread"`
		} `json:"addPullRequestReviewThread"`
		Reply struct {
			Comment writtenDraftComment `json:"comment"`
		} `json:"addPullRequestReviewThreadReply"`
	}
	if err := draftGraphQL(ctx, query, map[string]any{"input": input}, &result); err != nil {
		return "", "", err
	}
	comment := result.Reply.Comment
	id := comment.ID
	if a.Kind == "thread" {
		id = result.Thread.Thread.ID
		if len(result.Thread.Thread.Comments.Nodes) != 1 {
			return "", "", errors.New("missing draft thread comment confirmation")
		}
		comment = result.Thread.Thread.Comments.Nodes[0]
	}
	if !nodePattern.MatchString(id) || !nodePattern.MatchString(comment.ID) || comment.Review.ID != review || comment.Review.State != "PENDING" {
		return "", "", errors.New("missing pending-only write confirmation; reconcile in GitHub")
	}
	// Keep confirmed IDs even if unexpected URL size would overflow the mailbox.
	url := comment.URL
	encodedURL, _ := json.Marshal(url)
	if len(encodedURL) > 1200 {
		url = ""
	}
	return id, url, nil
}

// Every mutation error is conservatively unknown, including malformed success
// responses. Known earlier results remain available; nothing is retried.
func draftReview(ctx context.Context, r Request, browserEnvironment []string) (any, error) {
	result := &draftResult{ReviewOutcome: "not_attempted", Actions: make([]draftActionResult, len(r.Actions))}
	for i := range result.Actions {
		result.Actions[i] = draftActionResult{Index: i, Status: "not_attempted"}
	}
	fail := func(err error) (any, error) { result.Error = err.Error(); return result, nil }
	pr, review, err := draftSnapshot(ctx, r)
	if pr != nil {
		result.ObservedHead = pr.Head
	}
	if err != nil {
		return fail(err)
	}
	if err = checkDraftTargets(pr, r.Actions); err != nil {
		return fail(err)
	}
	if err = checkDraftLines(ctx, r); err != nil {
		return fail(err)
	}
	// Recheck after the diff read, before creating even an empty review.
	pr, current, err := draftSnapshot(ctx, r)
	if pr != nil {
		result.ObservedHead = pr.Head
	}
	if err != nil {
		return fail(err)
	}
	if current != review {
		return fail(errors.New("pending review changed during validation; no writes"))
	}
	if err = checkDraftTargets(pr, r.Actions); err != nil {
		return fail(err)
	}
	if review == "" {
		if err = ctx.Err(); err != nil {
			return fail(err)
		}
		result.ReviewOutcome = "unknown"
		var created struct {
			Add struct {
				Review pendingReview `json:"pullRequestReview"`
			} `json:"addPullRequestReview"`
		}
		err = draftGraphQL(ctx, createDraftReview, map[string]any{"input": map[string]any{"pullRequestId": pr.ID, "commitOID": r.ExpectedHead}}, &created)
		if err != nil {
			return fail(errors.New("review creation outcome unknown; reconcile in GitHub; do not retry automatically"))
		}
		review = created.Add.Review.ID
		if nodePattern.MatchString(review) {
			result.ReviewID = review
		}
		if !nodePattern.MatchString(review) || created.Add.Review.State != "PENDING" || !strings.EqualFold(created.Add.Review.Commit.OID, r.ExpectedHead) {
			return fail(errors.New("review creation confirmation incomplete; outcome unknown; reconcile in GitHub"))
		}
		result.ReviewOutcome = "created"
	} else {
		result.ReviewOutcome = "existing"
	}
	result.ReviewID = review
	for i, a := range r.Actions {
		pr, current, err = draftSnapshot(ctx, r)
		if pr != nil {
			result.ObservedHead = pr.Head
		}
		if err != nil {
			return fail(err)
		}
		if current != review {
			return fail(errors.New("pending review changed or was submitted; no further writes"))
		}
		if err = checkDraftTargets(pr, r.Actions[i:]); err != nil {
			return fail(err)
		}
		if err = ctx.Err(); err != nil {
			return fail(err)
		}
		result.Actions[i].Status = "unknown"
		id, url, writeErr := writeDraftAction(ctx, review, a)
		if writeErr != nil {
			return fail(errors.New("draft action outcome unknown; reconcile in GitHub; do not retry automatically"))
		}
		result.Actions[i].Status, result.Actions[i].ID, result.Actions[i].URL = "succeeded", id, url
	}
	// Report a head/base/review race observed after the last write, not false atomicity.
	pr, current, err = draftSnapshot(ctx, r)
	if pr != nil {
		result.ObservedHead = pr.Head
	}
	if err != nil {
		return fail(err)
	}
	if current != review {
		return fail(errors.New("pending review changed after writing; reconcile in GitHub"))
	}
	result.Complete = true
	if _, err = runInput(ctx, nil, browserEnvironment, "pr", "view", "--repo", "github.com/"+r.Repo, strconv.Itoa(r.Number), "--web"); err != nil {
		result.BrowserError = "drafts succeeded, but host browser open failed; open the PR manually without repeating writes"
	} else {
		result.BrowserOpened = true
	}
	return result, nil
}
