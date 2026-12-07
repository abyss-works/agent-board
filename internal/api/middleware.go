package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/store"
	pgstore "github.com/wsk0715/agent-board/internal/store/pg"
)

const (
	headerActor      = "X-Actor"
	headerSessionID  = "X-Session-Id"
	headerClientHost = "X-Client-Host"
	headerModel      = "X-Model"
	logValueLimit    = 128
)

type ctxKey int

const (
	ctxTrace ctxKey = iota
	ctxReqInfo
	ctxCredential
	ctxKeepWaiting
)

// waitingControl lets a route opt out of automatic waiting-state clearing on a
// successful write request (used when a session sets or edits its own wait).
type waitingControl struct {
	keep bool
}

func keepWaiting(r *http.Request) {
	if wc, ok := r.Context().Value(ctxKeepWaiting).(*waitingControl); ok {
		wc.keep = true
	}
}

// reqInfo is shared between the logging middleware and the checks that run
// inside it, so a rejection reason and the actor token that authenticated the
// request can be logged.
type reqInfo struct {
	reject  string
	tokenID int64
	// pattern is the route pattern that handled the request; empty when no
	// route did.
	pattern string
}

func setReject(r *http.Request, reason string) {
	if info, ok := r.Context().Value(ctxReqInfo).(*reqInfo); ok {
		info.reject = reason
	}
}

func setPattern(r *http.Request, pattern string) {
	if info, ok := r.Context().Value(ctxReqInfo).(*reqInfo); ok {
		info.pattern = pattern
	}
}

func setTokenID(r *http.Request, id int64) {
	if info, ok := r.Context().Value(ctxReqInfo).(*reqInfo); ok {
		info.tokenID = id
	}
}

// credential is how a request authenticated: with the shared token, a browser
// web session cookie, or an actor token tokenID belonging to actor and
// issued/approved by createdBy.
type credential struct {
	shared        bool
	isUserSession bool
	webSessionID  int64
	tokenID       int64
	actor         string
	createdBy     string
}

func credentialFrom(ctx context.Context) credential {
	c, _ := ctx.Value(ctxCredential).(credential)
	return c
}

// TraceFrom returns the validated trace headers of the request.
func TraceFrom(ctx context.Context) model.Trace {
	t, _ := ctx.Value(ctxTrace).(model.Trace)
	return t
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if fl, ok := w.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func truncate(s string) string {
	if len(s) > logValueLimit {
		return s[:logValueLimit]
	}
	return s
}

// sanitizeQueryForLog masks sensitive one-time login query parameters while
// preserving other query parameters for access logs.
func sanitizeQueryForLog(raw string) string {
	if raw == "" {
		return ""
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		if strings.Contains(strings.ToLower(raw), "login=") {
			return "[REDACTED]"
		}
		return raw
	}
	hasLogin := false
	for k := range vals {
		if strings.EqualFold(k, "login") {
			hasLogin = true
			break
		}
	}
	if !hasLogin {
		return raw
	}
	parts := strings.Split(raw, "&")
	for i, part := range parts {
		k, _, _ := strings.Cut(part, "=")
		unescaped, uerr := url.QueryUnescape(k)
		if uerr == nil && strings.EqualFold(unescaped, "login") {
			parts[i] = "login=[REDACTED]"
		}
	}
	return strings.Join(parts, "&")
}

// logging writes one JSON line per request, rejected or not, and records the
// request in stats. The Authorization header is never logged.
func logging(logger *slog.Logger, stats *statsCollector, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &reqInfo{}
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), ctxReqInfo, info)))
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		elapsed := time.Since(start)
		pattern := info.pattern
		if pattern == "" {
			pattern = unroutedPattern
		}
		if pattern == streamEventsPattern {
			stats.recordStream(r.Method, pattern, sw.status, elapsed)
		} else {
			stats.record(r.Method, pattern, sw.status, elapsed)
		}
		attrs := []slog.Attr{
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.String("query", sanitizeQueryForLog(r.URL.RawQuery)),
			slog.Int("status", sw.status),
			slog.String("actor", truncate(r.Header.Get(headerActor))),
			slog.String("session_id", truncate(r.Header.Get(headerSessionID))),
			slog.String("client_host", truncate(r.Header.Get(headerClientHost))),
			slog.String("remote", r.RemoteAddr),
			slog.Int64("duration_ms", elapsed.Milliseconds()),
		}
		if info.reject != "" {
			attrs = append(attrs, slog.String("reject", info.reject))
		}
		if info.tokenID != 0 {
			attrs = append(attrs, slog.Int64("token_id", info.tokenID))
		}
		logger.LogAttrs(r.Context(), slog.LevelInfo, "request", attrs...)
	})
}

