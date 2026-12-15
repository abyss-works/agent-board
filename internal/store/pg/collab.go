package pg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

func resolveTraceUserIDTx(ctx context.Context, tx pgx.Tx, tr Trace) (*string, error) {
	if u := strings.TrimSpace(tr.UserID); u != "" {
		return &u, nil
	}
	var kind string
	err := tx.QueryRow(ctx, `SELECT kind FROM actor WHERE id = $1`, tr.Actor).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if kind == string(model.ActorUser) {
		u := tr.Actor
		return &u, nil
	}
	return nil, nil
}

// TouchSession upserts the last_seen_at, last_host, and user_id of a session.
func (s *Store) TouchSession(ctx context.Context, tr Trace, at time.Time) error {
	if at.IsZero() {
		at = s.now()
	}
	at = at.UTC().Truncate(time.Millisecond)
	host := strings.TrimSpace(tr.ClientHost)
	if host == "" {
		host = "unknown"
	}
	return s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		userID, err := resolveTraceUserIDTx(ctx, tx, tr)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx,
			`INSERT INTO session (actor_id, session_id, first_seen_at, last_seen_at, last_host, user_id, updated_at)
			 VALUES ($1, $2, $3, $3, $4, $5, $3)
			 ON CONFLICT (actor_id, session_id) DO NOTHING`,
			tr.Actor, tr.SessionID, at, host, userID,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			return emitEventTx(ctx, tx, events, at, nil, nil, model.EventSessionCreated, tr.Actor+"/"+tr.SessionID, tr.Actor, tr.SessionID, nil)
		}
		_, err = tx.Exec(ctx,
			`UPDATE session
			 SET last_seen_at = GREATEST(last_seen_at, $1),
			     last_host = $2,
			     user_id = COALESCE($3, user_id)
			 WHERE actor_id = $4 AND session_id = $5`,
			at, host, userID, tr.Actor, tr.SessionID,
		)
		return err
	})
}

// ClearSessionWaiting clears a waiting state on the session if set.
func (s *Store) ClearSessionWaiting(ctx context.Context, actor, sessionID string) (model.Time, bool, error) {
	now := s.now()
	var cleared bool
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		tag, err := tx.Exec(ctx,
			`UPDATE session SET state = NULL, state_reason = NULL, state_at = NULL, updated_at = $1
			 WHERE actor_id = $2 AND session_id = $3 AND state IS NOT NULL`,
			now, actor, sessionID)
		if err != nil {
			return err
		}
		cleared = tag.RowsAffected() > 0
		if cleared {
			return emitEventTx(ctx, tx, events, now, nil, nil, model.EventSessionUpdated, actor+"/"+sessionID, actor, sessionID, map[string]any{
				"fields": []string{"state", "state_at", "state_reason"},
			})
		}
		return nil
	})
	if err != nil {
		return model.Time{}, false, err
	}
	return model.NewTime(now), cleared, nil
}

// sessionLastProjectSQL resolves the project key of the most recent recorded
// activity or claim left by the session.
const sessionLastProjectSQL = `(SELECT lp.key FROM (
	SELECT p.key AS key, a.at AS at
	FROM activity a JOIN issue ai ON ai.id = a.issue_id JOIN project p ON p.id = ai.project_id
	WHERE a.actor_id = s.actor_id AND a.session_id = s.session_id
	UNION ALL
	SELECT p.key, r.at
	FROM resource_activity r JOIN project p ON p.id = r.project_id
	WHERE r.actor_id = s.actor_id AND r.session_id = s.session_id
	UNION ALL
	SELECT p.key, d.at
	FROM document_activity d JOIN record_document rd ON d.target_type = 'record' AND rd.id = d.target_id JOIN project p ON p.id = rd.project_id
	WHERE d.actor_id = s.actor_id AND d.session_id = s.session_id
	UNION ALL
	SELECT p.key, d.at
	FROM document_activity d JOIN spec_document sd ON d.target_type = 'spec' AND sd.id = d.target_id JOIN project p ON p.id = sd.project_id
	WHERE d.actor_id = s.actor_id AND d.session_id = s.session_id
	UNION ALL
	SELECT p.key, sr.created_at
	FROM spec_revision sr JOIN spec_document sd ON sd.id = sr.spec_document_id JOIN project p ON p.id = sd.project_id
	WHERE sr.created_by = s.actor_id AND sr.session_id = s.session_id
	UNION ALL
	SELECT p.key, ic.claimed_at
	FROM issue_claim ic JOIN issue ci ON ci.id = ic.issue_id JOIN project p ON p.id = ci.project_id
	WHERE ic.actor_id = s.actor_id AND ic.session_id = s.session_id
	UNION ALL
	SELECT p.key, m.created_at
	FROM message m JOIN project p ON p.id = m.project_id
	WHERE m.created_by = s.actor_id AND m.created_session = s.session_id
) lp ORDER BY lp.at DESC LIMIT 1)`

// sessionEffectiveIssueSQL resolves a session's effective issue_id: the most
// recently claimed issue among its valid open claims (using $1=staleCutoff and
// $2=waitCutoff), falling back to session.issue_id.
const sessionEffectiveIssueSQL = `COALESCE(
	CASE WHEN s.last_seen_at >= $1 OR (s.state IS NOT NULL AND s.state_at IS NOT NULL AND s.state_at >= $2)
		THEN (SELECT ic.issue_id FROM issue_claim ic
			WHERE (ic.session_pk = s.id OR (ic.session_pk IS NULL AND ic.actor_id = s.actor_id AND ic.session_id = s.session_id))
			  AND ic.released_at IS NULL
			ORDER BY ic.claimed_at DESC, ic.id DESC LIMIT 1)
	END,
	s.issue_id
)`

const sessionSelectSQL = `SELECT s.id, s.actor_id, s.session_id, s.user_id, s.first_seen_at, s.last_seen_at, s.last_host,
	s.parent_actor_id, s.parent_session_id, s.role, i.key AS issue_key, s.location,
	s.state, s.state_reason, s.state_at, s.updated_at, ` + sessionLastProjectSQL + ` AS last_project
	FROM (SELECT s.*, ` + sessionEffectiveIssueSQL + ` AS effective_issue_id FROM session s) s
	LEFT JOIN issue i ON i.id = s.effective_issue_id`

func scanSession(row pgx.Row, nowStamp model.Time) (model.Session, error) {
	var sess model.Session
	var firstSeen, lastSeen, updatedAt time.Time
	var parentActor, parentSession *string
	var locRaw []byte
	var stateAt *time.Time
	if err := row.Scan(
		&sess.ID, &sess.Actor, &sess.SessionID, &sess.UserID, &firstSeen, &lastSeen, &sess.LastHost,
		&parentActor, &parentSession, &sess.Role, &sess.Issue, &locRaw,
		&sess.State, &sess.StateReason, &stateAt, &updatedAt, &sess.LastProject,
	); err != nil {
		return model.Session{}, err
	}
	sess.Named = model.SessionNamed(sess.SessionID)
	sess.FirstSeenAt = model.NewTime(firstSeen)
	sess.LastSeenAt = model.NewTime(lastSeen)
	sess.UpdatedAt = model.NewTime(updatedAt)
	sess.StateAt = toModelTimePtr(stateAt)
	sess.Stale = model.SessionStale(sess.LastSeenAt, nowStamp)
	sess.LocationConflicts = []model.SessionRef{}
	if parentActor != nil && parentSession != nil {
		sess.Parent = &model.SessionRef{Actor: *parentActor, SessionID: *parentSession}
	}
	if len(locRaw) > 0 {
		var loc model.SessionLocation
		if json.Unmarshal(locRaw, &loc) == nil {
			sess.Location = &loc
		}
	}
	return sess, nil
}

