package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const draftHead = "1234567890123456789012345678901234567890"
const draftBase = "abcdefabcdefabcdefabcdefabcdefabcdefabcd"

// Re-execute the test binary as gh, recording both argv and stdin. The fixture
// keeps pending-review state across processes and never contacts GitHub.
func TestDraftCLIProcess(t *testing.T) {
	if os.Getenv("GITHUB_DRAFT_PROCESS") != "1" {
		return
	}
	at := 0
	for at < len(os.Args) && os.Args[at] != "--" {
		at++
	}
	args := os.Args[at+1:]
	input, _ := io.ReadAll(os.Stdin)
	var payload struct {
		Query     string                     `json:"query"`
		Variables map[string]json.RawMessage `json:"variables"`
	}
	json.Unmarshal(input, &payload)
	environment := map[string]string{}
	for _, key := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "XAUTHORITY", "GH_PROMPT_DISABLED", "GH_DEBUG"} {
		environment[key] = os.Getenv(key)
	}
	record, _ := json.Marshal(struct {
		Args        []string          `json:"args"`
		Input       json.RawMessage   `json:"input,omitempty"`
		Environment map[string]string `json:"environment"`
	}{args, input, environment})
	calls := os.Getenv("GITHUB_TEST_CALLS")
	f, _ := os.OpenFile(calls, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	f.Write(append(record, '\n'))
	f.Close()
	statePath := os.Getenv("GITHUB_DRAFT_STATE")
	var state struct {
		Review    bool
		Snapshots int
		Writes    int
	}
	data, _ := os.ReadFile(statePath)
	json.Unmarshal(data, &state)
	scenario := os.Getenv("GITHUB_DRAFT_SCENARIO")
	if scenario == "existing" || scenario == "duplicate" || scenario == "race" {
		state.Review = true
	}
	var response any
	switch {
	case len(args) > 0 && args[0] == "pr":
		if scenario == "browser" {
			os.Exit(1)
		}
		os.Exit(0)
	case strings.Contains(payload.Query, "AddPullRequestReviewInput"):
		state.Review = true
		if scenario == "create_unknown" {
			response = map[string]any{"errors": []any{map[string]any{"message": "private error"}}}
			break
		}
		response = map[string]any{"data": map[string]any{"addPullRequestReview": map[string]any{"pullRequestReview": map[string]any{"id": "review", "state": "PENDING", "commit": map[string]any{"oid": draftHead}}}}}
	case strings.Contains(payload.Query, "AddPullRequestReviewThread"):
		state.Writes++
		if scenario == "partial" && state.Writes == 2 || scenario == "unknown" {
			response = map[string]any{"errors": []any{map[string]any{"message": "private error"}}}
			break
		}
		if scenario == "timeout" {
			time.Sleep(time.Second)
			os.Exit(0)
		}
		comment := map[string]any{"id": fmt.Sprintf("comment%d", state.Writes), "url": "https://github.com/acme/project/pull/7#discussion_r1", "pullRequestReview": map[string]any{"id": "review", "state": "PENDING"}}
		if scenario == "bad_confirmation" {
			comment["pullRequestReview"] = map[string]any{"id": "review", "state": "COMMENTED"}
		}
		if scenario == "large_url" {
			comment["url"] = strings.Repeat("\x01", 6000)
		}
		if strings.Contains(payload.Query, "ThreadReplyInput") {
			response = map[string]any{"data": map[string]any{"addPullRequestReviewThreadReply": map[string]any{"comment": comment}}}
		} else {
			response = map[string]any{"data": map[string]any{"addPullRequestReviewThread": map[string]any{"thread": map[string]any{"id": fmt.Sprintf("thread%d", state.Writes), "comments": map[string]any{"nodes": []any{comment}}}}}}
		}
	case strings.Contains(payload.Query, "viewer"):
		state.Snapshots++
		head, base := draftHead, draftBase
		if scenario == "base_initial" || scenario == "base_after_diff" && state.Snapshots >= 2 || scenario == "base_before_action" && state.Snapshots >= 3 || scenario == "base_between_actions" && state.Writes >= 1 || scenario == "base_after_actions" && state.Writes >= 2 {
			base = strings.Repeat("b", 40)
		}
		if scenario == "missing_base" {
			base = ""
		}
		if scenario == "head" && state.Snapshots >= 2 || scenario == "post_head" && state.Writes > 0 {
			head = strings.Repeat("a", 40)
		}
		reviews := []any{}
		if state.Review {
			reviews = append(reviews, map[string]any{"id": "review", "state": "PENDING", "author": map[string]any{"login": "human"}, "commit": map[string]any{"oid": draftHead}})
		}
		if scenario == "race" && state.Snapshots >= 2 {
			reviews = []any{}
		}
		body := "Earlier discussion"
		if scenario == "duplicate" {
			body = "Keep provided wording"
		}
		threads := []any{map[string]any{"id": "target", "path": "main.go", "line": 2, "diffSide": "RIGHT", "isOutdated": false, "comments": map[string]any{"nodes": []any{map[string]any{"id": "old", "body": body, "author": map[string]any{"login": "human"}}}, "pageInfo": map[string]any{"hasNextPage": scenario == "comments_overflow"}}}}
		response = map[string]any{"data": map[string]any{"viewer": map[string]any{"login": "human"}, "repository": map[string]any{"pullRequest": map[string]any{"id": "pr", "state": "OPEN", "headRefOid": head, "baseRefOid": base, "reviews": map[string]any{"nodes": reviews, "pageInfo": map[string]any{"hasNextPage": false}}, "reviewThreads": map[string]any{"nodes": threads, "pageInfo": map[string]any{"hasNextPage": scenario == "threads_overflow"}}}}}}
	default:
		patch := "@@ -1,2 +1,3 @@\n unchanged\n+new\n-old\n+replacement"
		if strings.HasPrefix(scenario, "base_") {
			patch = "@@ -1,3 +1,3 @@\n prefix\n-OLD_A\n+NEW\n suffix"
		}
		if scenario == "patch" {
			patch = ""
		}
		response = []any{map[string]any{"filename": "main.go", "patch": patch}}
	}
	saved, _ := json.Marshal(state)
	os.WriteFile(statePath, saved, 0600)
	output, _ := json.Marshal(response)
	os.Stdout.Write(output)
	os.Exit(0)
}

