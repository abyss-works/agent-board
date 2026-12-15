package model

import (
	"context"
	"encoding/json"
	"time"
)

type traceCtxKey struct{}

// WithTrace returns a copy of ctx carrying tr.
func WithTrace(ctx context.Context, tr Trace) context.Context {
	return context.WithValue(ctx, traceCtxKey{}, tr)
}

// TraceFromContext extracts the Trace stored by WithTrace, or returns a zero Trace.
func TraceFromContext(ctx context.Context) Trace {
	if ctx == nil {
		return Trace{}
	}
	tr, _ := ctx.Value(traceCtxKey{}).(Trace)
	return tr
}

// Actor is a declared user or agent profile.
type Actor struct {
	ID        string    `json:"id"`
	Kind      ActorKind `json:"kind"`
	Active    bool      `json:"active"`
	UpdatedAt *Time     `json:"updated_at,omitempty"`
	UpdatedBy *string   `json:"updated_by,omitempty"`
}

// Trace carries the request attribution fields into every write.
type Trace struct {
	Actor          string
	SessionID      string
	ClientHost     string
	UserID         string
	UserIDExplicit bool `json:"-"`
	Model          string
}

// Project is a project resource.
type Project struct {
	ID             int64           `json:"id,omitempty"`
	Key            string          `json:"key"`
	Name           string          `json:"name"`
	ScopeKind      ScopeKind       `json:"scope_kind,omitempty"`
	OwnerUserID    string          `json:"owner_user_id,omitempty"`
	Status         ProjectStatus   `json:"status"`
	CreatedAt      Time            `json:"created_at"`
	UpdatedAt      Time            `json:"updated_at"`
	CreatedBy      string          `json:"created_by"`
	UpdatedBy      string          `json:"updated_by"`
	CreatedSession *SessionSummary `json:"created_session,omitempty"`
	UpdatedSession *SessionSummary `json:"updated_session,omitempty"`
}

// Topic is one entry of a project's two-level classification list. A topic
// without a parent is a top-level topic; its path is its name, and a topic
// under it has the path "top-level/topic".
type Topic struct {
	ID        int64       `json:"id"`
	Project   string      `json:"project"`
	Name      string      `json:"name"`
	Parent    *int64      `json:"parent"`
	Path      string      `json:"path"`
	Status    TopicStatus `json:"status"`
	CreatedAt Time        `json:"created_at"`
	UpdatedAt Time        `json:"updated_at"`
	CreatedBy string      `json:"created_by"`
	UpdatedBy string      `json:"updated_by"`
}

// MilestoneProgress counts the issues of a milestone: Total leaves out
// cancelled and deleted issues, Done is the part of Total that is done.
type MilestoneProgress struct {
	Total int `json:"total"`
	Done  int `json:"done"`
}

// Milestone groups the issues of a project into a release or a goal. The
// target date is a calendar date written YYYY-MM-DD. ClosedAt is set while the
// milestone is closed. Progress is computed whenever a milestone is read.
type Milestone struct {
	ID             int64             `json:"id"`
	Project        string            `json:"project"`
	Name           string            `json:"name"`
	Description    string            `json:"description"`
	TargetDate     *string           `json:"target_date"`
	Status         MilestoneStatus   `json:"status"`
	Progress       MilestoneProgress `json:"progress"`
	ClosedAt       *Time             `json:"closed_at"`
	CreatedAt      Time              `json:"created_at"`
	UpdatedAt      Time              `json:"updated_at"`
	CreatedBy      string            `json:"created_by"`
	UpdatedBy      string            `json:"updated_by"`
	CreatedSession *SessionSummary   `json:"created_session,omitempty"`
	UpdatedSession *SessionSummary   `json:"updated_session,omitempty"`
}

// Token is an actor token as the API lists it. The secret is not part of it;
// only the exchange that issues the token shows the secret, once.
type Token struct {
	ID         int64   `json:"id"`
	Actor      string  `json:"actor"`
	ClientHost string  `json:"client_host"`
	CreatedAt  Time    `json:"created_at"`
	CreatedBy  string  `json:"created_by"`
	LastUsedAt *Time   `json:"last_used_at"`
	RevokedAt  *Time   `json:"revoked_at"`
	RevokedBy  *string `json:"revoked_by"`
	// RevokedSession and RevokedHost are the session and device of the request
	// that revoked the token.
	RevokedSession *string `json:"revoked_session"`
	RevokedHost    *string `json:"revoked_host"`
}