// attachLocationConflicts populates LocationConflicts on each session using
// all active (non-stale or WaitingValid within SessionWaitingHold) sessions.
func (s *Store) attachLocationConflicts(ctx context.Context, now time.Time, sessions ...*model.Session) error {
	needLookup := false
	for _, sess := range sessions {
		if sess == nil {
			continue
		}
		sess.LocationConflicts = []model.SessionRef{}
		if sess.Stale && !sess.WaitingValid(now) {
			continue
		}
		if _, ok := model.SessionLocationKey(sess.LastHost, sess.Location); ok {
			needLookup = true
		}
	}
	if !needLookup {
		return nil
	}
	staleCutoff := now.Add(-model.SessionStaleAfter)
	waitCutoff := now.Add(-model.SessionWaitingHold)
	rows, err := s.pool.Query(ctx,
		`SELECT actor_id, session_id, last_host, location
		 FROM session
		 WHERE location IS NOT NULL
		   AND (last_seen_at >= $1 OR (state IS NOT NULL AND state_at IS NOT NULL AND state_at >= $2))`,
		staleCutoff, waitCutoff,
	)
	if err != nil {
		return err
	}
	defer rows.Close()
	bucket := map[string][]model.SessionRef{}
	for rows.Next() {
		var actor, sessionID, lastHost string
		var locRaw []byte
		if err := rows.Scan(&actor, &sessionID, &lastHost, &locRaw); err != nil {
			return err
		}
		var loc model.SessionLocation
		if err := json.Unmarshal(locRaw, &loc); err != nil {
			continue
		}
		key, ok := model.SessionLocationKey(lastHost, &loc)
		if !ok {
			continue
		}
		bucket[key] = append(bucket[key], model.SessionRef{Actor: actor, SessionID: sessionID})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for k, refs := range bucket {
		sort.Slice(refs, func(i, j int) bool {
			if refs[i].Actor != refs[j].Actor {
				return refs[i].Actor < refs[j].Actor
			}
			return refs[i].SessionID < refs[j].SessionID
		})
		bucket[k] = refs
	}
	for _, sess := range sessions {
		if sess == nil || (sess.Stale && !sess.WaitingValid(now)) {
			continue
		}
		key, ok := model.SessionLocationKey(sess.LastHost, sess.Location)
		if !ok {
			continue
		}
		refs := bucket[key]
		if len(refs) == 0 {
			continue
		}
		conflicts := make([]model.SessionRef, 0, len(refs))
		for _, ref := range refs {
			if ref.Actor == sess.Actor && ref.SessionID == sess.SessionID {
				continue
			}
			conflicts = append(conflicts, ref)
		}
		sess.LocationConflicts = conflicts
	}
	return nil
}

// GetSession returns a session by actor and session ID along with its direct children.
func (s *Store) GetSession(ctx context.Context, actor, sessionID string) (model.Session, error) {
	now := s.now()
	nowStamp := model.NewTime(now)
	staleCutoff := now.Add(-model.SessionStaleAfter)
	waitCutoff := now.Add(-model.SessionWaitingHold)
	sess, err := scanSession(s.pool.QueryRow(ctx,
		sessionSelectSQL+` WHERE s.actor_id = $3 AND s.session_id = $4`,
		staleCutoff, waitCutoff, actor, sessionID,
	), nowStamp)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Session{}, ErrNotFound
	}
	if err != nil {
		return model.Session{}, err
	}
	rows, err := s.pool.Query(ctx,
		sessionSelectSQL+` WHERE s.parent_actor_id = $3 AND s.parent_session_id = $4
		 ORDER BY s.first_seen_at ASC, s.actor_id ASC, s.session_id ASC`,
		staleCutoff, waitCutoff, actor, sessionID,
	)
	if err != nil {
		return model.Session{}, err
	}
	children := []model.Session{}
	for rows.Next() {
		c, err := scanSession(rows, nowStamp)
		if err != nil {
			rows.Close()
			return model.Session{}, err
		}
		children = append(children, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return model.Session{}, err
	}
	ptrs := make([]*model.Session, 1+len(children))
	ptrs[0] = &sess
	for i := range children {
		ptrs[i+1] = &children[i]
	}
	if err := s.attachLocationConflicts(ctx, now, ptrs...); err != nil {
		return model.Session{}, err
	}
	sess.Children = &children
	return sess, nil
}

// ListSessions returns sessions matching filter ordered by last_seen_at descending.
func (s *Store) ListSessions(ctx context.Context, filter SessionFilter) ([]model.Session, int, error) {
	if filter.Project != "" {
		if _, err := s.GetProject(ctx, filter.Project); err != nil {
			return nil, 0, err
		}
	}
	now := s.now()
	nowStamp := model.NewTime(now)
	staleCutoff := now.Add(-model.SessionStaleAfter)
	waitCutoff := now.Add(-model.SessionWaitingHold)

	args := []any{staleCutoff, waitCutoff}
	var conds []string
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.Actor != "" {
		conds = append(conds, "x.actor_id = "+addArg(filter.Actor))
	}
	if filter.Parent != nil {
		conds = append(conds, "x.parent_actor_id = "+addArg(filter.Parent.Actor)+" AND x.parent_session_id = "+addArg(filter.Parent.SessionID))
	}
	if filter.Active != nil {
		if *filter.Active {
			conds = append(conds, "x.last_seen_at >= $1")
		} else {
			conds = append(conds, "x.last_seen_at < $1")
		}
	}
	if filter.Named != nil {
		if *filter.Named {
			conds = append(conds, "x.session_id !~ '^cli-[0-9]{8}$'")
		} else {
			conds = append(conds, "x.session_id ~ '^cli-[0-9]{8}$'")
		}
	}
	if filter.Waiting != nil {
		if *filter.Waiting {
			conds = append(conds, "x.state IS NOT NULL")
		} else {
			conds = append(conds, "x.state IS NULL")
		}
	}
	if filter.Project != "" {
		pk := model.NormalizeProjectKey(filter.Project)
		conds = append(conds, "x.last_project = "+addArg(pk))
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = " WHERE " + strings.Join(conds, " AND ")
	}
	baseFrom := ` FROM (` + sessionSelectSQL + `) x` + whereClause
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)`+baseFrom, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT x.id, x.actor_id, x.session_id, x.user_id, x.first_seen_at, x.last_seen_at, x.last_host,
	             x.parent_actor_id, x.parent_session_id, x.role, x.issue_key, x.location,
	             x.state, x.state_reason, x.state_at, x.updated_at, x.last_project` +
		baseFrom + ` ORDER BY x.last_seen_at DESC, x.actor_id ASC, x.session_id ASC`
	if filter.Limit > 0 {
		q += ` LIMIT ` + addArg(filter.Limit)
	}
	if filter.Offset > 0 {
		q += ` OFFSET ` + addArg(filter.Offset)
	}
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	items := []model.Session{}
	for rows.Next() {
		sess, err := scanSession(rows, nowStamp)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		items = append(items, sess)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	ptrs := make([]*model.Session, len(items))
	for i := range items {
		ptrs[i] = &items[i]
	}
	if err := s.attachLocationConflicts(ctx, now, ptrs...); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func checkPGSessionParentTx(ctx context.Context, tx pgx.Tx, self, ref model.SessionRef, verr *model.ValidationError) (bool, error) {
	cycle := func() (bool, error) {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "parent", Reason: "cycle", Message: "자기 자신이나 자기 자손 세션을 상위 세션으로 둘 수 없습니다.",
		})
		return false, nil
	}
	if ref == self {
		return cycle()
	}
	cur, seen := ref, map[model.SessionRef]bool{}
	for first := true; ; first = false {
		var pActor, pSess *string
		err := tx.QueryRow(ctx,
			`SELECT parent_actor_id, parent_session_id FROM session WHERE actor_id = $1 AND session_id = $2`,
			cur.Actor, cur.SessionID,
		).Scan(&pActor, &pSess)
		if errors.Is(err, pgx.ErrNoRows) {
			if first {
				verr.Fields = append(verr.Fields, model.FieldError{
					Field: "parent", Reason: "unknown_session",
					Message: "세션 " + ref.Actor + "/" + ref.SessionID + "가 없습니다.",
				})
				return false, nil
			}
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if pActor == nil || pSess == nil || seen[cur] {
			return true, nil
		}
		seen[cur] = true
		cur = model.SessionRef{Actor: *pActor, SessionID: *pSess}
		if cur == self {
			return cycle()
		}
	}
}

func resolvePGSessionIssueTx(ctx context.Context, tx pgx.Tx, key string, verr *model.ValidationError) (int64, bool, error) {
	if !model.ValidIssueKey(key) {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "issue", Reason: "invalid_value", Message: "이슈 키 형식이어야 합니다.",
		})
		return 0, false, nil
	}
	var id int64
	err := tx.QueryRow(ctx, `SELECT id FROM issue WHERE key = $1`, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "issue", Reason: "unknown_issue", Message: "이슈 " + key + "가 없습니다.",
		})
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// UpdateSession applies a partial update to an existing session.
func (s *Store) UpdateSession(ctx context.Context, tr Trace, actor, sessionID string, p SessionPatch) (model.Session, error) {
	self := model.SessionRef{Actor: actor, SessionID: sessionID}
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var curParentActor, curParentSess, curRole, curState, curStateReason *string
		var curIssueID *int64
		var curLocRaw []byte
		var curStateAt *time.Time
		err := tx.QueryRow(ctx,
			`SELECT parent_actor_id, parent_session_id, role, issue_id, location, state, state_reason, state_at
			 FROM session WHERE actor_id = $1 AND session_id = $2 FOR UPDATE`,
			actor, sessionID,
		).Scan(&curParentActor, &curParentSess, &curRole, &curIssueID, &curLocRaw, &curState, &curStateReason, &curStateAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}

		now := s.now()
		verr := &model.ValidationError{}
		var sets []string
		var args []any
		fieldSet := map[string]bool{}
		setCol := func(col string, v any) {
			args = append(args, v)
			sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
		}
		mark := func(fields ...string) {
			for _, f := range fields {
				fieldSet[f] = true
			}
		}

		if p.Parent.Set {
			if p.Parent.Value == nil {
				if curParentActor != nil {
					setCol("parent_actor_id", nil)
					setCol("parent_session_id", nil)
					mark("parent")
				}
			} else {
				ref := *p.Parent.Value
				ok, err := checkPGSessionParentTx(ctx, tx, self, ref, verr)
				if err != nil {
					return err
				}
				if ok && (curParentActor == nil || *curParentActor != ref.Actor || curParentSess == nil || *curParentSess != ref.SessionID) {
					setCol("parent_actor_id", ref.Actor)
					setCol("parent_session_id", ref.SessionID)
					mark("parent")
				}
			}
		}
		if p.Role.Set {
			if p.Role.Value == nil {
				if curRole != nil {
					setCol("role", nil)
					mark("role")
				}
			} else {
				if _, ok := model.ParseSessionRole(*p.Role.Value); !ok {
					verr.Fields = append(verr.Fields, model.FieldError{
						Field: "role", Reason: "invalid_value", Message: "main, subagent, runner 중 하나여야 합니다.",
					})
				} else if curRole == nil || *curRole != *p.Role.Value {
					setCol("role", *p.Role.Value)
					mark("role")
				}
			}
		}
		if p.Issue.Set {
			if p.Issue.Value == nil {
				if curIssueID != nil {
					setCol("issue_id", nil)
					mark("issue")
				}
			} else {
				iid, ok, err := resolvePGSessionIssueTx(ctx, tx, *p.Issue.Value, verr)
				if err != nil {
					return err
				}
				if ok && (curIssueID == nil || *curIssueID != iid) {
					setCol("issue_id", iid)
					mark("issue")
				}
			}
		}
		if p.Location.Set {
			if p.Location.Value == nil {
				if len(curLocRaw) > 0 {
					setCol("location", nil)
					mark("location")
				}
			} else {
				loc := *p.Location.Value
				if loc.RepoRemote != nil {
					remote := model.StripRemoteUserinfo(*loc.RepoRemote)
					loc.RepoRemote = &remote
				}
				loc.ReportedAt = model.NewTime(now)
				raw, err := json.Marshal(loc)
				if err != nil {
					return err
				}
				setCol("location", string(raw))
				mark("location")
			}
		}
		if p.State.Set {
			if p.State.Value == nil {
				if p.StateReason.Set && p.StateReason.Value != nil {
					verr.Fields = append(verr.Fields, model.FieldError{
						Field: "state_reason", Reason: "requires_state", Message: "대기 상태가 없을 때는 대기 사유를 설정할 수 없습니다.",
					})
				} else if curState != nil || curStateReason != nil || curStateAt != nil {
					setCol("state", nil)
					setCol("state_reason", nil)
					setCol("state_at", nil)
					mark("state", "state_reason", "state_at")
				}
			} else {
				st := *p.State.Value
				stateOK := model.ValidSessionState(st)
				if !stateOK {
					verr.Fields = append(verr.Fields, model.FieldError{
						Field: "state", Reason: "invalid_value", Message: "waiting_approval, waiting_input, waiting_external 중 하나여야 합니다.",
					})
				}
				var reason *string
				reasonOK := true
				if p.StateReason.Set && p.StateReason.Value != nil {
					cleaned, msg, ok := model.CleanSessionStateReason(*p.StateReason.Value)
					if !ok {
						reasonOK = false
						verr.Fields = append(verr.Fields, model.FieldError{Field: "state_reason", Reason: "invalid_value", Message: msg})
					} else {
						reason = &cleaned
					}
				}
				if stateOK && reasonOK {
					setCol("state", st)
					setCol("state_reason", reason)
					setCol("state_at", now)
					mark("state", "state_reason", "state_at")
				}
			}
		} else if p.StateReason.Set {
			if p.StateReason.Value == nil {
				if curStateReason != nil {
					setCol("state_reason", nil)
					mark("state_reason")
				}
			} else if curState == nil {
				verr.Fields = append(verr.Fields, model.FieldError{
					Field: "state_reason", Reason: "requires_state", Message: "대기 상태가 없을 때는 대기 사유를 설정할 수 없습니다.",
				})
			} else {
				cleaned, msg, ok := model.CleanSessionStateReason(*p.StateReason.Value)
				if !ok {
					verr.Fields = append(verr.Fields, model.FieldError{Field: "state_reason", Reason: "invalid_value", Message: msg})
				} else if curStateReason == nil || *curStateReason != cleaned {
					setCol("state_reason", cleaned)
					mark("state_reason")
				}
			}
		}

		if len(verr.Fields) > 0 {
			return verr
		}
		if len(sets) == 0 {
			return nil
		}
		setCol("updated_at", now)
		args = append(args, actor, sessionID)
		q := fmt.Sprintf("UPDATE session SET %s WHERE actor_id = $%d AND session_id = $%d",
			strings.Join(sets, ", "), len(args)-1, len(args))
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			return err
		}
		fields := make([]string, 0, len(fieldSet))
		for f := range fieldSet {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		return emitEventTx(ctx, tx, events, now, nil, nil, model.EventSessionUpdated, actor+"/"+sessionID, tr.Actor, tr.SessionID, map[string]any{
			"fields": fields,
		})
	})
	if err != nil {
		return model.Session{}, err
	}
	return s.GetSession(ctx, actor, sessionID)
}