type draftFixtureCall struct {
	Args        []string          `json:"args"`
	Environment map[string]string `json:"environment"`
	Input       struct {
		Query     string                     `json:"query"`
		Variables map[string]json.RawMessage `json:"variables"`
	} `json:"input"`
}

func fakeDraftGH(t *testing.T, scenario string) func() []draftFixtureCall {
	t.Helper()
	_, _ = fakeGH(t, "")
	executable, _ := os.Executable()
	dir := filepath.Dir(os.Getenv("GITHUB_TEST_CALLS"))
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(executable, "'", "'\\''") + "' -test.run=TestDraftCLIProcess -- \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_DRAFT_PROCESS", "1")
	t.Setenv("GITHUB_DRAFT_SCENARIO", scenario)
	t.Setenv("GITHUB_DRAFT_STATE", filepath.Join(dir, "state"))
	return func() []draftFixtureCall {
		data, _ := os.ReadFile(os.Getenv("GITHUB_TEST_CALLS"))
		calls := []draftFixtureCall{}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var call draftFixtureCall
			if err := json.Unmarshal([]byte(line), &call); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, call)
		}
		return calls
	}
}

func draftRequest() Request {
	return Request{Repo: "acme/project", Number: 7, ExpectedHead: draftHead, ExpectedBase: draftBase, Actions: []DraftAction{{Kind: "thread", Body: "Keep provided wording", Path: "main.go", Line: 2, Side: "RIGHT"}, {Kind: "reply", Body: "Reply exactly", ThreadID: "target"}}}
}