// auth authenticates requests via either an Authorization Bearer token (shared
// token or active actor token) or an active agb_session cookie.
func (h *handler) auth(next http.Handler) http.Handler {
	want := []byte(h.opts.Token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authHeader := r.Header.Get("Authorization"); authHeader != "" {
			got, ok := strings.CutPrefix(authHeader, "Bearer ")
			if !ok {
				setReject(r, "unauthorized")
				writeError(w, errUnauthorized)
				return
			}
			var cred credential
			if len(want) > 0 && subtle.ConstantTimeCompare([]byte(got), want) == 1 {
				cred = credential{shared: true}
			} else {
				if got == "" {
					setReject(r, "unauthorized")
					writeError(w, errUnauthorized)
					return
				}
				var (
					tok *model.Token
					err error
				)
				if h.pgStore != nil {
					tok, err = h.pgStore.AuthenticateToken(r.Context(), got)
					if errors.Is(err, pgstore.ErrNotFound) {
						setReject(r, "unauthorized")
						writeError(w, errUnauthorized)
						return
					}
					if err != nil {
						writeError(w, h.pgStoreError(r, err))
						return
					}
				} else if h.store != nil {
					tok, err = h.store.AuthenticateToken(r.Context(), got)
					if errors.Is(err, store.ErrNotFound) {
						setReject(r, "unauthorized")
						writeError(w, errUnauthorized)
						return
					}
					if err != nil {
						writeError(w, h.storeError(r, err))
						return
					}
				} else {
					setReject(r, "unauthorized")
					writeError(w, errUnauthorized)
					return
				}
				cred = credential{tokenID: tok.ID, actor: tok.Actor, createdBy: tok.CreatedBy}
				setTokenID(r, tok.ID)
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxCredential, cred)))
			return
		}

		c, err := r.Cookie(webSessionCookieName)
		if err != nil || strings.TrimSpace(c.Value) == "" {
			setReject(r, "unauthorized")
			writeError(w, errUnauthorized)
			return
		}
		if isStateChangingMethod(r.Method) {
			if aerr := checkSameOriginCSRF(r); aerr != nil {
				setReject(r, "cross_origin")
				writeError(w, aerr)
				return
			}
		}
		as := h.authStore()
		if as == nil {
			setReject(r, "unauthorized")
			writeError(w, errUnauthorized)
			return
		}
		now := h.opts.Now()
		ws, renewed, err := as.AuthenticateWebSession(
			r.Context(),
			c.Value,
			now,
			now.Add(model.WebSessionTTL),
			now.Add(model.WebSessionRenewBefore),
		)
		if isStoreNotFound(err) {
			setReject(r, "unauthorized")
			writeError(w, errUnauthorized)
			return
		}
		if err != nil {
			writeError(w, h.webAuthStoreError(r, err))
			return
		}
		if !h.isActiveHumanUser(ws.Actor) {
			setReject(r, "unauthorized")
			writeError(w, errUnauthorized)
			return
		}
		if renewed {
			setWebSessionCookie(w, r, c.Value, ws.ExpiresAt.Time())
		}
		cred := credential{isUserSession: true, webSessionID: ws.ID, actor: ws.Actor}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxCredential, cred)))
	})
}