// IssuedToken is the token exchange response: the token and its secret.
type IssuedToken struct {
	Token
	Secret string `json:"token"`
}

// IssueTokenRequest is the request body for directly issuing an actor token.
type IssueTokenRequest struct {
	Actor      string `json:"actor,omitempty"`
	ClientHost string `json:"client_host,omitempty"`
}

// DeviceAuthorization is a request to give an agent actor a token on one
// device. A user decides it by its user code.
type DeviceAuthorization struct {
	UserCode   string       `json:"user_code"`
	Actor      string       `json:"actor"`
	ClientHost string       `json:"client_host"`
	Status     DeviceStatus `json:"status"`
	NewActor   bool         `json:"new_actor"`
	CreatedAt  Time         `json:"created_at"`
	ExpiresAt  Time         `json:"expires_at"`
}

// DeviceGrant is the response to creating a device authorization: the secret
// device code the client exchanges for a token, the user code the user
// enters, and the lifetime and polling interval in seconds.
type DeviceGrant struct {
	DeviceCode string `json:"device_code"`
	UserCode   string `json:"user_code"`
	ExpiresIn  int    `json:"expires_in"`
	Interval   int    `json:"interval"`
}

// Issue is a full issue resource including the body.
type Issue struct {
	Key                  string            `json:"key"`
	Project              string            `json:"project"`
	Number               int64             `json:"number"`
	Title                string            `json:"title"`
	Body                 string            `json:"body"`
	Type                 IssueType         `json:"type"`
	Status               IssueStatus       `json:"status"`
	Priority             Priority          `json:"priority"`
	Labels               []string          `json:"labels"`
	Parent               *string           `json:"parent"`
	DependsOn            []string          `json:"depends_on"`
	Refs                 []string          `json:"refs"`
	RecheckCondition     *string           `json:"recheck_condition"`
	DecisionNeeded       *string           `json:"decision_needed"`
	Topic                *int64            `json:"topic"`
	TopicPath            *string           `json:"topic_path"`
	EpicID               *int64            `json:"epic_id,omitempty"`
	EpicKey              *string           `json:"epic_key,omitempty"`
	Milestone            *int64            `json:"milestone"`
	MilestoneName        *string           `json:"milestone_name"`
	StatusReason         *string           `json:"status_reason"`
	VerificationState    VerificationState `json:"verification_state"`
	VerificationNote     *string           `json:"verification_note"`
	VerifiedAt           *Time             `json:"verified_at"`
	VerifiedBy           *string           `json:"verified_by"`
	Version              int64             `json:"version"`
	CreatedAt            Time              `json:"created_at"`
	UpdatedAt            Time              `json:"updated_at"`
	ClosedAt             *Time             `json:"closed_at"`
	StatusChangedAt      Time              `json:"status_changed_at"`
	StatusChangedBy      string            `json:"status_changed_by"`
	CreatedBy            string            `json:"created_by"`
	UpdatedBy            string            `json:"updated_by"`
	CreatedSession       *SessionSummary   `json:"created_session,omitempty"`
	UpdatedSession       *SessionSummary   `json:"updated_session,omitempty"`
	ClaimedSession       *SessionSummary   `json:"claimed_session,omitempty"`
	LastWorkedSession    *SessionSummary   `json:"last_worked_session,omitempty"`
	CompletedSession     *SessionSummary   `json:"completed_session,omitempty"`
	StatusChangedSession *SessionSummary   `json:"status_changed_session,omitempty"`
	VerifiedSession      *SessionSummary   `json:"verified_session,omitempty"`
	WorkSpanCount        int               `json:"work_span_count,omitempty"`
	GitCommitCount       int               `json:"git_commit_count,omitempty"`
	Dormant              bool              `json:"dormant"` // derived at read time, see IsDormant
}

