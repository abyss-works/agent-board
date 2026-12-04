package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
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

// credential is how a request authenticated: with the shared token, or with
// the actor token tokenID, which belongs to actor and was issued/approved by
// createdBy.
type credential struct {
	shared    bool
	tokenID   int64
	actor     string
	createdBy string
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
			slog.String("query", r.URL.RawQuery),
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

// auth rejects requests whose bearer token is neither the shared token nor an
// active actor token. The shared token is compared first, in constant time;
// any other string is looked up by its hash among the actor tokens.
func (h *handler) auth(next http.Handler) http.Handler {
	want := []byte(h.opts.Token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			setReject(r, "unauthorized")
			writeError(w, errUnauthorized)
			return
		}
		cred := credential{shared: true}
		if subtle.ConstantTimeCompare([]byte(got), want) != 1 {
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
			} else {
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
			}
			cred = credential{tokenID: tok.ID, actor: tok.Actor, createdBy: tok.CreatedBy}
			setTokenID(r, tok.ID)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxCredential, cred)))
	})
}

// bind ties the token to the actor named in X-Actor. The shared token is for
// the actors of kind user and an actor token for its own actor. It runs after
// trace, so the actor is declared and the headers are well formed.
func (h *handler) bind(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred, actor := credentialFrom(r.Context()), TraceFrom(r.Context()).Actor
		a, ok := h.actor(actor)
		if (cred.shared && (!ok || a.Kind != model.ActorUser)) || (!cred.shared && cred.actor != actor) {
			setReject(r, "actor_mismatch")
			writeError(w, errActorMismatch)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// listActorsUnnamed answers GET /v1/actors for the shared token when the
// request sends no X-Actor. A client learns which actors of kind user exist
// before it can name one. X-Session-Id and X-Client-Host are still required.
// An actor token, any other path, and a request that sends X-Actor continue to
// trace and bind.
func (h *handler) listActorsUnnamed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/actors" && len(r.Header.Values(headerActor)) == 0 && credentialFrom(r.Context()).shared {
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
// token, which bind has tied to an actor of kind user.
func (h *handler) userOnly(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !credentialFrom(r.Context()).shared {
			writeError(w, errUserOnly)
			return
		}
		fn(w, r)
	}
}

// trace requires the three tracking headers, each exactly once and well
// formed, and the actor to be registered and active. It also resolves
// Trace.UserID from the authenticated credential.
func (h *handler) trace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t, ok := readTrace(w, r, true)
		if !ok {
			return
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
		cred := credentialFrom(r.Context())
		switch {
		case !cred.shared:
			if cred.createdBy != "" {
				t.UserID = cred.createdBy
			} else {
				t.UserID = "system"
			}
		case a.Kind == model.ActorUser:
			t.UserID = t.Actor
		default:
			t.UserID = "system"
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
