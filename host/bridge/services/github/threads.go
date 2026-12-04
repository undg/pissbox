package github

import (
	"context"
	"errors"
	"strings"
)

const reviewThreadsQuery = `query($owner:String!,$name:String!,$number:Int!,$limit:Int!,$cursor:String) {
 repository(owner:$owner,name:$name) { pullRequest(number:$number) {
 headRefOid baseRefOid reviewThreads(first:$limit,after:$cursor) { nodes {
 id path line diffSide isOutdated comments(first:1) { nodes { id body author { login } url } pageInfo { hasNextPage } }
 } pageInfo { hasNextPage endCursor } }
 } }
}`

type reviewThreadComment struct {
	ID            string `json:"id"`
	Body          string `json:"body"`
	Author        actor  `json:"author"`
	URL           string `json:"url"`
	BodyTruncated bool   `json:"bodyTruncated,omitempty"`
}

type reviewThread struct {
	ID       string                          `json:"id"`
	Path     string                          `json:"path"`
	Line     *int                            `json:"line"`
	Side     string                          `json:"diffSide"`
	Outdated bool                            `json:"isOutdated"`
	Comments connection[reviewThreadComment] `json:"comments"`
}

func reviewThreads(ctx context.Context, r Request) (any, error) {
	parts := strings.SplitN(r.Repo, "/", 2)
	var response struct {
		Repository struct {
			PR *struct {
				Head    string                   `json:"headRefOid"`
				Base    string                   `json:"baseRefOid"`
				Threads connection[reviewThread] `json:"reviewThreads"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	variables := map[string]any{"owner": parts[0], "name": parts[1], "number": r.Number, "limit": pageSize(r.Limit), "cursor": nil}
	if r.Cursor != "" {
		variables["cursor"] = r.Cursor
	}
	if err := draftGraphQL(ctx, reviewThreadsQuery, variables, &response); err != nil {
		return nil, err
	}
	pr := response.Repository.PR
	if pr == nil || pr.Head == "" || pr.Base == "" || pr.Threads.Nodes == nil {
		return nil, errors.New("incomplete GitHub review threads response")
	}
	for i := range pr.Threads.Nodes {
		thread := &pr.Threads.Nodes[i]
		if thread.ID == "" || thread.Comments.Nodes == nil {
			return nil, errors.New("incomplete GitHub review thread")
		}
		for j := range thread.Comments.Nodes {
			comment := &thread.Comments.Nodes[j]
			body, next, _ := chunk(comment.Body, 0, 6000)
			comment.Body, comment.BodyTruncated = body, next != 0
		}
	}
	return struct {
		Head string `json:"headRefOid"`
		Base string `json:"baseRefOid"`
		connection[reviewThread]
	}{pr.Head, pr.Base, pr.Threads}, nil
}