// IssueSummary is an issue without its body, as returned by list views.
// Snippet is set only by full text search.
type IssueSummary struct {
	Key                  string            `json:"key"`
	Project              string            `json:"project"`
	Number               int64             `json:"number"`
	Title                string            `json:"title"`
	Type                 IssueType         `json:"type"`
	Status               IssueStatus       `json:"status"`
	Priority             Priority          `json:"priority"`
	Labels               []string          `json:"labels"`
	Parent               *string           `json:"parent"`
	DependsOn            []string          `json:"depends_on"`
	Refs                 []string          `json:"refs"`
	RecheckCondition     *string           `json:"recheck_condition"`
	DecisionNeeded       *string           `json:"decision_needed"`
	Topic                *int64            `json:"topic"`
	TopicPath            *string           `json:"topic_path"`
	EpicID               *int64            `json:"epic_id,omitempty"`
	EpicKey              *string           `json:"epic_key,omitempty"`
	Milestone            *int64            `json:"milestone"`
	MilestoneName        *string           `json:"milestone_name"`
	StatusReason         *string           `json:"status_reason"`
	VerificationState    VerificationState `json:"verification_state"`
	VerificationNote     *string           `json:"verification_note"`
	VerifiedAt           *Time             `json:"verified_at"`
	VerifiedBy           *string           `json:"verified_by"`
	Version              int64             `json:"version"`
	CreatedAt            Time              `json:"created_at"`
	UpdatedAt            Time              `json:"updated_at"`
	ClosedAt             *Time             `json:"closed_at"`
	StatusChangedAt      Time              `json:"status_changed_at"`
	StatusChangedBy      string            `json:"status_changed_by"`
	CreatedBy            string            `json:"created_by"`
	UpdatedBy            string            `json:"updated_by"`
	CreatedSession       *SessionSummary   `json:"created_session,omitempty"`
	UpdatedSession       *SessionSummary   `json:"updated_session,omitempty"`
	ClaimedSession       *SessionSummary   `json:"claimed_session,omitempty"`
	LastWorkedSession    *SessionSummary   `json:"last_worked_session,omitempty"`
	CompletedSession     *SessionSummary   `json:"completed_session,omitempty"`
	StatusChangedSession *SessionSummary   `json:"status_changed_session,omitempty"`
	VerifiedSession      *SessionSummary   `json:"verified_session,omitempty"`
	WorkSpanCount        int               `json:"work_span_count,omitempty"`
	GitCommitCount       int               `json:"git_commit_count,omitempty"`
	Dormant              bool              `json:"dormant"`
	Snippet              *string           `json:"snippet,omitempty"`
}

// Summary strips the body from an issue.
func (i *Issue) Summary() IssueSummary {
	return IssueSummary{
		Key: i.Key, Project: i.Project, Number: i.Number, Title: i.Title,
		Type: i.Type, Status: i.Status, Priority: i.Priority,
		Labels: i.Labels, Parent: i.Parent, DependsOn: i.DependsOn, Refs: i.Refs,
		RecheckCondition: i.RecheckCondition, DecisionNeeded: i.DecisionNeeded, Topic: i.Topic, TopicPath: i.TopicPath,
		EpicID: i.EpicID, EpicKey: i.EpicKey,
		Milestone: i.Milestone, MilestoneName: i.MilestoneName, StatusReason: i.StatusReason,
		VerificationState: i.VerificationState, VerificationNote: i.VerificationNote,
		VerifiedAt: i.VerifiedAt, VerifiedBy: i.VerifiedBy, Version: i.Version,
		CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt, ClosedAt: i.ClosedAt,
		StatusChangedAt: i.StatusChangedAt, StatusChangedBy: i.StatusChangedBy,
		CreatedBy: i.CreatedBy, UpdatedBy: i.UpdatedBy,
		CreatedSession: i.CreatedSession, UpdatedSession: i.UpdatedSession,
		ClaimedSession: i.ClaimedSession, LastWorkedSession: i.LastWorkedSession,
		CompletedSession: i.CompletedSession, StatusChangedSession: i.StatusChangedSession,
		VerifiedSession: i.VerifiedSession,
		WorkSpanCount:   i.WorkSpanCount, GitCommitCount: i.GitCommitCount,
		Dormant: i.Dormant,
	}
}

