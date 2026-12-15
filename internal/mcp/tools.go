package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

var errBadArgument = errors.New("invalid argument")

type tool struct {
	Name        string
	Description string
	Schema      map[string]any
	Run         func(ctx context.Context, c *client.Client, args map[string]any) ([]byte, error)
}

func obj(required []string, props map[string]any) map[string]any {
	outProps := make(map[string]any, len(props)+1)
	for k, v := range props {
		outProps[k] = v
	}
	if _, exists := outProps["session_id"]; !exists {
		outProps["session_id"] = prop("string", "Optional session ID for this call (overrides _meta.session_id and process default)")
	}
	s := map[string]any{"type": "object", "properties": outProps}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

func strArg(a map[string]any, name string) (string, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%w: %s must be a string", errBadArgument, name)
	}
	return s, nil
}

func reqStr(a map[string]any, name string) (string, error) {
	s, err := strArg(a, name)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("%w: %s is required", errBadArgument, name)
	}
	return s, nil
}

func intArg(a map[string]any, name string) (int64, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return 0, nil
	}
	f, ok := v.(float64)
	if !ok || f != float64(int64(f)) {
		return 0, fmt.Errorf("%w: %s must be an integer", errBadArgument, name)
	}
	return int64(f), nil
}

func boolArg(a map[string]any, name string) (bool, error) {
	v, ok := a[name]
	if !ok || v == nil {
		return false, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("%w: %s must be a boolean", errBadArgument, name)
	}
	return b, nil
}