// CreateChildSession registers a child session under the calling session for the same actor.
func (s *Store) CreateChildSession(ctx context.Context, tr Trace, in ChildSessionInput) (model.Session, error) {
	role := string(model.RoleSubagent)
	if in.Role != nil {
		role = *in.Role
	}
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		verr := &model.ValidationError{}
		if !model.ValidSessionID(in.SessionID) {
			verr.Fields = append(verr.Fields, model.FieldError{
				Field: "session_id", Reason: "invalid_value",
				Message: "세션 ID는 영문자나 숫자로 시작하고 영문자, 숫자, 점, 밑줄, 하이픈으로 된 128자 이하여야 합니다.",
			})
		}
		if _, ok := model.ParseSessionRole(role); !ok {
			verr.Fields = append(verr.Fields, model.FieldError{
				Field: "role", Reason: "invalid_value", Message: "main, subagent, runner 중 하나여야 합니다.",
			})
		}
		var issueID *int64
		if in.Issue != nil {
			iid, ok, err := resolvePGSessionIssueTx(ctx, tx, *in.Issue, verr)
			if err != nil {
				return err
			}
			if ok {
				issueID = &iid
			}
		}
		if len(verr.Fields) > 0 {
			return verr
		}
		if in.SessionID == tr.SessionID {
			return ErrSessionExists
		}
		var exists bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM session WHERE actor_id = $1 AND session_id = $2)`,
			tr.Actor, in.SessionID,
		).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrSessionExists
		}
		now := s.now()
		userID, err := resolveTraceUserIDTx(ctx, tx, tr)
		if err != nil {
			return err
		}
		host := strings.TrimSpace(tr.ClientHost)
		if host == "" {
			host = "unknown"
		}
		parentTag, err := tx.Exec(ctx,
			`INSERT INTO session (actor_id, session_id, first_seen_at, last_seen_at, last_host, user_id, updated_at)
			 VALUES ($1, $2, $3, $3, $4, $5, $3)
			 ON CONFLICT (actor_id, session_id) DO NOTHING`,
			tr.Actor, tr.SessionID, now, host, userID,
		)
		if err != nil {
			return err
		}
		if parentTag.RowsAffected() > 0 {
			if err := emitEventTx(ctx, tx, events, now, nil, nil, model.EventSessionCreated, tr.Actor+"/"+tr.SessionID, tr.Actor, tr.SessionID, nil); err != nil {
				return err
			}
		} else if userID != nil {
			if _, err := tx.Exec(ctx,
				`UPDATE session SET user_id = COALESCE(user_id, $1) WHERE actor_id = $2 AND session_id = $3`,
				userID, tr.Actor, tr.SessionID,
			); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO session (
				actor_id, session_id, first_seen_at, last_seen_at, last_host, user_id,
				parent_actor_id, parent_session_id, role, issue_id, updated_at
			) VALUES ($1, $2, $3, $3, $4, $5, $6, $7, $8, $9, $3)`,
			tr.Actor, in.SessionID, now, host, userID, tr.Actor, tr.SessionID, role, issueID,
		); err != nil {
			if isUniqueViolation(err) {
				return ErrSessionExists
			}
			return err
		}
		if err := emitEventTx(ctx, tx, events, now, nil, nil, model.EventSessionCreated, tr.Actor+"/"+in.SessionID, tr.Actor, tr.SessionID, nil); err != nil {
			return err
		}
		roleTag, err := tx.Exec(ctx,
			`UPDATE session SET role = 'main', updated_at = $1
			 WHERE actor_id = $2 AND session_id = $3 AND role IS NULL`,
			now, tr.Actor, tr.SessionID,
		)
		if err != nil {
			return err
		}
		if roleTag.RowsAffected() > 0 {
			if err := emitEventTx(ctx, tx, events, now, nil, nil, model.EventSessionUpdated, tr.Actor+"/"+tr.SessionID, tr.Actor, tr.SessionID, map[string]any{
				"fields": []string{"role"},
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return model.Session{}, err
	}
	return s.GetSession(ctx, tr.Actor, in.SessionID)
}

type pgOpenClaim struct {
	id         int64
	actor      string
	sessionID  string
	clientHost *string
	userID     *string
	claimedAt  time.Time
	reason     *string
	lastSeen   *time.Time
	state      *string
	stateAt    *time.Time
}

func (c *pgOpenClaim) validAt(now time.Time) bool {
	if c == nil || c.lastSeen == nil {
		return false
	}
	return SessionAlive(*c.lastSeen, c.state, c.stateAt, now)
}

func getOpenClaimTx(ctx context.Context, tx pgx.Tx, issueID int64) (*pgOpenClaim, error) {
	var c pgOpenClaim
	err := tx.QueryRow(ctx,
		`SELECT ic.id, ic.actor_id, ic.session_id, ic.client_host, ic.user_id, ic.claimed_at, ic.reason,
		        s.last_seen_at, s.state, s.state_at
		 FROM issue_claim ic
		 LEFT JOIN session s ON (s.id = ic.session_pk OR (ic.session_pk IS NULL AND s.actor_id = ic.actor_id AND s.session_id = ic.session_id))
		 WHERE ic.issue_id = $1 AND ic.released_at IS NULL
		 FOR UPDATE OF ic`, issueID,
	).Scan(&c.id, &c.actor, &c.sessionID, &c.clientHost, &c.userID, &c.claimedAt, &c.reason, &c.lastSeen, &c.state, &c.stateAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func insertIssueClaimTx(
	ctx context.Context, tx pgx.Tx, events *[]model.Event,
	projectID int64, projectKey string, issueID int64, issueKey string,
	tr Trace, sessionPK int64, userID *string, reason *string, now time.Time,
) (int64, error) {
	host := strings.TrimSpace(tr.ClientHost)
	var hostPtr *string
	if host != "" {
		hostPtr = &host
	}
	var newID int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO issue_claim (issue_id, actor_id, session_id, session_pk, user_id, client_host, claimed_at, reason)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 RETURNING id`,
		issueID, tr.Actor, tr.SessionID, sessionPK, userID, hostPtr, now, reason,
	).Scan(&newID); err != nil {
		return 0, err
	}
	pk := projectKey
	if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventClaimAcquired, issueKey, tr.Actor, tr.SessionID, map[string]any{
		"claim_id": newID,
	}); err != nil {
		return 0, err
	}
	if err := ensureClaimWorkSpanTx(ctx, tx, events, projectID, projectKey, issueID, issueKey, newID, tr, sessionPK, userID, now); err != nil {
		return 0, err
	}
	return newID, nil
}

func releaseIssueClaimTx(
	ctx context.Context, tx pgx.Tx, events *[]model.Event,
	projectID int64, projectKey string, issueKey string, claimID int64,
	tr Trace, now time.Time, outcome string, reason *string,
) error {
	if _, err := tx.Exec(ctx,
		`UPDATE issue_claim SET released_at = $1, outcome = $2, reason = $3 WHERE id = $4`,
		now, outcome, reason, claimID,
	); err != nil {
		return err
	}
	pk := projectKey
	if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventClaimReleased, issueKey, tr.Actor, tr.SessionID, map[string]any{
		"claim_id": claimID,
		"outcome":  outcome,
	}); err != nil {
		return err
	}
	return closeClaimWorkSpanTx(ctx, tx, events, projectID, projectKey, issueKey, claimID, tr, now, outcome)
}

func syncClaimOnStatusChangeTx(
	ctx context.Context, tx pgx.Tx, events *[]model.Event,
	projectID int64, projectKey string, issueID int64, issueKey string,
	tr Trace, kind model.ActorKind, sessionPK int64, userID *string,
	nextStatus model.IssueStatus, statusReason *string,
	open *pgOpenClaim, valid bool, now time.Time,
) error {
	if open == nil {
		if nextStatus == model.StatusDoing {
			_, err := insertIssueClaimTx(ctx, tx, events, projectID, projectKey, issueID, issueKey, tr, sessionPK, userID, nil, now)
			return err
		}
		return nil
	}
	sameSession := open.actor == tr.Actor && open.sessionID == tr.SessionID
	if sameSession {
		switch nextStatus {
		case model.StatusDone, model.StatusReview:
			return releaseIssueClaimTx(ctx, tx, events, projectID, projectKey, issueKey, open.id, tr, now, model.ClaimOutcomeDone, nil)
		case model.StatusBacklog, model.StatusCancelled, model.StatusDeleted:
			return releaseIssueClaimTx(ctx, tx, events, projectID, projectKey, issueKey, open.id, tr, now, model.ClaimOutcomeAbandoned, nil)
		case model.StatusDoing:
			if valid {
				return nil
			}
			if err := releaseIssueClaimTx(ctx, tx, events, projectID, projectKey, issueKey, open.id, tr, now, model.ClaimOutcomeExpired, nil); err != nil {
				return err
			}
			_, err := insertIssueClaimTx(ctx, tx, events, projectID, projectKey, issueID, issueKey, tr, sessionPK, userID, nil, now)
			return err
		}
		return nil
	}
	if valid {
		if kind != model.ActorUser {
			return &ErrIssueClaimed{Actor: open.actor, SessionID: open.sessionID}
		}
		if err := releaseIssueClaimTx(ctx, tx, events, projectID, projectKey, issueKey, open.id, tr, now, model.ClaimOutcomeTakenOver, statusReason); err != nil {
			return err
		}
	} else {
		if err := releaseIssueClaimTx(ctx, tx, events, projectID, projectKey, issueKey, open.id, tr, now, model.ClaimOutcomeExpired, nil); err != nil {
			return err
		}
	}
	if nextStatus == model.StatusDoing {
		_, err := insertIssueClaimTx(ctx, tx, events, projectID, projectKey, issueID, issueKey, tr, sessionPK, userID, nil, now)
		return err
	}
	return nil
}

// ClaimIssue atomically acquires an active claim on an issue for the calling session.
func (s *Store) ClaimIssue(ctx context.Context, tr Trace, issueKey string, reason string) (model.IssueClaim, bool, error) {
	var reasonPtr *string
	if reason != "" {
		cleaned, msg, ok := model.CleanClaimReason(reason)
		if !ok {
			return model.IssueClaim{}, false, violation("reason", "invalid_value", msg)
		}
		reasonPtr = &cleaned
	}
	var out model.IssueClaim
	var created bool
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var issueID, projectID int64
		var projectKey, projectStatus string
		err := tx.QueryRow(ctx,
			`SELECT i.id, i.project_id, p.key, p.status
			 FROM issue i JOIN project p ON p.id = i.project_id
			 WHERE i.key = $1 FOR UPDATE OF i`, issueKey,
		).Scan(&issueID, &projectID, &projectKey, &projectStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}
		now := s.now()
		open, err := getOpenClaimTx(ctx, tx, issueID)
		if err != nil {
			return err
		}
		if open != nil {
			if open.validAt(now) {
				if open.actor == tr.Actor && open.sessionID == tr.SessionID {
					sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
					if err != nil {
						return err
					}
					if err := ensureClaimWorkSpanTx(ctx, tx, events, projectID, projectKey, issueID, issueKey, open.id, tr, sessionPK, userID, now); err != nil {
						return err
					}
					out = model.IssueClaim{
						ID:         open.id,
						Issue:      issueKey,
						Actor:      open.actor,
						SessionID:  open.sessionID,
						ClientHost: open.clientHost,
						UserID:     open.userID,
						ClaimedAt:  model.NewTime(open.claimedAt),
						Reason:     open.reason,
						Active:     true,
					}
					created = false
					return nil
				}
				return &ErrIssueClaimed{Actor: open.actor, SessionID: open.sessionID}
			}
			if err := releaseIssueClaimTx(ctx, tx, events, projectID, projectKey, issueKey, open.id, tr, now, model.ClaimOutcomeExpired, nil); err != nil {
				return err
			}
		}

		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		newID, err := insertIssueClaimTx(ctx, tx, events, projectID, projectKey, issueID, issueKey, tr, sessionPK, userID, reasonPtr, now)
		if err != nil {
			return err
		}
		var hostPtr *string
		if h := strings.TrimSpace(tr.ClientHost); h != "" {
			hostPtr = &h
		}
		out = model.IssueClaim{
			ID:         newID,
			Issue:      issueKey,
			Actor:      tr.Actor,
			SessionID:  tr.SessionID,
			ClientHost: hostPtr,
			UserID:     userID,
			ClaimedAt:  model.NewTime(now),
			Reason:     reasonPtr,
			Active:     true,
		}
		created = true
		return nil
	})
	return out, created, err
}

// ReleaseIssueClaim releases an open claim on an issue.
func (s *Store) ReleaseIssueClaim(ctx context.Context, tr Trace, issueKey string, outcome string, reason *string) (model.IssueClaim, error) {
	if outcome == "" {
		outcome = model.ClaimOutcomeAbandoned
	}
	if outcome != model.ClaimOutcomeDone && outcome != model.ClaimOutcomeAbandoned {
		return model.IssueClaim{}, violation("outcome", "invalid_value", "done 또는 abandoned여야 합니다.")
	}
	var cleanedReason *string
	if reason != nil {
		cleaned, msg, ok := model.CleanClaimReason(*reason)
		if !ok {
			return model.IssueClaim{}, violation("reason", "invalid_value", msg)
		}
		cleanedReason = &cleaned
	}
	var out model.IssueClaim
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var actorKind string
		if err := tx.QueryRow(ctx, `SELECT kind FROM actor WHERE id = $1`, tr.Actor).Scan(&actorKind); err != nil {
			return err
		}
		var issueID, projectID int64
		var projectKey, projectStatus string
		err := tx.QueryRow(ctx,
			`SELECT i.id, i.project_id, p.key, p.status
			 FROM issue i JOIN project p ON p.id = i.project_id
			 WHERE i.key = $1`, issueKey,
		).Scan(&issueID, &projectID, &projectKey, &projectStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}
		var claimID int64
		var holderActor, holderSession string
		var clientHost, userID *string
		var claimedAt time.Time
		err = tx.QueryRow(ctx,
			`SELECT id, actor_id, session_id, client_host, user_id, claimed_at
			 FROM issue_claim
			 WHERE issue_id = $1 AND released_at IS NULL
			 FOR UPDATE`, issueID,
		).Scan(&claimID, &holderActor, &holderSession, &clientHost, &userID, &claimedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if (holderActor != tr.Actor || holderSession != tr.SessionID) && model.ActorKind(actorKind) != model.ActorUser {
			return ErrClaimForbidden
		}
		now := s.now()
		if _, _, err := EnsureSessionAt(ctx, tx, tr, now); err != nil {
			return err
		}
		if err := releaseIssueClaimTx(ctx, tx, events, projectID, projectKey, issueKey, claimID, tr, now, outcome, cleanedReason); err != nil {
			return err
		}
		rel := model.NewTime(now)
		oc := outcome
		out = model.IssueClaim{
			ID:         claimID,
			Issue:      issueKey,
			Actor:      holderActor,
			SessionID:  holderSession,
			ClientHost: clientHost,
			UserID:     userID,
			ClaimedAt:  model.NewTime(claimedAt),
			ReleasedAt: &rel,
			Outcome:    &oc,
			Reason:     cleanedReason,
			Active:     false,
		}
		return nil
	})
	return out, err
}

func messageAge(created, now time.Time) string {
	d := now.Sub(created)
	switch {
	case d < time.Hour:
		m := int(d / time.Minute)
		if m < 0 {
			m = 0
		}
		return fmt.Sprintf("%dm", m)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
}

const messageCols = `m.id, p.key, m.to_label, m.to_actor, m.to_session_id, m.to_role,
	i.key, m.reply_to_id,
	(SELECT COUNT(*) FROM message r WHERE r.reply_to_id = m.id),
	m.title, m.body, m.created_at, m.created_by, m.created_session, m.created_host, m.user_id,
	m.expires_at, m.deleted_at, m.deleted_by, m.deleted_session_pk, m.deleted_host`

const messageFrom = ` FROM message m JOIN project p ON p.id = m.project_id LEFT JOIN issue i ON i.id = m.issue_id`

type messageRow struct {
	msg              model.Message
	deletedSessionPK *int64
}

func scanMessageRow(row pgx.Row, now time.Time, withBody bool) (messageRow, error) {
	var r messageRow
	var toActor, toSession *string
	var body string
	var createdAt, expiresAt time.Time
	var deletedAt *time.Time
	if err := row.Scan(
		&r.msg.ID, &r.msg.Project, &r.msg.To, &toActor, &toSession, &r.msg.ToRole,
		&r.msg.Issue, &r.msg.ReplyTo, &r.msg.ReplyCount,
		&r.msg.Title, &body, &createdAt, &r.msg.CreatedBy, &r.msg.CreatedSession, &r.msg.CreatedHost, &r.msg.UserID,
		&expiresAt, &deletedAt, &r.msg.DeletedBy, &r.deletedSessionPK, &r.msg.DeletedHost,
	); err != nil {
		return messageRow{}, err
	}
	if toActor != nil && toSession != nil {
		r.msg.ToSession = &model.SessionRef{Actor: *toActor, SessionID: *toSession}
	}
	if withBody {
		r.msg.Body = &body
	}
	r.msg.CreatedAt = model.NewTime(createdAt)
	r.msg.ExpiresAt = model.NewTime(expiresAt)
	r.msg.DeletedAt = toModelTimePtr(deletedAt)
	r.msg.Age = messageAge(createdAt, now)
	switch {
	case deletedAt != nil:
		r.msg.State = model.MessageDeleted
	case !expiresAt.After(now):
		r.msg.State = model.MessageExpired
	default:
		r.msg.State = model.MessageActive
	}
	return r, nil
}

func hydrateMessageSessions(ctx context.Context, q Querier, rows []messageRow, now time.Time) ([]model.Message, error) {
	ids := make([]int64, 0, len(rows))
	for i := range rows {
		ids = appendSessionID(ids, rows[i].deletedSessionPK)
	}
	summaries, err := LoadSessionSummaries(ctx, q, ids, now)
	if err != nil {
		return nil, err
	}
	items := make([]model.Message, len(rows))
	for i := range rows {
		m := rows[i].msg
		m.DeletedSession = CloneSessionSummary(summaries, rows[i].deletedSessionPK)
		items[i] = m
	}
	return items, nil
}

// CreateMessage inserts a message in an active project with full routing validation.
func (s *Store) CreateMessage(ctx context.Context, tr Trace, projectKey string, in CreateMessageInput) (model.Message, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	if model.IsPersonalScopeAlias(projectKey) {
		return model.Message{}, ErrProjectScopeRequired
	}
	verr := &model.ValidationError{}
	if err := model.ValidateMessage(in.To, in.Title, in.Body, in.TTL); err != nil {
		var ve *model.ValidationError
		if errors.As(err, &ve) {
			verr.Fields = append(verr.Fields, ve.Fields...)
		} else {
			return model.Message{}, err
		}
	}
	ttl, _ := model.MessageTTL(in.TTL)
	if in.ToRole != "" {
		if _, ok := model.ParseSessionRole(in.ToRole); !ok {
			verr.Fields = append(verr.Fields, model.FieldError{
				Field: "to_role", Reason: "invalid_value", Message: "역할은 main, subagent, runner 중 하나여야 합니다.",
			})
		}
	}
	if in.ReplyTo != nil && *in.ReplyTo < 1 {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "reply_to", Reason: "invalid_value", Message: "답장 대상 메시지 ID는 1 이상의 정수여야 합니다.",
		})
	}

	var out model.Message
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		proj, err := getProjectTx(ctx, tx, projectKey, false)
		if err != nil {
			return err
		}
		if proj.ScopeKind != model.ScopeProject {
			return ErrProjectScopeRequired
		}
		if proj.Status != model.ProjectActive {
			return ErrProjectNotActive
		}
		var toLabel, toActor, toSessionID, toRole *string
		if in.To != "" {
			v := in.To
			toLabel = &v
		}
		if in.ToSession != nil {
			if !model.ValidActorID(in.ToSession.Actor) || !model.ValidSessionID(in.ToSession.SessionID) {
				verr.Fields = append(verr.Fields, model.FieldError{
					Field: "to_session", Reason: "invalid_value", Message: "행위자와 세션 ID 형식이 맞지 않습니다.",
				})
			} else {
				var exists bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM actor WHERE id = $1)`, in.ToSession.Actor).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					verr.Fields = append(verr.Fields, model.FieldError{
						Field: "to_session", Reason: "unknown_actor", Message: "행위자 " + in.ToSession.Actor + "가 없습니다.",
					})
				} else {
					a, sid := in.ToSession.Actor, in.ToSession.SessionID
					toActor, toSessionID = &a, &sid
				}
			}
		}
		if in.ToRole != "" {
			r := in.ToRole
			toRole = &r
		}
		var issueID *int64
		var issueKeyPtr *string
		if in.Issue != "" {
			var iid, issProjID int64
			err := tx.QueryRow(ctx, `SELECT id, project_id FROM issue WHERE key = $1`, in.Issue).Scan(&iid, &issProjID)
			if errors.Is(err, pgx.ErrNoRows) {
				verr.Fields = append(verr.Fields, model.FieldError{
					Field: "issue", Reason: "unknown_issue", Message: "이슈 " + in.Issue + "가 없습니다.",
				})
			} else if err != nil {
				return err
			} else if issProjID != proj.ID {
				verr.Fields = append(verr.Fields, model.FieldError{
					Field: "issue", Reason: "project_mismatch", Message: "이슈 " + in.Issue + "는 이 프로젝트의 이슈가 아닙니다.",
				})
			} else {
				issueID = &iid
				ik := in.Issue
				issueKeyPtr = &ik
			}
		}
		if in.ReplyTo != nil && *in.ReplyTo >= 1 {
			var parentProjID int64
			err := tx.QueryRow(ctx, `SELECT project_id FROM message WHERE id = $1`, *in.ReplyTo).Scan(&parentProjID)
			if errors.Is(err, pgx.ErrNoRows) {
				verr.Fields = append(verr.Fields, model.FieldError{
					Field: "reply_to", Reason: "unknown_message", Message: fmt.Sprintf("메시지 %d가 없습니다.", *in.ReplyTo),
				})
			} else if err != nil {
				return err
			} else if parentProjID != proj.ID {
				verr.Fields = append(verr.Fields, model.FieldError{
					Field: "reply_to", Reason: "project_mismatch", Message: fmt.Sprintf("메시지 %d는 이 프로젝트의 메시지가 아닙니다.", *in.ReplyTo),
				})
			}
		}
		if len(verr.Fields) > 0 {
			return verr
		}

		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		expiresAt := now.Add(ttl)
		var id int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO message (
				project_id, to_label, to_actor, to_session_id, to_role,
				issue_id, reply_to_id, title, body,
				created_at, created_by, created_session, created_host, session_pk, user_id, expires_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			RETURNING id`,
			proj.ID, toLabel, toActor, toSessionID, toRole,
			issueID, in.ReplyTo, in.Title, in.Body,
			now, tr.Actor, tr.SessionID, tr.ClientHost, sessionPK, userID, expiresAt,
		).Scan(&id); err != nil {
			return err
		}
		pk := proj.Key
		if err := emitEventTx(ctx, tx, events, now, &proj.ID, &pk, model.EventMessageCreated, fmt.Sprintf("%d", id), tr.Actor, tr.SessionID, nil); err != nil {
			return err
		}
		body := in.Body
		out = model.Message{
			ID:             id,
			Project:        proj.Key,
			To:             toLabel,
			ToSession:      in.ToSession,
			ToRole:         toRole,
			Issue:          issueKeyPtr,
			ReplyTo:        in.ReplyTo,
			Title:          in.Title,
			Body:           &body,
			State:          model.MessageActive,
			Age:            messageAge(now, now),
			CreatedAt:      model.NewTime(now),
			CreatedBy:      tr.Actor,
			CreatedSession: tr.SessionID,
			CreatedHost:    tr.ClientHost,
			UserID:         userID,
			ExpiresAt:      model.NewTime(expiresAt),
		}
		return nil
	})
	return out, err
}

// GetMessage returns a message by ID together with its reads and direct replies.
func (s *Store) GetMessage(ctx context.Context, messageID int64) (model.Message, error) {
	now := s.now()
	mr, err := scanMessageRow(s.pool.QueryRow(ctx, `SELECT `+messageCols+messageFrom+` WHERE m.id = $1`, messageID), now, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Message{}, ErrNotFound
	}
	if err != nil {
		return model.Message{}, err
	}
	readRows, err := s.pool.Query(ctx,
		`SELECT message_id, reader, read_at, read_by, read_session, read_host, user_id
		 FROM message_read WHERE message_id = $1 ORDER BY read_at ASC, reader ASC`, messageID)
	if err != nil {
		return model.Message{}, err
	}
	reads := []model.MessageRead{}
	for readRows.Next() {
		var r model.MessageRead
		var readAt time.Time
		if err := readRows.Scan(&r.MessageID, &r.Reader, &readAt, &r.ReadBy, &r.ReadSession, &r.ReadHost, &r.UserID); err != nil {
			readRows.Close()
			return model.Message{}, err
		}
		r.ReadAt = model.NewTime(readAt)
		reads = append(reads, r)
	}
	readRows.Close()
	if err := readRows.Err(); err != nil {
		return model.Message{}, err
	}

	replyRows, err := s.pool.Query(ctx,
		`SELECT `+messageCols+messageFrom+` WHERE m.reply_to_id = $1 ORDER BY m.created_at ASC, m.id ASC`, messageID)
	if err != nil {
		return model.Message{}, err
	}
	var scannedReplies []messageRow
	for replyRows.Next() {
		rep, err := scanMessageRow(replyRows, now, true)
		if err != nil {
			replyRows.Close()
			return model.Message{}, err
		}
		scannedReplies = append(scannedReplies, rep)
	}
	replyRows.Close()
	if err := replyRows.Err(); err != nil {
		return model.Message{}, err
	}
	allRows := make([]messageRow, 0, 1+len(scannedReplies))
	allRows = append(allRows, mr)
	allRows = append(allRows, scannedReplies...)
	hydrated, err := hydrateMessageSessions(ctx, s.pool, allRows, now)
	if err != nil {
		return model.Message{}, err
	}
	m := hydrated[0]
	m.Reads = reads
	replies := hydrated[1:]
	if replies == nil {
		replies = []model.Message{}
	}
	m.Replies = &replies
	return m, nil
}

// ListMessages lists project messages matching filter and returns the total count before pagination.
func (s *Store) ListMessages(ctx context.Context, projectKey string, filter MessageFilter) ([]model.Message, int, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	if _, err := s.GetProject(ctx, projectKey); err != nil {
		return nil, 0, err
	}
	now := s.now()
	args := []any{projectKey}
	conds := []string{"p.key = $1"}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.To != "" {
		conds = append(conds, "LOWER(m.to_label) = LOWER("+addArg(filter.To)+")")
	}
	if filter.ToSession != nil {
		conds = append(conds, "m.to_actor = "+addArg(filter.ToSession.Actor)+" AND m.to_session_id = "+addArg(filter.ToSession.SessionID))
	} else if !filter.All && filter.Viewer != nil {
		conds = append(conds, "(m.to_actor IS NULL OR (m.to_actor = "+addArg(filter.Viewer.Actor)+" AND m.to_session_id = "+addArg(filter.Viewer.SessionID)+"))")
	}
	if filter.ToRole != "" {
		conds = append(conds, "m.to_role = "+addArg(filter.ToRole))
	}
	if filter.Issue != "" {
		conds = append(conds, "i.key = "+addArg(filter.Issue))
	}
	if filter.ReplyTo != nil {
		conds = append(conds, "m.reply_to_id = "+addArg(*filter.ReplyTo))
	}
	if !filter.All {
		conds = append(conds, "m.deleted_at IS NULL", "m.expires_at > "+addArg(now))
	}
	if filter.UnreadBy != "" {
		conds = append(conds, "NOT EXISTS (SELECT 1 FROM message_read mr WHERE mr.message_id = m.id AND LOWER(mr.reader) = LOWER("+addArg(filter.UnreadBy)+"))")
	}
	whereClause := " WHERE " + strings.Join(conds, " AND ")
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)`+messageFrom+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + messageCols + messageFrom + whereClause + ` ORDER BY m.created_at DESC, m.id DESC`
	if filter.Limit > 0 {
		q += ` LIMIT ` + addArg(filter.Limit)
	}
	if filter.Offset > 0 {
		q += ` OFFSET ` + addArg(filter.Offset)
	}
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var scanned []messageRow
	for rows.Next() {
		mr, err := scanMessageRow(rows, now, false)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		scanned = append(scanned, mr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	items, err := hydrateMessageSessions(ctx, s.pool, scanned, now)
	return items, total, err
}

// MarkMessageRead records that reader acknowledged messageID. Duplicate acks
// return the existing receipt without re-emitting a message.read event.
func (s *Store) MarkMessageRead(ctx context.Context, tr Trace, messageID int64, reader string) (model.MessageRead, error) {
	if err := model.ValidateMessageReader(reader); err != nil {
		return model.MessageRead{}, err
	}
	var out model.MessageRead
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var projectID int64
		var projectKey string
		err := tx.QueryRow(ctx,
			`SELECT m.project_id, p.key FROM message m JOIN project p ON p.id = m.project_id WHERE m.id = $1`, messageID,
		).Scan(&projectID, &projectKey)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		var readAt time.Time
		var readBy, readSess, readHost string
		var readUserID *string
		err = tx.QueryRow(ctx,
			`INSERT INTO message_read (message_id, reader, read_at, read_by, read_session, read_host, session_pk, user_id)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			 ON CONFLICT (message_id, reader) DO NOTHING
			 RETURNING read_at, read_by, read_session, read_host, user_id`,
			messageID, reader, now, tr.Actor, tr.SessionID, tr.ClientHost, sessionPK, userID,
		).Scan(&readAt, &readBy, &readSess, &readHost, &readUserID)
		inserted := err == nil
		if errors.Is(err, pgx.ErrNoRows) {
			if err := tx.QueryRow(ctx,
				`SELECT read_at, read_by, read_session, read_host, user_id
				 FROM message_read WHERE message_id = $1 AND reader = $2`,
				messageID, reader,
			).Scan(&readAt, &readBy, &readSess, &readHost, &readUserID); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if inserted {
			pk := projectKey
			if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventMessageRead, fmt.Sprintf("%d", messageID), tr.Actor, tr.SessionID, map[string]any{
				"reader": reader,
			}); err != nil {
				return err
			}
		}
		out = model.MessageRead{
			MessageID:   messageID,
			Reader:      reader,
			ReadAt:      model.NewTime(readAt),
			ReadBy:      readBy,
			ReadSession: readSess,
			ReadHost:    readHost,
			UserID:      readUserID,
		}
		return nil
	})
	return out, err
}