// QueueItem is an issue summary with its readiness in the priority queue.
type QueueItem struct {
	IssueSummary
	Ready     bool     `json:"ready"`
	BlockedBy []string `json:"blocked_by"`
}

// ExternalLabel marks an issue that stands for something outside agb an
// issue waits on: a teammate's merge request, a team agreement, an outside
// service. Other issues depend on it; the queue never offers it as work.
const ExternalLabel = "external"

// UserTaskLabel marks an issue the user does by hand, such as a console
// setting or checking a mail. It is the user's turn; the queue never offers
// it to agents.
const UserTaskLabel = "user-task"

// StaleAfter is how long the session holding a doing issue may stay quiet
// before the issue counts as stale.
const StaleAfter = 2 * time.Hour

// Holder is the session holding a doing issue, either from a stored claim
// (source "claim") or derived from activity history (source "activity").
type Holder struct {
	Actor        string `json:"actor"`
	SessionID    string `json:"session_id"`
	LastActiveAt Time   `json:"last_active_at"` // session last_seen_at for claims, or latest issue activity for fallbacks
	Stale        bool   `json:"stale"`
	Source       string `json:"source,omitempty"`
}

// DoingItem is a doing issue in the overview with the session holding it.
type DoingItem struct {
	IssueSummary
	Holder Holder `json:"holder"`
}

// DecisionItem is an open issue needing a decision together with active waiting
// sessions linked to it.
type DecisionItem struct {
	IssueSummary
	WaitingSessions []Session `json:"waiting_sessions"`
}

// Change is one field change in an activity record.
type Change struct {
	From json.RawMessage `json:"from,omitempty"`
	To   json.RawMessage `json:"to"`
}

// Activity is one append-only record of a write to an issue.
type Activity struct {
	ID         int64             `json:"id"`
	Issue      string            `json:"issue"`
	Project    string            `json:"project"`
	Kind       ActivityKind      `json:"kind"`
	Actor      string            `json:"actor"`
	SessionID  string            `json:"session_id"`
	ClientHost string            `json:"client_host"`
	UserID     *string           `json:"user_id,omitempty"`
	At         Time              `json:"at"`
	Changes    map[string]Change `json:"changes"`
	Summary    *string           `json:"summary"`
	// CommentKind is set only on comments that carry knowledge.
	CommentKind *CommentKind `json:"comment_kind"`
	Body        *string      `json:"body"`
}

// ResourceKind names a resource whose writes are recorded in resource
// activity: a project, or a topic or milestone of one.
type ResourceKind string

const (
	ResourceProject   ResourceKind = "project"
	ResourceEpic      ResourceKind = "epic"
	ResourceTopic     ResourceKind = "topic"
	ResourceMilestone ResourceKind = "milestone"
)

// ResourceKinds lists every resource kind.
var ResourceKinds = []ResourceKind{ResourceProject, ResourceEpic, ResourceTopic, ResourceMilestone}

// ParseResourceKind returns the resource kind named v.
func ParseResourceKind(v string) (ResourceKind, bool) { return parseEnum(v, ResourceKinds) }

// ResourceActivityKind tells whether a record is the creation of a resource or
// a later change. A deletion mark, a close and a reopen are changes of status.
type ResourceActivityKind string

const (
	ResourceCreated ResourceActivityKind = "created"
	ResourceUpdated ResourceActivityKind = "updated"
)

// ResourceActivity is one append-only record of a write to a project, topic or
// milestone. Changes maps a field to its {from, to}; a created record has a
// null from.
type ResourceActivity struct {
	ID         int64                `json:"id"`
	Project    string               `json:"project"`
	Resource   ResourceKind         `json:"resource"`
	ResourceID int64                `json:"resource_id"`
	Kind       ResourceActivityKind `json:"kind"`
	Actor      string               `json:"actor"`
	SessionID  string               `json:"session_id"`
	ClientHost string               `json:"client_host"`
	UserID     *string              `json:"user_id,omitempty"`
	At         Time                 `json:"at"`
	Changes    map[string]Change    `json:"changes"`
}