// passthrough copies the named keys of a into a request body unchanged, so the
// server's own validation reports any bad value.
func passthrough(a map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := a[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
}

func body(r *client.Response, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	return r.Body, nil
}

func buildTools() []tool {
	return []tool{
		{
			Name: "agb_context",
			Description: "Answer a question from the project record in ONE call: hybrid keyword + semantic search, rerank, and a context packet " +
				"with the top items' content and their confirmed graph neighbours (both directions). When the top result is clearly ahead " +
				"(score gap >= cutoff) only that one is returned. Prefer this over reading documents one by one.",
			Schema: obj([]string{"query"}, map[string]any{
				"query":              prop("string", "Natural-language question or keywords"),
				"project":            prop("string", "Project key or 'personal' (requires user); omit to search all non-personal projects"),
				"include_global":     prop("boolean", "Include global project documents (default true; default false when project is 'personal')"),
				"include_personal":   prop("boolean", "Include personal knowledge base scope (default false; requires user)"),
				"user":               prop("string", "Explicit user ID for X-User (required when project is 'personal' or include_personal is true)"),
				"source_types":       map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"issue", "activity", "spec", "record"}}},
				"max_results":        prop("integer", "1-10, default 3"),
				"confidence_cutoff":  prop("number", "0-1 score-gap threshold for the single-result cutoff"),
				"expand_hops":        prop("integer", "0-2; 1 or more also returns neighbour content"),
				"include_archived":   prop("boolean", "Search archived documents too"),
				"include_superseded": prop("boolean", "Search superseded documents and report their latest replacement"),
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				if _, err := reqStr(a, "query"); err != nil {
					return nil, err
				}
				project, err := strArg(a, "project")
				if err != nil {
					return nil, err
				}
				incPersonal, err := boolArg(a, "include_personal")
				if err != nil {
					return nil, err
				}
				user, err := strArg(a, "user")
				if err != nil {
					return nil, err
				}
				if (model.IsPersonalScopeAlias(project) || incPersonal) && strings.TrimSpace(user) == "" {
					return nil, fmt.Errorf("%w: user is required when project is 'personal' or include_personal is true", errBadArgument)
				}
				if strings.TrimSpace(user) != "" {
					c = c.WithUser(strings.TrimSpace(user))
				}
				return body(c.ContextQuery(ctx, passthrough(a, "query", "project", "include_global", "include_personal", "source_types", "max_results",
					"confidence_cutoff", "expand_hops", "include_archived", "include_superseded")))
			},
		},
		{
			Name:        "agb_ready",
			Description: "List the issues of a project that can be started now: every dependency is closed and nobody has claimed it. Ordered by priority.",
			Schema: obj([]string{"project"}, map[string]any{
				"project":         prop("string", "Project key"),
				"epic":            prop("string", "Epic key filter"),
				"label":           prop("string", "Label filter"),
				"milestone_id":    prop("integer", "Milestone id filter"),
				"include_claimed": prop("boolean", "Include issues claimed by another session"),
				"limit":           prop("integer", "1-100, default 20"),
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				project, err := reqStr(a, "project")
				if err != nil {
					return nil, err
				}
				epic, err := strArg(a, "epic")
				if err != nil {
					return nil, err
				}
				label, err := strArg(a, "label")
				if err != nil {
					return nil, err
				}
				ms, err := intArg(a, "milestone_id")
				if err != nil {
					return nil, err
				}
				inc, err := boolArg(a, "include_claimed")
				if err != nil {
					return nil, err
				}
				limit, err := intArg(a, "limit")
				if err != nil {
					return nil, err
				}
				return body(c.Ready(ctx, project, epic, label, ms, inc, int(limit), 0))
			},
		},
		{
			Name:        "agb_edge_candidates",
			Description: "List proposed graph edges (supersedes, about, depends_on, related) that wait for a confirm or reject decision.",
			Schema: obj(nil, map[string]any{
				"project": prop("string", "Project key filter, or 'personal' (requires user)"),
				"user":    prop("string", "User attribution id (required when project is 'personal')"),
				"kind":    prop("string", "supersedes, about, depends_on or related"),
				"limit":   prop("integer", "1-200, default 50"),
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				project, err := strArg(a, "project")
				if err != nil {
					return nil, err
				}
				user, err := strArg(a, "user")
				if err != nil {
					return nil, err
				}
				if model.IsPersonalScopeAlias(project) && strings.TrimSpace(user) == "" {
					return nil, fmt.Errorf("%w: user is required when project is 'personal'", errBadArgument)
				}
				if strings.TrimSpace(user) != "" {
					c = c.WithUser(strings.TrimSpace(user))
				}
				kind, err := strArg(a, "kind")
				if err != nil {
					return nil, err
				}
				limit, err := intArg(a, "limit")
				if err != nil {
					return nil, err
				}
				return body(c.EdgeCandidates(ctx, project, kind, int(limit), 0))
			},
		},
		{
			Name:        "agb_edge_decide",
			Description: "Confirm or reject a candidate edge. Only confirmed edges appear as neighbours and supersedes links in agb_context.",
			Schema: obj([]string{"id", "action"}, map[string]any{
				"id":     prop("integer", "Edge id from agb_edge_candidates"),
				"action": map[string]any{"type": "string", "enum": []string{"confirm", "reject"}},
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				id, err := intArg(a, "id")
				if err != nil {
					return nil, err
				}
				if id < 1 {
					return nil, fmt.Errorf("%w: id must be a positive integer", errBadArgument)
				}
				action, err := reqStr(a, "action")
				if err != nil {
					return nil, err
				}
				if action != "confirm" && action != "reject" {
					return nil, fmt.Errorf("%w: action must be confirm or reject", errBadArgument)
				}
				return body(c.DecideEdge(ctx, id, action))
			},
		},
		{
			Name: "agb_spec_put",
			Description: "Create or revise a mutable spec document (a new revision is kept). With wait=true the call returns after indexing, " +
				"with ingest_status and any supersedes candidates.",
			Schema: obj([]string{"project", "slug", "content"}, map[string]any{
				"project":        prop("string", "Project key or 'personal' (requires user)"),
				"user":           prop("string", "Explicit user ID for X-User (required when project is 'personal')"),
				"slug":           prop("string", "Spec slug"),
				"content":        prop("string", "UTF-8 markdown body, at most 2 MiB"),
				"title":          prop("string", "Title"),
				"kind":           prop("string", "Kind"),
				"tags":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"change_summary": prop("string", "Revision summary"),
				"wait":           prop("boolean", "Wait for indexing (up to 15 s)"),
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				project, err := reqStr(a, "project")
				if err != nil {
					return nil, err
				}
				user, err := strArg(a, "user")
				if err != nil {
					return nil, err
				}
				if model.IsPersonalScopeAlias(project) && strings.TrimSpace(user) == "" {
					return nil, fmt.Errorf("%w: user is required when project is 'personal'", errBadArgument)
				}
				if strings.TrimSpace(user) != "" {
					c = c.WithUser(strings.TrimSpace(user))
				}
				slug, err := reqStr(a, "slug")
				if err != nil {
					return nil, err
				}
				if _, ok := a["content"].(string); !ok {
					return nil, fmt.Errorf("%w: content is required", errBadArgument)
				}
				wait, err := boolArg(a, "wait")
				if err != nil {
					return nil, err
				}
				return body(c.UpsertSpec(ctx, project, slug, passthrough(a, "content", "title", "kind", "tags", "change_summary"), wait))
			},
		},
		{
			Name:        "agb_record_add",
			Description: "Append an immutable record document (decision, finding, incident, ...). With wait=true the call returns after indexing.",
			Schema: obj([]string{"project", "name", "kind", "content"}, map[string]any{
				"project": prop("string", "Project key or 'personal' (requires user)"),
				"user":    prop("string", "Explicit user ID for X-User (required when project is 'personal')"),
				"name":    prop("string", "Unique record name"),
				"kind":    prop("string", "Kind"),
				"title":   prop("string", "Title"),
				"tags":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"content": prop("string", "UTF-8 markdown body, at most 2 MiB"),
				"wait":    prop("boolean", "Wait for indexing (up to 15 s)"),
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				project, err := reqStr(a, "project")
				if err != nil {
					return nil, err
				}
				user, err := strArg(a, "user")
				if err != nil {
					return nil, err
				}
				if model.IsPersonalScopeAlias(project) && strings.TrimSpace(user) == "" {
					return nil, fmt.Errorf("%w: user is required when project is 'personal'", errBadArgument)
				}
				if strings.TrimSpace(user) != "" {
					c = c.WithUser(strings.TrimSpace(user))
				}
				if _, err := reqStr(a, "name"); err != nil {
					return nil, err
				}
				if _, err := reqStr(a, "kind"); err != nil {
					return nil, err
				}
				if _, ok := a["content"].(string); !ok {
					return nil, fmt.Errorf("%w: content is required", errBadArgument)
				}
				wait, err := boolArg(a, "wait")
				if err != nil {
					return nil, err
				}
				return body(c.CreateRecord(ctx, project, passthrough(a, "name", "kind", "title", "tags", "content"), wait))
			},
		},
		{
			Name:        "agb_record_list",
			Description: "List immutable record documents of a project, optionally filtered by kind or session (<session_id> or <actor>/<session_id>).",
			Schema: obj([]string{"project"}, map[string]any{
				"project":          prop("string", "Project key or 'personal' (requires user)"),
				"user":             prop("string", "Explicit user ID for X-User (required when project is 'personal')"),
				"kind":             prop("string", "Kind filter (comma-separated OR)"),
				"session":          prop("string", "Session attribution filter (<session_id> or <actor>/<session_id>)"),
				"include_archived": prop("boolean", "Include archived records"),
				"limit":            prop("integer", "1-200, default 50"),
				"offset":           prop("integer", "Pagination offset"),
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				project, err := reqStr(a, "project")
				if err != nil {
					return nil, err
				}
				user, err := strArg(a, "user")
				if err != nil {
					return nil, err
				}
				if model.IsPersonalScopeAlias(project) && strings.TrimSpace(user) == "" {
					return nil, fmt.Errorf("%w: user is required when project is 'personal'", errBadArgument)
				}
				if strings.TrimSpace(user) != "" {
					c = c.WithUser(strings.TrimSpace(user))
				}
				kind, err := strArg(a, "kind")
				if err != nil {
					return nil, err
				}
				session, err := strArg(a, "session")
				if err != nil {
					return nil, err
				}
				incArchived, err := boolArg(a, "include_archived")
				if err != nil {
					return nil, err
				}
				limit, err := intArg(a, "limit")
				if err != nil {
					return nil, err
				}
				offset, err := intArg(a, "offset")
				if err != nil {
					return nil, err
				}
				return body(c.ListRecords(ctx, project, client.RecordFilter{
					Kind:            kind,
					Session:         session,
					IncludeArchived: incArchived,
					Page:            client.Page{Limit: int(limit), Offset: int(offset)},
				}))
			},
		},
		{
			Name:        "agb_span_start",
			Description: "Start a work span on an issue for the calling session. Returns 409 if this session already has an open span on the issue.",
			Schema: obj([]string{"issue"}, map[string]any{
				"issue":          prop("string", "Issue key"),
				"summary":        prop("string", "Optional work span summary (1-500 chars)"),
				"model":          prop("string", "Optional execution model identifier"),
				"parent_span_id": prop("integer", "Optional parent work span ID"),
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				issue, err := reqStr(a, "issue")
				if err != nil {
					return nil, err
				}
				if _, err := strArg(a, "summary"); err != nil {
					return nil, err
				}
				if _, err := strArg(a, "model"); err != nil {
					return nil, err
				}
				if v, ok := a["parent_span_id"]; ok && v != nil {
					pid, err := intArg(a, "parent_span_id")
					if err != nil {
						return nil, err
					}
					if pid < 1 {
						return nil, fmt.Errorf("%w: parent_span_id must be a positive integer", errBadArgument)
					}
				}
				return body(c.StartWorkSpan(ctx, issue, passthrough(a, "summary", "model", "parent_span_id")))
			},
		},
		{
			Name:        "agb_span_end",
			Description: "End an open work span with an outcome (completed, handed_off, abandoned, expired, taken_over) and optional summary.",
			Schema: obj([]string{"span_id", "outcome"}, map[string]any{
				"span_id": prop("integer", "Work span ID to end"),
				"outcome": map[string]any{"type": "string", "enum": []string{
					model.SpanOutcomeCompleted,
					model.SpanOutcomeHandedOff,
					model.SpanOutcomeAbandoned,
					model.SpanOutcomeExpired,
					model.SpanOutcomeTakenOver,
				}},
				"summary": prop("string", "Optional closing summary (1-500 chars)"),
				"model":   prop("string", "Optional model identifier"),
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				spanID, err := intArg(a, "span_id")
				if err != nil {
					return nil, err
				}
				if spanID < 1 {
					return nil, fmt.Errorf("%w: span_id must be a positive integer", errBadArgument)
				}
				outcome, err := reqStr(a, "outcome")
				if err != nil {
					return nil, err
				}
				if !model.ValidSpanOutcome(outcome) {
					return nil, fmt.Errorf("%w: outcome must be one of completed, handed_off, abandoned, expired, taken_over", errBadArgument)
				}
				if _, err := strArg(a, "summary"); err != nil {
					return nil, err
				}
				if _, err := strArg(a, "model"); err != nil {
					return nil, err
				}
				return body(c.UpdateWorkSpan(ctx, spanID, passthrough(a, "outcome", "summary", "model")))
			},
		},
		{
			Name:        "agb_span_list",
			Description: "List work spans and their Git ranges/commits by issue, epic, or session (<actor>/<session_id>). Provide exactly one of issue, epic, or session.",
			Schema: obj(nil, map[string]any{
				"issue":   prop("string", "Issue key"),
				"epic":    prop("string", "Epic key"),
				"session": prop("string", "Session identifier in <actor>/<session_id> format"),
				"limit":   prop("integer", "1-200, default 50"),
				"offset":  prop("integer", "Pagination offset"),
			}),
			Run: func(ctx context.Context, c *client.Client, a map[string]any) ([]byte, error) {
				issue, err := strArg(a, "issue")
				if err != nil {
					return nil, err
				}
				epic, err := strArg(a, "epic")
				if err != nil {
					return nil, err
				}
				session, err := strArg(a, "session")
				if err != nil {
					return nil, err
				}
				limit, err := intArg(a, "limit")
				if err != nil {
					return nil, err
				}
				offset, err := intArg(a, "offset")
				if err != nil {
					return nil, err
				}
				targets := 0
				if strings.TrimSpace(issue) != "" {
					targets++
				}
				if strings.TrimSpace(epic) != "" {
					targets++
				}
				if strings.TrimSpace(session) != "" {
					targets++
				}
				if targets != 1 {
					return nil, fmt.Errorf("%w: provide exactly one of issue, epic, or session", errBadArgument)
				}
				p := client.Page{Limit: int(limit), Offset: int(offset)}
				switch {
				case strings.TrimSpace(issue) != "":
					return body(c.ListIssueSpans(ctx, strings.TrimSpace(issue), p))
				case strings.TrimSpace(epic) != "":
					return body(c.ListEpicSpans(ctx, strings.TrimSpace(epic), p))
				default:
					actor, sessID, ok := strings.Cut(strings.TrimSpace(session), "/")
					if !ok || actor == "" || sessID == "" {
						return nil, fmt.Errorf("%w: session must be in <actor>/<session_id> format", errBadArgument)
					}
					return body(c.ListSessionSpans(ctx, actor, sessID, p))
				}
			},
		},
	}
}