func TestDraftReviewPreservesExistingReviewAndOpensAfterSuccess(t *testing.T) {
	for _, scenario := range []string{"new", "existing", "browser"} {
		t.Run(scenario, func(t *testing.T) {
			calls := fakeDraftGH(t, scenario)
			t.Setenv("GH_HOST", "enterprise.example")
			value, err := (Service{}).Execute(context.Background(), "pr_draft_review", draftRequest())
			if err != nil {
				t.Fatal(err)
			}
			result := value.(*draftResult)
			if !result.Complete || result.ReviewID != "review" || len(result.Actions) != 2 || result.Actions[0].Status != "succeeded" || result.Actions[1].Status != "succeeded" {
				t.Fatalf("%+v", result)
			}
			if result.BrowserOpened != (scenario != "browser") || (result.BrowserError != "") != (scenario == "browser") {
				t.Fatalf("%+v", result)
			}
			creates := 0
			mutationBodies := []string{}
			gotCalls := calls()
			for _, call := range gotCalls {
				if strings.Contains(call.Input.Query, "mutation") {
					var input map[string]any
					json.Unmarshal(call.Input.Variables["input"], &input)
					if _, ok := input["event"]; ok {
						t.Fatal("review submission event supplied")
					}
					if strings.Contains(call.Input.Query, "AddPullRequestReviewInput") {
						creates++
						if _, ok := input["body"]; ok {
							t.Fatal("existing review body could be overwritten")
						}
					} else {
						if input["pullRequestReviewId"] != "review" {
							t.Fatal("mutation not bound to pending review", input)
						}
						mutationBodies = append(mutationBodies, input["body"].(string))
					}
				}
			}
			if (creates == 1) != (scenario != "existing") || creates > 1 || strings.Join(mutationBodies, "|") != "Keep provided wording|Reply exactly" {
				t.Fatal(creates, mutationBodies)
			}
			last := gotCalls[len(gotCalls)-1].Args
			if strings.Join(last, " ") != "pr view --repo github.com/acme/project 7 --web" {
				t.Fatal(last)
			}
		})
	}
}

func TestDraftFailuresRetainPartialAndUnknownOutcomesWithoutRetryOrBrowser(t *testing.T) {
	for _, scenario := range []string{"partial", "unknown", "create_unknown", "bad_confirmation", "head", "post_head", "race", "duplicate", "patch", "threads_overflow", "comments_overflow", "missing_base"} {
		t.Run(scenario, func(t *testing.T) {
			calls := fakeDraftGH(t, scenario)
			value, err := (Service{}).Execute(context.Background(), "pr_draft_review", draftRequest())
			if err != nil {
				t.Fatal(err)
			}
			result := value.(*draftResult)
			if result.Complete || result.BrowserOpened || result.Error == "" || strings.Contains(result.Error, "private") {
				t.Fatalf("%+v", result)
			}
			mutations := 0
			for _, c := range calls() {
				if len(c.Args) > 0 && c.Args[0] == "pr" {
					t.Fatal("opened browser on failure")
				}
				if strings.Contains(c.Input.Query, "mutation") {
					mutations++
				}
			}
			switch scenario {
			case "partial":
				if result.Actions[0].Status != "succeeded" || result.Actions[1].Status != "unknown" || mutations != 3 {
					t.Fatalf("%+v calls %d", result, mutations)
				}
			case "unknown", "bad_confirmation":
				if result.Actions[0].Status != "unknown" || result.Actions[1].Status != "not_attempted" || mutations != 2 {
					t.Fatalf("%+v calls %d", result, mutations)
				}
			case "create_unknown":
				if result.ReviewOutcome != "unknown" || mutations != 1 {
					t.Fatalf("%+v", result)
				}
			case "post_head":
				if result.Actions[0].Status != "succeeded" || result.Actions[1].Status != "not_attempted" {
					t.Fatalf("%+v", result)
				}
			default:
				if mutations != 0 {
					t.Fatal("invalid request mutated", scenario, mutations)
				}
			}
		})
	}
}

