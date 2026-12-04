package github

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReviewThreadsExposeNodeIDsAndBoundedBodies(t *testing.T) {
	body, _ := json.Marshal(strings.Repeat("x", 6500))
	_, calls := fakeGH(t, `{"data":{"repository":{"pullRequest":{"headRefOid":"head","baseRefOid":"base","reviewThreads":{"nodes":[{"id":"thread-node","path":"main.go","line":8,"diffSide":"RIGHT","isOutdated":false,"comments":{"nodes":[{"id":"comment-node","body":`+string(body)+`,"author":{"login":"human"},"url":"https://github.com/comment"}],"pageInfo":{"hasNextPage":true}}}],"pageInfo":{"hasNextPage":true,"endCursor":"next"}}}}}}`)
	result := execute(t, "pr_review_threads", Request{Repo: "acme/project", Number: 7, Limit: 1, Cursor: "cursor"})
	thread := result["nodes"].([]any)[0].(map[string]any)
	comment := thread["comments"].(map[string]any)["nodes"].([]any)[0].(map[string]any)
	if result["headRefOid"] != "head" || result["baseRefOid"] != "base" || thread["id"] != "thread-node" || comment["bodyTruncated"] != true || len(comment["body"].(string)) > 6000 || len(calls()) != 1 {
		t.Fatal(result)
	}
	if result["pageInfo"].(map[string]any)["endCursor"] != "next" || thread["comments"].(map[string]any)["pageInfo"].(map[string]any)["hasNextPage"] != true {
		t.Fatal("pagination lost", result)
	}
}