// DeleteMessage soft-deletes a message.
func (s *Store) DeleteMessage(ctx context.Context, tr Trace, messageID int64) (model.Message, error) {
	var out model.Message
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var projectID int64
		var projectKey string
		var title, body, createdBy, createdSession, createdHost string
		var msgUserID *string
		var createdAt, expiresAt time.Time
		var deletedAt *time.Time
		var deletedBy, deletedHost *string
		var deletedSessionPK *int64
		err := tx.QueryRow(ctx,
			`SELECT m.project_id, p.key, m.title, m.body, m.created_at, m.created_by,
			        m.created_session, m.created_host, m.user_id, m.expires_at,
			        m.deleted_at, m.deleted_by, m.deleted_session_pk, m.deleted_host
			 FROM message m JOIN project p ON p.id = m.project_id
			 WHERE m.id = $1 FOR UPDATE OF m`, messageID,
		).Scan(
			&projectID, &projectKey, &title, &body, &createdAt, &createdBy,
			&createdSession, &createdHost, &msgUserID, &expiresAt,
			&deletedAt, &deletedBy, &deletedSessionPK, &deletedHost,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := s.now()
		if deletedAt == nil {
			sessionPK, _, err := EnsureSessionAt(ctx, tx, tr, now)
			if err != nil {
				return err
			}
			var delHost *string
			if h := strings.TrimSpace(tr.ClientHost); h != "" {
				delHost = &h
			}
			if _, err := tx.Exec(ctx,
				`UPDATE message SET deleted_at = $1, deleted_by = $2, deleted_session_pk = $3, deleted_host = $4 WHERE id = $5`,
				now, tr.Actor, sessionPK, delHost, messageID,
			); err != nil {
				return err
			}
			deletedAt = &now
			a := tr.Actor
			deletedBy = &a
			spk := sessionPK
			deletedSessionPK = &spk
			deletedHost = delHost
			pk := projectKey
			if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventMessageDeleted, fmt.Sprintf("%d", messageID), tr.Actor, tr.SessionID, nil); err != nil {
				return err
			}
		}
		summaries, err := LoadSessionSummaries(ctx, tx, appendSessionID(nil, deletedSessionPK), now)
		if err != nil {
			return err
		}
		out = model.Message{
			ID:             messageID,
			Project:        projectKey,
			Title:          title,
			Body:           &body,
			State:          model.MessageDeleted,
			Age:            messageAge(createdAt, now),
			CreatedAt:      model.NewTime(createdAt),
			CreatedBy:      createdBy,
			CreatedSession: createdSession,
			CreatedHost:    createdHost,
			UserID:         msgUserID,
			ExpiresAt:      model.NewTime(expiresAt),
			DeletedAt:      toModelTimePtr(deletedAt),
			DeletedBy:      deletedBy,
			DeletedSession: CloneSessionSummary(summaries, deletedSessionPK),
			DeletedHost:    deletedHost,
		}
		return nil
	})
	return out, err
}