func TestDraftBaseChangesStopWritesWithTheSameHead(t *testing.T) {
	for _, tc := range []struct {
		scenario  string
		mutations int
		first     string
		second    string
	}{
		{"base_initial", 0, "not_attempted", "not_attempted"},
		{"base_after_diff", 0, "not_attempted", "not_attempted"},
		{"base_before_action", 1, "not_attempted", "not_attempted"},
		{"base_between_actions", 2, "succeeded", "not_attempted"},
		{"base_after_actions", 3, "succeeded", "succeeded"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			calls := fakeDraftGH(t, tc.scenario)
			req := draftRequest()
			// Retargeting can make LEFT main.go:2 refer to OLD_B instead of
			// OLD_A even though the head and the line number are unchanged.
			req.Actions[0].Side, req.Actions[0].Body = "LEFT", "Comment about OLD_A"
			value, err := (Service{}).Execute(context.Background(), "pr_draft_review", req)
			if err != nil {
				t.Fatal(err)
			}
			result := value.(*draftResult)
			if result.Complete || result.BrowserOpened || result.ObservedHead != draftHead || !strings.Contains(result.Error, "head/base changed") || result.Actions[0].Status != tc.first || result.Actions[1].Status != tc.second {
				t.Fatalf("%+v", result)
			}
			mutations := 0
			for _, call := range calls() {
				if len(call.Args) > 0 && call.Args[0] == "pr" {
					t.Fatal("opened browser after base change")
				}
				if strings.Contains(call.Input.Query, "mutation") {
					mutations++
				}
			}
			if mutations != tc.mutations {
				t.Fatal("unexpected writes after base change", mutations, tc.mutations)
			}
		})
	}
}

func TestDraftBrowserUsesLaunchDesktopWithoutChangingAPIEnvironment(t *testing.T) {
	calls := fakeDraftGH(t, "existing")
	t.Setenv("DISPLAY", ":daemon")
	t.Setenv("WAYLAND_DISPLAY", "wayland-daemon")
	t.Setenv("XDG_RUNTIME_DIR", "/run/daemon")
	t.Setenv("XAUTHORITY", "daemon-auth")
	environment := append(os.Environ(), "DISPLAY=:launch", "WAYLAND_DISPLAY=wayland-launch", "XDG_RUNTIME_DIR=/run/launch", "XAUTHORITY=", "GH_DEBUG=api", "GH_PROMPT_DISABLED=0")
	value, err := (Service{BrowserEnvironment: environment}).Execute(context.Background(), "pr_draft_review", draftRequest())
	if err != nil {
		t.Fatal(err)
	}
	result := value.(*draftResult)
	if !result.Complete || !result.BrowserOpened {
		t.Fatalf("%+v", result)
	}
	gotCalls := calls()
	for i, call := range gotCalls {
		want := map[string]string{"DISPLAY": ":daemon", "WAYLAND_DISPLAY": "wayland-daemon", "XDG_RUNTIME_DIR": "/run/daemon", "XAUTHORITY": "daemon-auth", "GH_DEBUG": "", "GH_PROMPT_DISABLED": "1"}
		if i == len(gotCalls)-1 {
			want["DISPLAY"], want["WAYLAND_DISPLAY"], want["XDG_RUNTIME_DIR"], want["XAUTHORITY"] = ":launch", "wayland-launch", "/run/launch", ""
		}
		for key, expected := range want {
			if call.Environment[key] != expected {
				t.Fatalf("call %d %s = %q, want %q", i, key, call.Environment[key], expected)
			}
		}
	}
	if os.Getenv("DISPLAY") != ":daemon" {
		t.Fatal("browser launch changed the process environment")
	}
}

func TestDraftTimeoutAfterDispatchIsUnknown(t *testing.T) {
	calls := fakeDraftGH(t, "timeout")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	req := draftRequest()
	req.Actions = req.Actions[:1]
	value, err := (Service{}).Execute(ctx, "pr_draft_review", req)
	if err != nil {
		t.Fatal(err)
	}
	result := value.(*draftResult)
	if result.Actions[0].Status != "unknown" || result.Complete || !strings.Contains(result.Error, "unknown") {
		t.Fatalf("%+v", result)
	}
	mutations := 0
	for _, c := range calls() {
		if strings.Contains(c.Input.Query, "mutation") {
			mutations++
		}
	}
	if mutations != 2 {
		t.Fatal("mutation replayed or never dispatched", mutations)
	}
}

