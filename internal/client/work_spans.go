package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// ListIssueSpans returns the work spans of an issue with their Git ranges and commits.
func (c *Client) ListIssueSpans(ctx context.Context, issueKey string, p Page) (*Response, error) {
	v := url.Values{}
	p.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/issues/"+url.PathEscape(issueKey)+"/spans", v), nil, nil)
}

// StartWorkSpan starts an explicit work span on an issue for the calling session.
func (c *Client) StartWorkSpan(ctx context.Context, issueKey string, body map[string]any) (*Response, error) {
	var payload any
	if len(body) > 0 {
		payload = body
	}
	return c.Request(ctx, http.MethodPost, "/v1/issues/"+url.PathEscape(issueKey)+"/spans", payload, nil)
}

// GetWorkSpan returns a single work span with its Git ranges and commits.
func (c *Client) GetWorkSpan(ctx context.Context, spanID int64) (*Response, error) {
	return c.Request(ctx, http.MethodGet, "/v1/spans/"+strconv.FormatInt(spanID, 10), nil, nil)
}

// UpdateWorkSpan ends a work span or updates its summary or model.
func (c *Client) UpdateWorkSpan(ctx context.Context, spanID int64, patch map[string]any) (*Response, error) {
	return c.Request(ctx, http.MethodPatch, "/v1/spans/"+strconv.FormatInt(spanID, 10), patch, nil)
}

// RecordSpanGit records a Git commit range (kind "work" or "merged") on a work span.
func (c *Client) RecordSpanGit(ctx context.Context, spanID int64, body map[string]any) (*Response, error) {
	return c.Request(ctx, http.MethodPost, "/v1/spans/"+strconv.FormatInt(spanID, 10)+"/git", body, nil)
}

// ListEpicSpans returns the work span rollup timeline of issues belonging to an epic.
func (c *Client) ListEpicSpans(ctx context.Context, epicKey string, p Page) (*Response, error) {
	v := url.Values{}
	p.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/epics/"+url.PathEscape(epicKey)+"/spans", v), nil, nil)
}

// ListSessionSpans returns the work spans belonging to actor/sessionID.
func (c *Client) ListSessionSpans(ctx context.Context, actor, sessionID string, p Page) (*Response, error) {
	v := url.Values{}
	p.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/sessions/"+url.PathEscape(actor)+"/"+url.PathEscape(sessionID)+"/spans", v), nil, nil)
}

// LookupCommit reverse-looks up work spans and issues attributed to a 7..40 hex SHA prefix.
func (c *Client) LookupCommit(ctx context.Context, sha, repo string) (*Response, error) {
	v := url.Values{}
	set(v, "repo", repo)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/commits/"+url.PathEscape(sha), v), nil, nil)
}