// LatestEventID returns the highest event ID or 0 if no events exist.
func (s *Store) LatestEventID(ctx context.Context) (int64, error) {
	var id int64
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM event`).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// ListEvents returns events with id > filter.After in ascending ID order.
func (s *Store) ListEvents(ctx context.Context, filter EventFilter) ([]model.Event, int64, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	args := []any{filter.After}
	conds := []string{"e.id > $1"}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.Project != "" {
		conds = append(conds, "p.key = "+addArg(model.NormalizeProjectKey(filter.Project)))
	}
	if len(filter.Kinds) > 0 {
		conds = append(conds, "e.kind = ANY("+addArg(filter.Kinds)+")")
	}
	q := `SELECT e.id, e.at, p.key, e.kind, e.subject, e.actor, e.session_id, e.data
	      FROM event e
	      LEFT JOIN project p ON p.id = e.project_id
	      WHERE ` + strings.Join(conds, " AND ") + `
	      ORDER BY e.id ASC
	      LIMIT ` + addArg(limit)
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, filter.After, err
	}
	defer rows.Close()
	items := []model.Event{}
	nextAfter := filter.After
	for rows.Next() {
		var ev model.Event
		var at time.Time
		var dataRaw []byte
		if err := rows.Scan(&ev.ID, &at, &ev.Project, &ev.Kind, &ev.Subject, &ev.Actor, &ev.SessionID, &dataRaw); err != nil {
			return nil, filter.After, err
		}
		ev.At = model.NewTime(at)
		if len(dataRaw) == 0 {
			ev.Data = json.RawMessage("{}")
		} else {
			ev.Data = json.RawMessage(append([]byte(nil), dataRaw...))
		}
		if ev.ID > nextAfter {
			nextAfter = ev.ID
		}
		items = append(items, ev)
	}
	return items, nextAfter, rows.Err()
}