func TestDraftConfirmedResultsFitMailboxEvenWithUnexpectedURLs(t *testing.T) {
	fakeDraftGH(t, "large_url")
	req := draftRequest()
	req.Actions = nil
	for i := 0; i < 10; i++ {
		req.Actions = append(req.Actions, DraftAction{Kind: "reply", ThreadID: "target", Body: fmt.Sprintf("Comment %d", i)})
	}
	value, err := (Service{}).Execute(context.Background(), "pr_draft_review", req)
	if err != nil {
		t.Fatal(err)
	}
	result := value.(*draftResult)
	if !result.Complete || len(result.Actions) != 10 {
		t.Fatalf("%+v", result)
	}
	for _, action := range result.Actions {
		if action.Status != "succeeded" || action.ID == "" || action.URL != "" {
			t.Fatal("lost a confirmed write or retained an oversized URL", action)
		}
	}
}

func TestDraftValidatesInputsBeforeHostIO(t *testing.T) {
	calls := fakeDraftGH(t, "new")
	for _, change := range []func(*Request){
		func(r *Request) { r.ExpectedHead = "stale" },
		func(r *Request) { r.ExpectedBase = "" },
		func(r *Request) { r.ExpectedBase = "stale" },
		func(r *Request) { r.Actions = nil },
		func(r *Request) { r.Actions[0].Kind = "publish" },
		func(r *Request) { r.Actions[0].Body = " " },
		func(r *Request) { r.Actions[0].Body = strings.Repeat("x", 6001) },
		func(r *Request) { r.Actions[0].Side = "BOTH" },
		func(r *Request) { r.Actions[0].ThreadID = "target" },
		func(r *Request) { r.Actions[1].ThreadID = "query { viewer }" },
		func(r *Request) { r.Actions[1].Path = "main.go" },
		func(r *Request) { r.Kind = "conversation" },
	} {
		req := draftRequest()
		change(&req)
		if _, err := (Service{}).Execute(context.Background(), "pr_draft_review", req); err == nil {
			t.Fatal("accepted invalid request", req)
		}
	}
	if len(calls()) != 0 {
		t.Fatal("invalid input reached gh")
	}
	req := draftRequest()
	if _, err := (Service{}).Execute(context.Background(), "pr_view", req); err == nil {
		t.Fatal("read accepted draft fields")
	}
	req.ExpectedHead, req.Actions = "", nil
	if _, err := (Service{}).Execute(context.Background(), "pr_view", req); err == nil {
		t.Fatal("read accepted expectedBase")
	}
}

func TestDraftPatchTargetsOnlyAddedOrDeletedLines(t *testing.T) {
	patch := "@@ -8,2 +8,2 @@\n context\n-deleted\n+added\n\\ No newline at end of file"
	if !patchHasLine(patch, 9, "LEFT") || !patchHasLine(patch, 9, "RIGHT") || patchHasLine(patch, 8, "RIGHT") || patchHasLine(patch, 10, "LEFT") || patchHasLine("", 9, "RIGHT") {
		t.Fatal("incorrect changed-line validation")
	}
}

func TestDraftTextCannotChangeGraphQLOperations(t *testing.T) {
	calls := fakeDraftGH(t, "existing")
	req := draftRequest()
	req.Actions = req.Actions[:1]
	req.Actions[0].Body = "\"} mutation { submitPullRequestReview } $(touch /tmp/not-run)\n"
	value, err := (Service{}).Execute(context.Background(), "pr_draft_review", req)
	if err != nil || !value.(*draftResult).Complete {
		t.Fatal(value, err)
	}
	for _, call := range calls() {
		if strings.Contains(call.Input.Query, "submitPullRequestReview") {
			t.Fatal("body altered query")
		}
		if call.Input.Query == createDraftThread {
			var input map[string]any
			json.Unmarshal(call.Input.Variables["input"], &input)
			if input["body"] != req.Actions[0].Body {
				t.Fatal("wording altered")
			}
		}
	}
}
