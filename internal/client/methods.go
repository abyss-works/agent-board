package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// Page is the limit/offset pair of list endpoints. Zero means "server
// default" and is not sent.
type Page struct {
	Limit  int
	Offset int
}

func (p Page) addTo(v url.Values) {
	if p.Limit > 0 {
		v.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.Offset > 0 {
		v.Set("offset", strconv.Itoa(p.Offset))
	}
}

// set adds name=value unless value is empty.
func set(v url.Values, name, value string) {
	if value != "" {
		v.Set(name, value)
	}
}

func withQuery(path string, v url.Values) string {
	if len(v) == 0 {
		return path
	}
	return path + "?" + v.Encode()
}

// ProjectFilter selects projects. Comma separated values are OR.
type ProjectFilter struct {
	Status string
	Sort   string
	Page
}

// Values encodes the filter as query parameters.
func (f ProjectFilter) Values() url.Values {
	v := url.Values{}
	set(v, "status", f.Status)
	set(v, "sort", f.Sort)
	f.Page.addTo(v)
	return v
}

// IssueFilter selects issues. Comma separated values are OR; Labels are
// repeated and therefore AND.
type IssueFilter struct {
	Project         string
	Status          string
	Type            string
	Priority        string
	Labels          []string
	Refs            []string
	Parent          string
	Topic           string // topic ids and none, comma separated (OR)
	Milestone       string // milestone ids and none, comma separated (OR)
	Verification    string // none, pending, verified, comma separated (OR); empty sends no filter
	Dormant         bool   // only dormant issues; false sends no filter
	CreatedBy       string
	UpdatedBy       string
	StatusChangedBy string
	Query           string
	Sort            string
	Limit           int
	Offset          int
}

// Values encodes the filter as query parameters.
func (f IssueFilter) Values() url.Values {
	v := url.Values{}
	set(v, "project", f.Project)
	set(v, "status", f.Status)
	set(v, "type", f.Type)
	set(v, "priority", f.Priority)
	for _, l := range f.Labels {
		v.Add("label", l)
	}
	for _, r := range f.Refs {
		v.Add("ref", r)
	}
	set(v, "parent", f.Parent)
	set(v, "topic", f.Topic)
	set(v, "milestone", f.Milestone)
	set(v, "verification", f.Verification)
	if f.Dormant {
		v.Set("dormant", "true")
	}
	set(v, "created_by", f.CreatedBy)
	set(v, "updated_by", f.UpdatedBy)
	set(v, "status_changed_by", f.StatusChangedBy)
	set(v, "q", f.Query)
	set(v, "sort", f.Sort)
	Page{Limit: f.Limit, Offset: f.Offset}.addTo(v)
	return v
}

// ActivityFilter selects activity records. Comma separated values are OR.
type ActivityFilter struct {
	Project     string
	Issue       string
	Actor       string
	Session     string
	ClientHost  string
	Kind        string
	CommentKind string
	Field       string
	Since       string
	Until       string
	Sort        string
	Page
}

// Values encodes the filter as query parameters.
func (f ActivityFilter) Values() url.Values {
	v := url.Values{}
	set(v, "project", f.Project)
	set(v, "issue", f.Issue)
	set(v, "actor", f.Actor)
	set(v, "session", f.Session)
	set(v, "client_host", f.ClientHost)
	set(v, "kind", f.Kind)
	set(v, "comment_kind", f.CommentKind)
	set(v, "field", f.Field)
	set(v, "since", f.Since)
	set(v, "until", f.Until)
	set(v, "sort", f.Sort)
	f.Page.addTo(v)
	return v
}

// BoardParams selects the board. ClosedDays below zero means "server
// default"; zero is sent and means no window.
type BoardParams struct {
	Project    string
	ClosedDays int
	Limit      int
}

// Values encodes the parameters as query parameters.
func (p BoardParams) Values() url.Values {
	v := url.Values{}
	set(v, "project", p.Project)
	if p.ClosedDays >= 0 {
		v.Set("closed_days", strconv.Itoa(p.ClosedDays))
	}
	Page{Limit: p.Limit}.addTo(v)
	return v
}

// QueueParams selects the priority queue.
type QueueParams struct {
	Project string
	Status  string
	Page
}

// Values encodes the parameters as query parameters.
func (p QueueParams) Values() url.Values {
	v := url.Values{}
	set(v, "project", p.Project)
	set(v, "status", p.Status)
	p.Page.addTo(v)
	return v
}

func ifMatch(version string) http.Header {
	if version == "" {
		return nil
	}
	return http.Header{"If-Match": {version}}
}

// Actors lists the active declared actors.
func (c *Client) Actors(ctx context.Context) (*Response, error) {
	return c.ListActors(ctx, false)
}

// ListActors lists declared actors. When includeInactive is true, disabled
// actors are included as well.
func (c *Client) ListActors(ctx context.Context, includeInactive bool) (*Response, error) {
	v := url.Values{}
	if includeInactive {
		v.Set("include_inactive", "true")
	}
	return c.Request(ctx, http.MethodGet, withQuery("/v1/actors", v), nil, nil)
}

// CreateActor registers a new actor of the given kind (user or agent).
func (c *Client) CreateActor(ctx context.Context, id, kind string) (*Response, error) {
	return c.Request(ctx, http.MethodPost, "/v1/actors", map[string]any{"id": id, "kind": kind}, nil)
}

// SetActorActive enables or disables a registered actor.
func (c *Client) SetActorActive(ctx context.Context, id string, active bool) (*Response, error) {
	return c.Request(ctx, http.MethodPatch, "/v1/actors/"+url.PathEscape(id), map[string]any{"active": active}, nil)
}

// ListProjects lists projects.
func (c *Client) ListProjects(ctx context.Context, f ProjectFilter) (*Response, error) {
	return c.Request(ctx, http.MethodGet, withQuery("/v1/projects", f.Values()), nil, nil)
}

// CreateProject creates a project.
func (c *Client) CreateProject(ctx context.Context, key, name string) (*Response, error) {
	return c.Request(ctx, http.MethodPost, "/v1/projects", map[string]any{"key": key, "name": name}, nil)
}

// GetProject fetches one project.
func (c *Client) GetProject(ctx context.Context, key string) (*Response, error) {
	return c.Request(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(key), nil, nil)
}

// PatchProject applies a JSON Merge Patch to a project.
func (c *Client) PatchProject(ctx context.Context, key string, patch map[string]any) (*Response, error) {
	return c.Request(ctx, http.MethodPatch, "/v1/projects/"+url.PathEscape(key), patch, nil)
}

// ResourceActivityFilter narrows the activity of a project to one kind of
// resource and one resource of it. Zero values select all.
type ResourceActivityFilter struct {
	Resource string
	ID       int64
	Page
}

// ProjectActivity lists the writes to a project, its topics and its
// milestones, newest first.
func (c *Client) ProjectActivity(ctx context.Context, key string, f ResourceActivityFilter) (*Response, error) {
	v := url.Values{}
	f.addTo(v)
	if f.Resource != "" {
		v.Set("resource", f.Resource)
	}
	if f.ID > 0 {
		v.Set("id", strconv.FormatInt(f.ID, 10))
	}
	return c.Request(ctx, http.MethodGet, withQuery("/v1/projects/"+url.PathEscape(key)+"/activity", v), nil, nil)
}

// DeleteProject soft deletes a project.
func (c *Client) DeleteProject(ctx context.Context, key string) (*Response, error) {
	return c.Request(ctx, http.MethodDelete, "/v1/projects/"+url.PathEscape(key), nil, nil)
}

// Overview fetches the project status view. limit 0 means the server
// default.
func (c *Client) Overview(ctx context.Context, key string, limit int) (*Response, error) {
	v := url.Values{}
	Page{Limit: limit}.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/projects/"+url.PathEscape(key)+"/overview", v), nil, nil)
}

// Agenda reads the work view of the projects (comma separated), or of every
// active project when project is empty.
func (c *Client) Agenda(ctx context.Context, project string, limit int) (*Response, error) {
	v := url.Values{}
	set(v, "project", project)
	Page{Limit: limit}.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/agenda", v), nil, nil)
}

// Digest reads what changed from since up to until (now when empty) in the
// projects (comma separated), or in every active project when project is
// empty. Times are RFC 3339.
func (c *Client) Digest(ctx context.Context, project, since, until string, limit int) (*Response, error) {
	v := url.Values{}
	set(v, "project", project)
	set(v, "since", since)
	set(v, "until", until)
	Page{Limit: limit}.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/digest", v), nil, nil)
}

// ListIssues lists issues.
func (c *Client) ListIssues(ctx context.Context, f IssueFilter) (*Response, error) {
	return c.Request(ctx, http.MethodGet, withQuery("/v1/issues", f.Values()), nil, nil)
}

// CreateIssue creates an issue from the given fields.
func (c *Client) CreateIssue(ctx context.Context, in map[string]any) (*Response, error) {
	return c.Request(ctx, http.MethodPost, "/v1/issues", in, nil)
}

// GetIssue fetches one issue with its body.
func (c *Client) GetIssue(ctx context.Context, key string) (*Response, error) {
	return c.Request(ctx, http.MethodGet, "/v1/issues/"+url.PathEscape(key), nil, nil)
}

// PatchIssue applies a JSON Merge Patch to an issue. A non-empty version
// is sent as If-Match.
func (c *Client) PatchIssue(ctx context.Context, key string, patch map[string]any, version string) (*Response, error) {
	return c.Request(ctx, http.MethodPatch, "/v1/issues/"+url.PathEscape(key), patch, ifMatch(version))
}

// DeleteIssue soft deletes an issue. The reason is sent as the reason query
// parameter, which the server requires. A non-empty version is sent as
// If-Match.
func (c *Client) DeleteIssue(ctx context.Context, key, reason, version string) (*Response, error) {
	v := url.Values{}
	set(v, "reason", reason)
	return c.Request(ctx, http.MethodDelete, withQuery("/v1/issues/"+url.PathEscape(key), v), nil, ifMatch(version))
}

// Templates lists the body templates of the issue types.
func (c *Client) Templates(ctx context.Context) (*Response, error) {
	return c.Request(ctx, http.MethodGet, "/v1/templates", nil, nil)
}

// ListTopics lists the topics of a project. status is active (the server
// default when empty), deleted or all.
func (c *Client) ListTopics(ctx context.Context, project, status string) (*Response, error) {
	v := url.Values{}
	set(v, "status", status)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/projects/"+url.PathEscape(project)+"/topics", v), nil, nil)
}

// CreateTopic adds a topic to a project. A nil parent makes a top-level topic.
func (c *Client) CreateTopic(ctx context.Context, project, name string, parent *int64) (*Response, error) {
	in := map[string]any{"name": name}
	if parent != nil {
		in["parent"] = *parent
	}
	return c.Request(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/topics", in, nil)
}

// PatchTopic applies a JSON Merge Patch to a topic.
func (c *Client) PatchTopic(ctx context.Context, id int64, patch map[string]any) (*Response, error) {
	return c.Request(ctx, http.MethodPatch, "/v1/topics/"+strconv.FormatInt(id, 10), patch, nil)
}

// DeleteTopic soft deletes a topic.
func (c *Client) DeleteTopic(ctx context.Context, id int64) (*Response, error) {
	return c.Request(ctx, http.MethodDelete, "/v1/topics/"+strconv.FormatInt(id, 10), nil, nil)
}

// ListMilestones lists the milestones of a project. status is open (the
// server default when empty), closed, deleted or all, or a comma separated
// list of them (OR).
func (c *Client) ListMilestones(ctx context.Context, project, status string) (*Response, error) {
	v := url.Values{}
	set(v, "status", status)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/projects/"+url.PathEscape(project)+"/milestones", v), nil, nil)
}

// CreateMilestone adds an open milestone to a project. An empty description
// or target date (YYYY-MM-DD) is left out of the request.
func (c *Client) CreateMilestone(ctx context.Context, project, name, description, targetDate string) (*Response, error) {
	in := map[string]any{"name": name}
	if description != "" {
		in["description"] = description
	}
	if targetDate != "" {
		in["target_date"] = targetDate
	}
	return c.Request(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/milestones", in, nil)
}

// GetMilestone fetches one milestone with its progress.
func (c *Client) GetMilestone(ctx context.Context, id int64) (*Response, error) {
	return c.Request(ctx, http.MethodGet, "/v1/milestones/"+strconv.FormatInt(id, 10), nil, nil)
}

// PatchMilestone applies a JSON Merge Patch to a milestone: name,
// description, target_date (null clears it) and status.
func (c *Client) PatchMilestone(ctx context.Context, id int64, patch map[string]any) (*Response, error) {
	return c.Request(ctx, http.MethodPatch, "/v1/milestones/"+strconv.FormatInt(id, 10), patch, nil)
}

// DeleteMilestone soft deletes a milestone.
func (c *Client) DeleteMilestone(ctx context.Context, id int64) (*Response, error) {
	return c.Request(ctx, http.MethodDelete, "/v1/milestones/"+strconv.FormatInt(id, 10), nil, nil)
}

// PutMessage posts a message to the message space of a project.
func (c *Client) PutMessage(ctx context.Context, project string, in map[string]any) (*Response, error) {
	return c.Request(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/messages", in, nil)
}

// MessageFilter selects messages of a project. ToSession is "<actor>/<session ID>".
// A zero ReplyTo or zero Page field is left out.
type MessageFilter struct {
	To        string
	ToSession string
	ToRole    string
	Issue     string
	ReplyTo   int64
	UnreadBy  string
	All       bool
	Page
}

// Values encodes the filter as query parameters.
func (f MessageFilter) Values() url.Values {
	v := url.Values{}
	set(v, "to", f.To)
	set(v, "to_session", f.ToSession)
	set(v, "to_role", f.ToRole)
	set(v, "issue", f.Issue)
	if f.ReplyTo > 0 {
		v.Set("reply_to", strconv.FormatInt(f.ReplyTo, 10))
	}
	set(v, "unread_by", f.UnreadBy)
	if f.All {
		v.Set("all", "true")
	}
	f.Page.addTo(v)
	return v
}

// ListMessages lists the messages of a project, newest first.
func (c *Client) ListMessages(ctx context.Context, project string, f MessageFilter) (*Response, error) {
	return c.Request(ctx, http.MethodGet, withQuery("/v1/projects/"+url.PathEscape(project)+"/messages", f.Values()), nil, nil)
}

// GetMessage fetches one message with its body, whatever its state.
func (c *Client) GetMessage(ctx context.Context, id int64) (*Response, error) {
	return c.Request(ctx, http.MethodGet, "/v1/messages/"+strconv.FormatInt(id, 10), nil, nil)
}

// AckMessage records that reader acknowledged a message.
func (c *Client) AckMessage(ctx context.Context, id int64, reader string) (*Response, error) {
	return c.Request(ctx, http.MethodPost, "/v1/messages/"+strconv.FormatInt(id, 10)+"/ack", map[string]any{"reader": reader}, nil)
}

// DeleteMessage soft deletes a message.
func (c *Client) DeleteMessage(ctx context.Context, id int64) (*Response, error) {
	return c.Request(ctx, http.MethodDelete, "/v1/messages/"+strconv.FormatInt(id, 10), nil, nil)
}

// SessionFilter selects sessions. Parent is "<actor>/<session ID>". A nil
// Active, Named or Waiting leaves that filter out.
type SessionFilter struct {
	Project, Actor, Parent string
	Active, Named, Waiting *bool
	Page                   Page
}

// Values encodes the filter as query parameters.
func (f SessionFilter) Values() url.Values {
	v := url.Values{}
	set(v, "project", f.Project)
	set(v, "actor", f.Actor)
	set(v, "parent", f.Parent)
	if f.Active != nil {
		v.Set("active", strconv.FormatBool(*f.Active))
	}
	if f.Named != nil {
		v.Set("named", strconv.FormatBool(*f.Named))
	}
	if f.Waiting != nil {
		v.Set("waiting", strconv.FormatBool(*f.Waiting))
	}
	f.Page.addTo(v)
	return v
}

func sessionPath(actor, id string) string {
	return "/v1/sessions/" + url.PathEscape(actor) + "/" + url.PathEscape(id)
}

// ListSessions lists sessions, the most recently seen first.
func (c *Client) ListSessions(ctx context.Context, f SessionFilter) (*Response, error) {
	return c.Request(ctx, http.MethodGet, withQuery("/v1/sessions", f.Values()), nil, nil)
}

// GetSession fetches one session with its children.
func (c *Client) GetSession(ctx context.Context, actor, id string) (*Response, error) {
	return c.Request(ctx, http.MethodGet, sessionPath(actor, id), nil, nil)
}

// UpdateSession sends a merge patch of parent, role, issue, location, state and state_reason.
func (c *Client) UpdateSession(ctx context.Context, actor, id string, patch map[string]any) (*Response, error) {
	return c.Request(ctx, http.MethodPatch, sessionPath(actor, id), patch, nil)
}

// StartSession registers a child of the session of the client. in holds
// optionally session_id, role and issue.
func (c *Client) StartSession(ctx context.Context, in map[string]any) (*Response, error) {
	return c.Request(ctx, http.MethodPost, "/v1/sessions", in, nil)
}

// CreateDeviceAuthorization asks the server to let an agent actor in on a
// device. It is the first step of a login, made without a token, so it sends
// neither the token nor the trace headers. The response holds the device code
// and the user code.
func (c *Client) CreateDeviceAuthorization(ctx context.Context, actor, clientHost string) (*Response, error) {
	return c.send(ctx, http.MethodPost, "/v1/device-authorizations", map[string]any{"actor": actor, "client_host": clientHost}, nil, false)
}

// GetDeviceAuthorization fetches the device authorization with the user code,
// typed in any case and with or without the hyphen. Only a user can.
func (c *Client) GetDeviceAuthorization(ctx context.Context, userCode string) (*Response, error) {
	return c.Request(ctx, http.MethodGet, "/v1/device-authorizations/"+url.PathEscape(userCode), nil, nil)
}

// PatchDeviceAuthorization approves or denies a device authorization: status
// is approved or denied. Only a user can.
func (c *Client) PatchDeviceAuthorization(ctx context.Context, userCode, status string) (*Response, error) {
	return c.Request(ctx, http.MethodPatch, "/v1/device-authorizations/"+url.PathEscape(userCode), map[string]any{"status": status}, nil)
}

// ExchangeToken trades the device code of an approved device authorization
// for an actor token. It is the last step of a login, made without a token, so
// it sends neither the token nor the trace headers. Until the user decides, the
// server answers 400 authorization_pending and the call is repeated.
func (c *Client) ExchangeToken(ctx context.Context, deviceCode string) (*Response, error) {
	return c.send(ctx, http.MethodPost, "/v1/tokens", map[string]any{"device_code": deviceCode}, nil, false)
}

// ListTokens lists actor tokens. status is active (the server default when
// empty), revoked or all. Only a user can.
func (c *Client) ListTokens(ctx context.Context, status string) (*Response, error) {
	v := url.Values{}
	set(v, "status", status)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/tokens", v), nil, nil)
}

// RevokeToken revokes an actor token by id. Only a user can.
func (c *Client) RevokeToken(ctx context.Context, id int64) (*Response, error) {
	return c.Request(ctx, http.MethodDelete, "/v1/tokens/"+strconv.FormatInt(id, 10), nil, nil)
}

// RevokeCurrentToken revokes the actor token the request carries. The shared
// token has none, so the call is refused for it.
func (c *Client) RevokeCurrentToken(ctx context.Context) (*Response, error) {
	return c.Request(ctx, http.MethodDelete, "/v1/tokens/current", nil, nil)
}

// Verify marks a pending issue as verified by the actor of the request. A
// non-empty version is sent as If-Match.
func (c *Client) Verify(ctx context.Context, key, version string) (*Response, error) {
	return c.Request(ctx, http.MethodPost, "/v1/issues/"+url.PathEscape(key)+"/verify", nil, ifMatch(version))
}

// Unverify reverts a verified issue back to pending. A non-empty version is
// sent as If-Match.
func (c *Client) Unverify(ctx context.Context, key, version string) (*Response, error) {
	return c.Request(ctx, http.MethodDelete, "/v1/issues/"+url.PathEscape(key)+"/verify", nil, ifMatch(version))
}

// ClaimIssue claims an issue for the session of the client.
func (c *Client) ClaimIssue(ctx context.Context, key string) (*Response, error) {
	return c.Request(ctx, http.MethodPost, "/v1/issues/"+url.PathEscape(key)+"/claim", nil, nil)
}

// UnclaimIssue releases the open claim on an issue. An empty body sends no
// request body; otherwise body carries optional outcome and reason fields.
func (c *Client) UnclaimIssue(ctx context.Context, key string, body map[string]any) (*Response, error) {
	var payload any
	if len(body) > 0 {
		payload = body
	}
	return c.Request(ctx, http.MethodDelete, "/v1/issues/"+url.PathEscape(key)+"/claim", payload, nil)
}

// ListIssueClaims lists one issue's claim history, newest first.
func (c *Client) ListIssueClaims(ctx context.Context, key string, p Page) (*Response, error) {
	v := url.Values{}
	p.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/issues/"+url.PathEscape(key)+"/claims", v), nil, nil)
}

// AddComment adds a comment to an issue. A non-empty summary is sent as the
// comment's one-line summary, and a non-empty kind as its comment kind.
func (c *Client) AddComment(ctx context.Context, key, body, summary, kind string) (*Response, error) {
	in := map[string]any{"body": body}
	if summary != "" {
		in["summary"] = summary
	}
	if kind != "" {
		in["comment_kind"] = kind
	}
	return c.Request(ctx, http.MethodPost, "/v1/issues/"+url.PathEscape(key)+"/comments", in, nil)
}

// IssueActivity lists one issue's activity, newest first.
func (c *Client) IssueActivity(ctx context.Context, key string, p Page) (*Response, error) {
	v := url.Values{}
	p.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/issues/"+url.PathEscape(key)+"/activity", v), nil, nil)
}

// ListActivity lists activity records across issues.
func (c *Client) ListActivity(ctx context.Context, f ActivityFilter) (*Response, error) {
	return c.Request(ctx, http.MethodGet, withQuery("/v1/activity", f.Values()), nil, nil)
}

// Board fetches the status board.
func (c *Client) Board(ctx context.Context, p BoardParams) (*Response, error) {
	return c.Request(ctx, http.MethodGet, withQuery("/v1/board", p.Values()), nil, nil)
}

// Queue fetches the priority queue.
func (c *Client) Queue(ctx context.Context, p QueueParams) (*Response, error) {
	return c.Request(ctx, http.MethodGet, withQuery("/v1/queue", p.Values()), nil, nil)
}

// Labels lists labels in use. project may be empty or comma separated.
func (c *Client) Labels(ctx context.Context, project string) (*Response, error) {
	v := url.Values{}
	set(v, "project", project)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/labels", v), nil, nil)
}

// DocumentFilter searches record documents. Comma separated values are OR.
type DocumentFilter struct {
	Query   string
	Project string
	Kind    string
	// State is a comma separated list of current, superseded, archived or all;
	// the server answers with the current documents when it is empty. Imported
	// is true or false.
	State    string
	Imported string
	Page
}

// Values encodes the filter as query parameters.
func (f DocumentFilter) Values() url.Values {
	v := url.Values{}
	set(v, "q", f.Query)
	set(v, "project", f.Project)
	set(v, "kind", f.Kind)
	set(v, "state", f.State)
	set(v, "imported", f.Imported)
	f.Page.addTo(v)
	return v
}

// DocumentPut is a put request of a record document with its metadata. A field
// left nil is not sent and the front matter or the fallback of the server
// decides it; a list that is empty but not nil is sent as an empty list.
type DocumentPut struct {
	Content    string
	Kind       *string
	Date       *string
	Title      *string
	Path       *string
	Tags       []string
	Supersedes []string
	Related    []string
	Issues     []string
	Archived   *bool
	Imported   *bool
}

func (p DocumentPut) body() map[string]any {
	b := map[string]any{"content": p.Content}
	for name, v := range map[string]*string{"kind": p.Kind, "date": p.Date, "title": p.Title, "path": p.Path} {
		if v != nil {
			b[name] = *v
		}
	}
	for name, v := range map[string][]string{"tags": p.Tags, "supersedes": p.Supersedes, "related": p.Related, "issues": p.Issues} {
		if v != nil {
			b[name] = v
		}
	}
	for name, v := range map[string]*bool{"archived": p.Archived, "imported": p.Imported} {
		if v != nil {
			b[name] = *v
		}
	}
	return b
}

// PutDocumentWith registers a record document with the metadata of p. The
// answer is 201 for a new document and 200 for the same content and metadata;
// other content is refused with 409 (reason immutable) and other metadata with
// 409 (reason metadata_differs). The body of the answer carries warnings.
func (c *Client) PutDocumentWith(ctx context.Context, project, name string, p DocumentPut) (*Response, error) {
	return c.Request(ctx, http.MethodPut, documentPath(project, name), p.body(), nil)
}

// DocumentBatchItem is one document in a batch registration request.
type DocumentBatchItem struct {
	Name string
	DocumentPut
}

// PutDocumentsBatch registers a batch of record documents atomically so
// documents in the same batch may reference one another.
func (c *Client) PutDocumentsBatch(ctx context.Context, project string, items []DocumentBatchItem) (*Response, error) {
	docs := make([]map[string]any, len(items))
	for i, it := range items {
		b := it.DocumentPut.body()
		b["name"] = it.Name
		docs[i] = b
	}
	return c.Request(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/documents:batch", map[string]any{"documents": docs}, nil)
}

func documentPath(project, name string) string {
	return "/v1/projects/" + url.PathEscape(project) + "/documents/" + url.PathEscape(name)
}

// ArchiveDocument marks a record document archived, and UnarchiveDocument takes
// the mark off. Both answer with the document.
func (c *Client) ArchiveDocument(ctx context.Context, project, name string) (*Response, error) {
	return c.Request(ctx, http.MethodPost, documentPath(project, name)+"/archive", nil, nil)
}

func (c *Client) UnarchiveDocument(ctx context.Context, project, name string) (*Response, error) {
	return c.Request(ctx, http.MethodDelete, documentPath(project, name)+"/archive", nil, nil)
}

// AddDocumentRelation adds one relation to a record document, and
// RemoveDocumentRelation takes one away. kind is supersedes, related or about;
// the target is a document name, or an issue key for about.
func (c *Client) AddDocumentRelation(ctx context.Context, project, name, kind, target string) (*Response, error) {
	return c.Request(ctx, http.MethodPost, documentPath(project, name)+"/relations", map[string]string{"kind": kind, "target": target}, nil)
}

func (c *Client) RemoveDocumentRelation(ctx context.Context, project, name, kind, target string) (*Response, error) {
	return c.Request(ctx, http.MethodDelete, documentPath(project, name)+"/relations", map[string]string{"kind": kind, "target": target}, nil)
}

// DocumentActivity lists the changes of the archive mark and the relations of a
// record document, newest first.
func (c *Client) DocumentActivity(ctx context.Context, project, name string, p Page) (*Response, error) {
	v := url.Values{}
	p.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery(documentPath(project, name)+"/activity", v), nil, nil)
}

// ListDocuments lists the record documents of a project by name, without their
// content.
func (c *Client) ListDocuments(ctx context.Context, project string, p Page) (*Response, error) {
	v := url.Values{}
	p.addTo(v)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/projects/"+url.PathEscape(project)+"/documents", v), nil, nil)
}

// GetDocument fetches one record document with its content.
func (c *Client) GetDocument(ctx context.Context, project, name string) (*Response, error) {
	return c.Request(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/documents/"+url.PathEscape(name), nil, nil)
}

// SearchDocuments searches the record documents of all projects, or of the
// projects of the filter.
func (c *Client) SearchDocuments(ctx context.Context, f DocumentFilter) (*Response, error) {
	return c.Request(ctx, http.MethodGet, withQuery("/v1/documents", f.Values()), nil, nil)
}

// SearchFilter is the unified search over issues, comments and record
// documents. Comma separated values are OR.
//
// Status limits issues and their comments by the status of the issue, and
// State limits documents by their state. Each is a comma separated list, or an
// alias the server knows (open, closed, all; all); the server uses its own
// default when it is empty.
type SearchFilter struct {
	Query       string
	Project     string
	Type        string
	CommentKind string
	Status      string
	State       string
	Page
}

// Values encodes the filter as query parameters.
func (f SearchFilter) Values() url.Values {
	v := url.Values{}
	set(v, "q", f.Query)
	set(v, "project", f.Project)
	set(v, "type", f.Type)
	set(v, "comment_kind", f.CommentKind)
	set(v, "status", f.Status)
	set(v, "state", f.State)
	f.Page.addTo(v)
	return v
}

// Search finds issues, comments and record documents, best match first.
func (c *Client) Search(ctx context.Context, f SearchFilter) (*Response, error) {
	return c.Request(ctx, http.MethodGet, withQuery("/v1/search", f.Values()), nil, nil)
}

// Graph returns the decision graph around a node ("issue:<KEY>" or
// "doc:<PROJECT>/<name>") up to depth steps away. state is current or all; the
// server uses current when it is empty.
func (c *Client) Graph(ctx context.Context, node string, depth int, state string) (*Response, error) {
	v := url.Values{}
	v.Set("node", node)
	if depth > 0 {
		v.Set("depth", strconv.Itoa(depth))
	}
	set(v, "state", state)
	return c.Request(ctx, http.MethodGet, withQuery("/v1/graph", v), nil, nil)
}