// bind ties the credential to the actor named in X-Actor. The shared token is
// for actors of kind user, a web session is locked to its own user actor, and
// an actor token is locked to its own actor.
func (h *handler) bind(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred, actor := credentialFrom(r.Context()), TraceFrom(r.Context()).Actor
		a, ok := h.actor(actor)
		var allowed bool
		switch {
		case cred.shared:
			allowed = ok && a.Kind == model.ActorUser
		case cred.isUserSession:
			allowed = ok && a.Kind == model.ActorUser && cred.actor == actor
		default:
			allowed = cred.actor == actor
		}
		if !allowed {
			setReject(r, "actor_mismatch")
			writeError(w, errActorMismatch)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// listActorsUnnamed answers GET /v1/actors for the shared token or a user web
// session when the request sends no X-Actor. X-Session-Id and X-Client-Host are
// still required. An actor token, any other path, and a request that sends
// X-Actor continue to trace and bind.
func (h *handler) listActorsUnnamed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred := credentialFrom(r.Context())
		if r.Method == http.MethodGet && r.URL.Path == "/v1/actors" && len(r.Header.Values(headerActor)) == 0 && (cred.shared || cred.isUserSession) {
			if _, ok := readTrace(w, r, false); !ok {
				return
			}
			setPattern(r, "/v1/actors")
			h.listActors(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// userOnly lets a request through only when it authenticated with the shared
// token or a user web session, which bind has tied to an actor of kind user.
func (h *handler) userOnly(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cred := credentialFrom(r.Context())
		if !cred.shared && !cred.isUserSession {
			writeError(w, errUserOnly)
			return
		}
		fn(w, r)
	}
}

// trace requires the tracking headers, each exactly once and well formed, and
// the actor to be registered and active. For a web session, an omitted X-Actor
// defaults to the session's actor. It also resolves Trace.UserID from the
// authenticated credential.
func (h *handler) trace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred := credentialFrom(r.Context())
		withActor := !(cred.isUserSession && len(r.Header.Values(headerActor)) == 0)
		t, ok := readTrace(w, r, withActor)
		if !ok {
			return
		}
		if !withActor {
			t.Actor = cred.actor
		}
		a, ok := h.actor(t.Actor)
		if !ok {
			setReject(r, model.ReasonActorNotRegistered)
			writeError(w, errActorNotRegistered)
			return
		}
		if !a.Active {
			setReject(r, model.ReasonActorInactive)
			writeError(w, errActorInactive)
			return
		}
		switch {
		case cred.isUserSession:
			t.UserID = cred.actor
		case cred.shared && a.Kind == model.ActorUser:
			t.UserID = t.Actor
		case cred.shared:
			t.UserID = "system"
		default:
			if cred.createdBy != "" {
				t.UserID = cred.createdBy
			} else {
				t.UserID = "system"
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxTrace, t)))
	})
}

// readTrace reads the tracking headers and writes the 400 for the first one
// that is missing, repeated or malformed. With withActor false, X-Actor is not
// read, and the result carries no actor.
func readTrace(w http.ResponseWriter, r *http.Request, withActor bool) (model.Trace, bool) {
	var t model.Trace
	fields := []struct {
		name  string
		dst   *string
		valid func(string) bool
	}{
		{headerSessionID, &t.SessionID, model.ValidSessionID},
		{headerClientHost, &t.ClientHost, model.ValidClientHost},
	}
	if withActor {
		fields = append([]struct {
			name  string
			dst   *string
			valid func(string) bool
		}{{headerActor, &t.Actor, model.ValidActorID}}, fields...)
	}
	for _, f := range fields {
		values := r.Header.Values(f.name)
		switch {
		case len(values) == 0 || (len(values) == 1 && values[0] == ""):
			reject(w, r, "missing_header", f.name, f.name+" 헤더가 필요합니다.")
			return t, false
		case len(values) > 1:
			reject(w, r, "duplicate_header", f.name, f.name+" 헤더는 하나여야 합니다.")
			return t, false
		case !f.valid(values[0]):
			reject(w, r, "invalid_header", f.name, f.name+" 헤더 값이 규칙에 맞지 않습니다.")
			return t, false
		}
		*f.dst = values[0]
	}
	modelValues := r.Header.Values(headerModel)
	switch {
	case len(modelValues) > 1:
		reject(w, r, "duplicate_header", headerModel, headerModel+" 헤더는 하나여야 합니다.")
		return t, false
	case len(modelValues) == 1 && modelValues[0] != "":
		cleaned, msg, ok := model.CleanSpanModel(modelValues[0])
		if !ok {
			setReject(r, "invalid_header:"+headerModel)
			writeError(w, validationFailed([]Detail{{
				Field:   headerModel,
				Reason:  "invalid_format",
				Message: msg,
			}}))
			return t, false
		}
		t.Model = cleaned
	}
	return t, true
}

func reject(w http.ResponseWriter, r *http.Request, reason, field, msg string) {
	setReject(r, reason+":"+field)
	writeError(w, badRequest("추적 헤더가 규칙에 맞지 않습니다.", Detail{Field: field, Reason: reason, Message: msg}))
}
