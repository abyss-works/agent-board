package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wsk0715/agent-board/internal/config"
	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/store"
	pgstore "github.com/wsk0715/agent-board/internal/store/pg"
	"github.com/wsk0715/agent-board/internal/webauthn"
)

const (
	webSessionCookieName          = "agb_session"
	webAuthnChallengeTTL          = 5 * time.Minute
	maxWebAuthnRegisterChallenges = 64
	maxWebAuthnLoginChallenges    = 256
	maxPasskeyNameRunes           = 128
)

var errTooManyChallenges = errors.New("too many pending webauthn challenges")

type webAuthStore interface {
	CreateWebSession(ctx context.Context, in model.WebSessionInput) (*model.WebSession, error)
	AuthenticateWebSession(ctx context.Context, secret string, now, extendTo, renewBefore time.Time) (*model.WebSession, bool, error)
	RevokeWebSessionBySecret(ctx context.Context, secret string, now time.Time) (int64, error)
	RevokeWebSessionsByActor(ctx context.Context, actor string, now time.Time) ([]int64, error)
	HasAnyWebAuth(ctx context.Context, now time.Time) (hasPasskey bool, hasSession bool, err error)
	CreatePasskey(ctx context.Context, in model.PasskeyInput) (*model.PasskeyCredential, error)
	GetActivePasskeyByCredentialID(ctx context.Context, credentialID string) (*model.PasskeyCredential, error)
	UpdatePasskeyUsage(ctx context.Context, id int64, signCount int64, now time.Time) error
	ListActivePasskeys(ctx context.Context, actor string) ([]model.PasskeySummary, error)
	RevokePasskey(ctx context.Context, actor string, id int64, now time.Time) error
	CreateAuthLink(ctx context.Context, in model.AuthLinkInput) (*model.AuthLink, error)
	HasActiveSetupLink(ctx context.Context, now time.Time) (bool, error)
	ConsumeAuthLink(ctx context.Context, secret string, now time.Time) (*model.AuthLink, error)
}

var (
	_ webAuthStore = (*store.Store)(nil)
	_ webAuthStore = (*pgstore.Store)(nil)
)

func (h *handler) authStore() webAuthStore {
	if h.pgStore != nil {
		return h.pgStore
	}
	if h.store != nil {
		return h.store
	}
	return nil
}

func (h *handler) webAuthStoreError(r *http.Request, err error) *apiError {
	if h.pgStore != nil {
		return h.pgStoreError(r, err)
	}
	return h.storeError(r, err)
}

func isStoreNotFound(err error) bool {
	return errors.Is(err, store.ErrNotFound) || errors.Is(err, pgstore.ErrNotFound)
}

func isStoreDuplicateKey(err error) bool {
	return errors.Is(err, store.ErrDuplicateKey) || errors.Is(err, pgstore.ErrDuplicateKey)
}

type webAuthnChallenge struct {
	id        string
	kind      string // "register" or "login"
	actor     string
	rpID      string
	origin    string
	challenge string
	name      string
	createdAt time.Time
	seq       uint64
	expiresAt time.Time
}

type webAuthnChallengeStore struct {
	mu            sync.Mutex
	now           func() time.Time
	rand          io.Reader
	nextSeq       uint64
	registerItems map[string]webAuthnChallenge
	loginItems    map[string]webAuthnChallenge
}

func newWebAuthnChallengeStore(now func() time.Time, rand io.Reader) *webAuthnChallengeStore {
	return &webAuthnChallengeStore{
		now:           now,
		rand:          rand,
		registerItems: map[string]webAuthnChallenge{},
		loginItems:    map[string]webAuthnChallenge{},
	}
}

func sweepChallengeMap(items map[string]webAuthnChallenge, now time.Time) {
	for id, c := range items {
		if !now.Before(c.expiresAt) {
			delete(items, id)
		}
	}
}

func evictOldestChallenge(items map[string]webAuthnChallenge) {
	var (
		oldestID string
		oldest   webAuthnChallenge
	)
	for id, c := range items {
		if oldestID == "" || c.createdAt.Before(oldest.createdAt) || (c.createdAt.Equal(oldest.createdAt) && c.seq < oldest.seq) {
			oldestID = id
			oldest = c
		}
	}
	if oldestID != "" {
		delete(items, oldestID)
	}
}

func (s *webAuthnChallengeStore) randomToken() (string, error) {
	var b [32]byte
	if _, err := io.ReadFull(s.rand, b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func (s *webAuthnChallengeStore) create(kind, actor, rpID, origin, name string) (webAuthnChallenge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	var pool map[string]webAuthnChallenge
	if kind == "login" {
		pool = s.loginItems
		sweepChallengeMap(pool, now)
		for len(pool) >= maxWebAuthnLoginChallenges {
			evictOldestChallenge(pool)
		}
	} else {
		pool = s.registerItems
		sweepChallengeMap(pool, now)
		if len(pool) >= maxWebAuthnRegisterChallenges {
			return webAuthnChallenge{}, errTooManyChallenges
		}
	}
	id, err := s.randomToken()
	if err != nil {
		return webAuthnChallenge{}, err
	}
	challenge, err := s.randomToken()
	if err != nil {
		return webAuthnChallenge{}, err
	}
	s.nextSeq++
	c := webAuthnChallenge{
		id:        id,
		kind:      kind,
		actor:     actor,
		rpID:      rpID,
		origin:    origin,
		challenge: challenge,
		name:      name,
		createdAt: now,
		seq:       s.nextSeq,
		expiresAt: now.Add(webAuthnChallengeTTL),
	}
	pool[id] = c
	return c, nil
}

func (s *webAuthnChallengeStore) take(id string) (webAuthnChallenge, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sweepChallengeMap(s.loginItems, s.now())
	c, ok := s.loginItems[id]
	if !ok {
		return webAuthnChallenge{}, false
	}
	delete(s.loginItems, id)
	return c, true
}

func (s *webAuthnChallengeStore) takeForActor(id, kind, actor string) (webAuthnChallenge, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pool := s.registerItems
	if kind == "login" {
		pool = s.loginItems
	}
	sweepChallengeMap(pool, s.now())
	c, ok := pool[id]
	if !ok || c.kind != kind || c.actor != actor {
		return webAuthnChallenge{}, false
	}
	delete(pool, id)
	return c, true
}

func firstCommaToken(s string) string {
	if i := strings.IndexByte(s, ','); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func isHTTPSRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(firstCommaToken(r.Header.Get("X-Forwarded-Proto")), "https")
}

func isStateChangingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func setWebSessionCookie(w http.ResponseWriter, r *http.Request, secret string, expiresAt time.Time) {
	c := &http.Cookie{
		Name:     webSessionCookieName,
		Value:    secret,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPSRequest(r),
		MaxAge:   int(model.WebSessionTTL / time.Second),
	}
	if !expiresAt.IsZero() {
		c.Expires = expiresAt.UTC()
	}
	http.SetCookie(w, c)
}

func clearWebSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     webSessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPSRequest(r),
		MaxAge:   -1,
	})
}

func checkSameOriginCSRF(r *http.Request) *apiError {
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" {
		if !strings.EqualFold(sfs, "same-origin") && !strings.EqualFold(sfs, "none") {
			return errCrossOrigin
		}
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) {
			return errCrossOrigin
		}
	}
	return nil
}

func isLoopbackRemote(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else {
		host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackHost(hostHeader string) bool {
	host := strings.TrimSpace(hostHeader)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else {
		host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	}
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func hasProxyForwardHeaders(r *http.Request) bool {
	for _, name := range []string{"X-Forwarded-For", "Forwarded", "X-Real-IP", "X-Forwarded-Host"} {
		for _, v := range r.Header.Values(name) {
			if strings.TrimSpace(v) != "" {
				return true
			}
		}
	}
	return false
}

func requireClientHostHeader(w http.ResponseWriter, r *http.Request) bool {
	values := r.Header.Values(headerClientHost)
	switch {
	case len(values) == 0 || (len(values) == 1 && values[0] == ""):
		reject(w, r, "missing_header", headerClientHost, headerClientHost+" 헤더가 필요합니다.")
		return false
	case len(values) > 1:
		reject(w, r, "duplicate_header", headerClientHost, headerClientHost+" 헤더는 하나여야 합니다.")
		return false
	case !model.ValidClientHost(values[0]):
		reject(w, r, "invalid_header", headerClientHost, headerClientHost+" 헤더 값이 규칙에 맞지 않습니다.")
		return false
	}
	return true
}

func (h *handler) requirePreAuthPost(w http.ResponseWriter, r *http.Request) bool {
	if aerr := checkSameOriginCSRF(r); aerr != nil {
		setReject(r, "cross_origin")
		writeError(w, aerr)
		return false
	}
	return requireClientHostHeader(w, r)
}

func (h *handler) registerPublicWebAuth(mux *http.ServeMux) {
	route(mux, "/v1/auth/session", methods{"GET": h.getAuthSession})
	route(mux, "/v1/auth/local", methods{"POST": h.loginLocal})
	route(mux, "/v1/auth/links/consume", methods{"POST": h.consumeAuthLink})
	route(mux, "/v1/auth/passkey/login/begin", methods{"POST": h.beginPasskeyLogin})
	route(mux, "/v1/auth/passkey/login/finish", methods{"POST": h.finishPasskeyLogin})
	route(mux, "/v1/auth/logout", methods{"POST": h.logoutWebSession})
}

func (h *handler) registerProtectedWebAuth(mux *http.ServeMux) {
	route(mux, "/v1/auth/session/upgrade", methods{"POST": h.userOnly(h.upgradeAuthSession)})
	route(mux, "/v1/auth/links", methods{"POST": h.userOnly(h.createAuthLink)})
	route(mux, "/v1/auth/tokens", methods{"POST": h.issueAuthToken})
	route(mux, "/v1/auth/passkeys", methods{"GET": h.userOnly(h.listPasskeys)})
	route(mux, "/v1/auth/passkey/register/begin", methods{"POST": h.userOnly(h.beginPasskeyRegister)})
	route(mux, "/v1/auth/passkey/register/finish", methods{"POST": h.userOnly(h.finishPasskeyRegister)})
	route(mux, "/v1/auth/passkeys/{id}", methods{"DELETE": h.userOnly(h.revokePasskey)})
}

type authSessionResponse struct {
	Authenticated    bool        `json:"authenticated"`
	Actor            *string     `json:"actor"`
	SessionID        *int64      `json:"session_id"`
	ExpiresAt        *model.Time `json:"expires_at"`
	HasPasskey       bool        `json:"has_passkey"`
	PasskeyCount     int         `json:"passkey_count"`
	LocalMode        bool        `json:"local_mode"`
	NeedsSetup       bool        `json:"needs_setup"`
	PasskeyAvailable bool        `json:"passkey_available"`
	AuthMode         string      `json:"auth_mode"`
}

func (h *handler) newRandomSecret(prefix string) (string, error) {
	var b [32]byte
	if _, err := io.ReadFull(h.opts.Rand, b[:]); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func (h *handler) isActiveHumanUser(actorID string) bool {
	a, ok := h.actor(actorID)
	return ok && a.Active && a.Kind == model.ActorUser && a.ID != "system"
}

func (h *handler) primaryUserActor() (string, bool) {
	actors := h.actorListFiltered(false)
	first := ""
	for _, a := range actors {
		if a.Kind != model.ActorUser || a.ID == "system" {
			continue
		}
		if a.ID == "owner" {
			return a.ID, true
		}
		if first == "" {
			first = a.ID
		}
	}
	if first == "" {
		return "", false
	}
	return first, true
}

func (h *handler) buildAuthSessionResponse(ctx context.Context, ws *model.WebSession, now time.Time) authSessionResponse {
	authMode := h.authMode()
	resp := authSessionResponse{
		LocalMode: h.opts.LocalMode,
		AuthMode:  authMode,
	}
	as := h.authStore()
	if ws != nil {
		actor := ws.Actor
		id := ws.ID
		exp := ws.ExpiresAt
		resp.Authenticated = true
		resp.Actor = &actor
		resp.SessionID = &id
		resp.ExpiresAt = &exp
		if as != nil {
			if items, err := as.ListActivePasskeys(ctx, actor); err == nil {
				resp.PasskeyCount = len(items)
				resp.HasPasskey = len(items) > 0
			}
		}
	} else if authMode == config.AuthModeNone {
		primaryUser, ok := h.primaryUserActor()
		if !ok {
			primaryUser = "owner"
		}
		resp.Authenticated = true
		resp.Actor = &primaryUser
	}
	var hasAnyPasskey, hasAnySession bool
	if as != nil {
		hasAnyPasskey, hasAnySession, _ = as.HasAnyWebAuth(ctx, now)
	}
	resp.PasskeyAvailable = hasAnyPasskey
	resp.NeedsSetup = authMode != config.AuthModeNone && !h.opts.LocalMode && !hasAnyPasskey && !hasAnySession
	return resp
}

func (h *handler) issueWebSession(w http.ResponseWriter, r *http.Request, actor, label string) {
	as := h.authStore()
	if as == nil {
		writeError(w, errInternal)
		return
	}
	secret, err := h.newRandomSecret(model.WebSessionPrefix)
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	now := h.opts.Now()
	ws, err := as.CreateWebSession(r.Context(), model.WebSessionInput{
		Actor:     actor,
		Secret:    secret,
		Label:     label,
		Now:       now,
		ExpiresAt: now.Add(model.WebSessionTTL),
	})
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	setWebSessionCookie(w, r, secret, ws.ExpiresAt.Time())
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, h.buildAuthSessionResponse(r.Context(), ws, now))
}

func (h *handler) getAuthSession(w http.ResponseWriter, r *http.Request) {
	now := h.opts.Now()
	var ws *model.WebSession
	if c, err := r.Cookie(webSessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		if as := h.authStore(); as != nil {
			if found, renewed, authErr := as.AuthenticateWebSession(
				r.Context(),
				c.Value,
				now,
				now.Add(model.WebSessionTTL),
				now.Add(model.WebSessionRenewBefore),
			); authErr == nil {
				if h.isActiveHumanUser(found.Actor) {
					if renewed {
						setWebSessionCookie(w, r, c.Value, found.ExpiresAt.Time())
					}
					ws = found
				}
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, h.buildAuthSessionResponse(r.Context(), ws, now))
}

func (h *handler) loginLocal(w http.ResponseWriter, r *http.Request) {
	if aerr := checkSameOriginCSRF(r); aerr != nil {
		setReject(r, "cross_origin")
		writeError(w, aerr)
		return
	}
	if !h.opts.LocalMode || !isLoopbackRemote(r.RemoteAddr) || !isLoopbackHost(r.Host) || hasProxyForwardHeaders(r) {
		setReject(r, "local_mode_only")
		writeError(w, errLocalModeOnly)
		return
	}
	if !requireClientHostHeader(w, r) {
		return
	}
	actor, ok := h.primaryUserActor()
	if !ok {
		writeError(w, notFound("활성 사용자 행위자가 없습니다."))
		return
	}
	h.issueWebSession(w, r, actor, "local")
}

func (h *handler) consumeAuthLink(w http.ResponseWriter, r *http.Request) {
	if !h.requirePreAuthPost(w, r) {
		return
	}
	b, aerr := readBody(w, r, map[string]bool{"code": true})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var code string
	if _, _, aerr := field(b, "code", &code); aerr != nil {
		writeError(w, aerr)
		return
	}
	code = strings.TrimSpace(code)
	if code == "" {
		setReject(r, "invalid_auth_link")
		writeError(w, errInvalidAuthLink)
		return
	}
	as := h.authStore()
	if as == nil {
		writeError(w, errInternal)
		return
	}
	link, err := as.ConsumeAuthLink(r.Context(), code, h.opts.Now())
	if isStoreNotFound(err) {
		setReject(r, "invalid_auth_link")
		writeError(w, errInvalidAuthLink)
		return
	}
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	if !h.isActiveHumanUser(link.Actor) {
		setReject(r, "invalid_auth_link")
		writeError(w, errInvalidAuthLink)
		return
	}
	h.issueWebSession(w, r, link.Actor, string(link.Kind))
}

type passkeyDescriptor struct {
	Type       string   `json:"type"`
	ID         string   `json:"id"`
	Transports []string `json:"transports,omitempty"`
}

func passkeyDescriptors(items []model.PasskeySummary) []passkeyDescriptor {
	out := make([]passkeyDescriptor, 0, len(items))
	for _, it := range items {
		d := passkeyDescriptor{
			Type: "public-key",
			ID:   it.CredentialID,
		}
		if len(it.Transports) > 0 {
			d.Transports = it.Transports
		}
		out = append(out, d)
	}
	return out
}

func resolveRPAndOrigin(r *http.Request) (string, string, *apiError) {
	rpID, err := webauthn.ResolveRPID(r.Host)
	if err != nil {
		return "", "", validationFailed([]Detail{{
			Field:   "host",
			Reason:  "passkey_requires_domain_or_localhost",
			Message: "패스키는 도메인 또는 localhost 주소에서만 사용할 수 있습니다.",
		}})
	}
	scheme := "http"
	if isHTTPSRequest(r) {
		scheme = "https"
	}
	return rpID, webauthn.ResolveOrigin(scheme, r.Host), nil
}

func decodeBase64URL(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	if s == "" {
		return nil, errors.New("empty base64url")
	}
	return base64.RawURLEncoding.DecodeString(s)
}

func (h *handler) beginPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	if !h.requirePreAuthPost(w, r) {
		return
	}
	b, aerr := readOptionalBody(w, r, map[string]bool{"actor": true})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var actor string
	if _, _, aerr := field(b, "actor", &actor); aerr != nil {
		writeError(w, aerr)
		return
	}
	actor = strings.TrimSpace(actor)
	if actor != "" && !model.ValidActorID(actor) {
		writeError(w, validationFailed([]Detail{{
			Field:   "actor",
			Reason:  "invalid_format",
			Message: "행위자 ID는 영문 소문자와 숫자 1~32자여야 합니다.",
		}}))
		return
	}
	rpID, origin, aerr := resolveRPAndOrigin(r)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var allow []passkeyDescriptor
	if actor != "" {
		as := h.authStore()
		if as == nil {
			writeError(w, errInternal)
			return
		}
		items, err := as.ListActivePasskeys(r.Context(), actor)
		if err != nil {
			writeError(w, h.webAuthStoreError(r, err))
			return
		}
		allow = passkeyDescriptors(items)
	}
	ch, err := h.webAuthn.create("login", actor, rpID, origin, "")
	if err != nil {
		if errors.Is(err, errTooManyChallenges) {
			writeError(w, tooManyRequests("대기 중인 패스키 인증 요청이 너무 많습니다. 잠시 뒤에 다시 시도하세요."))
			return
		}
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	pubKey := map[string]any{
		"challenge":        ch.challenge,
		"rpId":             ch.rpID,
		"timeout":          60000,
		"userVerification": "preferred",
	}
	if actor != "" {
		pubKey["allowCredentials"] = allow
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": ch.id,
		"publicKey":    pubKey,
	})
}

type passkeyLoginCredential struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string `json:"clientDataJSON"`
		AuthenticatorData string `json:"authenticatorData"`
		Signature         string `json:"signature"`
		UserHandle        string `json:"userHandle"`
	} `json:"response"`
}

func (h *handler) finishPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	if !h.requirePreAuthPost(w, r) {
		return
	}
	b, aerr := readBody(w, r, map[string]bool{"challenge_id": true, "credential": true})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var challengeID string
	if _, _, aerr := field(b, "challenge_id", &challengeID); aerr != nil {
		writeError(w, aerr)
		return
	}
	var credReq passkeyLoginCredential
	present, null, aerr := field(b, "credential", &credReq)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	if strings.TrimSpace(challengeID) == "" || !present || null {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}
	if credReq.Type != "" && credReq.Type != "public-key" {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}
	ch, ok := h.webAuthn.take(strings.TrimSpace(challengeID))
	if !ok || ch.kind != "login" {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}

	credIDStr := strings.TrimSpace(credReq.ID)
	rawIDStr := strings.TrimSpace(credReq.RawID)
	if credIDStr == "" {
		credIDStr = rawIDStr
	}
	credIDBytes, err := decodeBase64URL(credIDStr)
	if err != nil {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}
	if rawIDStr != "" {
		rawBytes, err := decodeBase64URL(rawIDStr)
		if err != nil || !bytes.Equal(rawBytes, credIDBytes) {
			setReject(r, "unauthorized")
			writeError(w, errPasskeyAuthFailed)
			return
		}
	}
	canonicalCredID := base64.RawURLEncoding.EncodeToString(credIDBytes)

	as := h.authStore()
	if as == nil {
		writeError(w, errInternal)
		return
	}
	pk, err := as.GetActivePasskeyByCredentialID(r.Context(), canonicalCredID)
	if isStoreNotFound(err) {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	if ch.actor != "" && pk.Actor != ch.actor {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}
	if !h.isActiveHumanUser(pk.Actor) {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}
	if uhStr := strings.TrimSpace(credReq.Response.UserHandle); uhStr != "" {
		uh, err := decodeBase64URL(uhStr)
		if err != nil || string(uh) != pk.Actor {
			setReject(r, "unauthorized")
			writeError(w, errPasskeyAuthFailed)
			return
		}
	}

	clientDataJSON, err := decodeBase64URL(credReq.Response.ClientDataJSON)
	if err != nil {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}
	authData, err := decodeBase64URL(credReq.Response.AuthenticatorData)
	if err != nil {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}
	sig, err := decodeBase64URL(credReq.Response.Signature)
	if err != nil {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}

	newCount, err := webauthn.VerifyAssertion(webauthn.AssertionInput{
		ExpectedChallenge: ch.challenge,
		ExpectedOrigin:    ch.origin,
		ExpectedRPID:      ch.rpID,
		ClientDataJSON:    clientDataJSON,
		AuthenticatorData: authData,
		Signature:         sig,
		Alg:               pk.Alg,
		PublicKeyDER:      pk.PublicKeyDER,
		StoredSignCount:   pk.SignCount,
	})
	if err != nil {
		setReject(r, "unauthorized")
		writeError(w, errPasskeyAuthFailed)
		return
	}

	if err := as.UpdatePasskeyUsage(r.Context(), pk.ID, newCount, h.opts.Now()); err != nil {
		if isStoreNotFound(err) {
			setReject(r, "unauthorized")
			writeError(w, errPasskeyAuthFailed)
			return
		}
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	h.issueWebSession(w, r, pk.Actor, "passkey")
}

func (h *handler) logoutWebSession(w http.ResponseWriter, r *http.Request) {
	if !h.requirePreAuthPost(w, r) {
		return
	}
	if c, err := r.Cookie(webSessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		if as := h.authStore(); as != nil {
			id, err := as.RevokeWebSessionBySecret(r.Context(), c.Value, h.opts.Now())
			if err != nil {
				writeError(w, h.webAuthStoreError(r, err))
				return
			}
			if id > 0 && h.broker != nil {
				h.broker.DisconnectWebSession(id)
			}
		}
	}
	clearWebSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) upgradeAuthSession(w http.ResponseWriter, r *http.Request) {
	if aerr := newQuery(r).finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	actor := TraceFrom(r.Context()).Actor
	if !h.isActiveHumanUser(actor) {
		writeError(w, forbidden("활성 사용자 행위자만 웹 세션을 발급할 수 있습니다.", Detail{
			Field:   "actor",
			Reason:  "forbidden_actor",
			Message: "system 행위자는 웹 세션을 발급할 수 없습니다.",
		}))
		return
	}
	h.issueWebSession(w, r, actor, "upgrade")
}

func (h *handler) createAuthLink(w http.ResponseWriter, r *http.Request) {
	if aerr := newQuery(r).finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	b, aerr := readOptionalBody(w, r, map[string]bool{"actor": true, "ttl_seconds": true})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	caller := TraceFrom(r.Context()).Actor
	target := caller
	var reqActor string
	if present, null, err := field(b, "actor", &reqActor); err != nil {
		writeError(w, err)
		return
	} else if present && !null && strings.TrimSpace(reqActor) != "" {
		target = strings.TrimSpace(reqActor)
	} else if callerActor, ok := h.actor(caller); ok && callerActor.Kind == model.ActorAgent {
		if primary, ok := h.primaryUserActor(); ok {
			target = primary
		}
	}

	ttl := model.DefaultAuthLinkTTL
	var ttlSeconds int64
	if present, null, err := field(b, "ttl_seconds", &ttlSeconds); err != nil {
		writeError(w, err)
		return
	} else if present && !null {
		minSec := int64(model.MinAuthLinkTTL / time.Second)
		maxSec := int64(model.MaxAuthLinkTTL / time.Second)
		if ttlSeconds < minSec || ttlSeconds > maxSec {
			writeError(w, validationFailed([]Detail{{
				Field:   "ttl_seconds",
				Reason:  "out_of_range",
				Message: "60~86400 사이의 정수여야 합니다.",
			}}))
			return
		}
		ttl = time.Duration(ttlSeconds) * time.Second
	}

	a, err := h.resolveOrRegisterActor(r.Context(), target, model.ActorUser)
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	if !a.Active {
		writeError(w, errActorInactive)
		return
	}
	if a.Kind != model.ActorUser || a.ID == "system" {
		writeError(w, validationFailed([]Detail{{
			Field:   "actor",
			Reason:  "invalid_actor",
			Message: "활성 사용자 행위자(system 제외)만 로그인 링크를 발급할 수 있습니다.",
		}}))
		return
	}

	as := h.authStore()
	if as == nil {
		writeError(w, errInternal)
		return
	}

	kind := model.AuthLinkInvite
	if target == caller {
		kind = model.AuthLinkLogin
	}
	secret, err := h.newRandomSecret(model.AuthLinkPrefix)
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	now := h.opts.Now()
	link, err := as.CreateAuthLink(r.Context(), model.AuthLinkInput{
		Actor:     target,
		Secret:    secret,
		Kind:      kind,
		CreatedBy: caller,
		Now:       now,
		ExpiresAt: now.Add(ttl),
	})
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         link.ID,
		"actor":      link.Actor,
		"kind":       link.Kind,
		"code":       secret,
		"path":       "/?login=" + secret,
		"expires_at": link.ExpiresAt,
		"created_by": link.CreatedBy,
	})
}

func (h *handler) issueAuthToken(w http.ResponseWriter, r *http.Request) {
	if aerr := newQuery(r).finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	b, aerr := readOptionalBody(w, r, map[string]bool{"actor": true, "client_host": true})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var req model.IssueTokenRequest
	if _, _, err := field(b, "actor", &req.Actor); err != nil {
		writeError(w, err)
		return
	}
	if _, _, err := field(b, "client_host", &req.ClientHost); err != nil {
		writeError(w, err)
		return
	}

	actor := strings.TrimSpace(req.Actor)
	defaultKind := model.ActorAgent
	if actor == "" {
		defaultKind = model.ActorUser
		if primary, ok := h.primaryUserActor(); ok {
			actor = primary
		} else {
			actor = "owner"
		}
	}
	tr := TraceFrom(r.Context())
	clientHost := strings.TrimSpace(req.ClientHost)
	if clientHost == "" {
		if tr.ClientHost != "" {
			clientHost = tr.ClientHost
		} else {
			clientHost = "cli"
		}
	}
	if !model.ValidClientHost(clientHost) {
		writeError(w, validationFailed([]Detail{{
			Field:   "client_host",
			Reason:  "invalid_value",
			Message: "client_host 값이 규칙에 맞지 않습니다.",
		}}))
		return
	}

	a, err := h.resolveOrRegisterActor(r.Context(), actor, defaultKind)
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	if !a.Active {
		writeError(w, errActorInactive)
		return
	}

	createdBy := tr.UserID
	if createdBy == "" {
		if primary, ok := h.primaryUserActor(); ok {
			createdBy = primary
		} else {
			createdBy = tr.Actor
		}
	}
	if createdBy != "" {
		if _, err := h.resolveOrRegisterActor(r.Context(), createdBy, model.ActorUser); err != nil {
			writeError(w, h.webAuthStoreError(r, err))
			return
		}
	}

	var issued model.IssuedToken
	switch {
	case h.pgStore != nil:
		issued, err = h.pgStore.IssueDirectToken(r.Context(), actor, clientHost, createdBy)
		if err != nil {
			writeError(w, h.pgStoreError(r, err))
			return
		}
	case h.store != nil:
		issued, err = h.store.IssueDirectToken(r.Context(), actor, clientHost, createdBy)
		if err != nil {
			writeError(w, h.storeError(r, err))
			return
		}
	default:
		writeError(w, errInternal)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, issued)
}

func (h *handler) listPasskeys(w http.ResponseWriter, r *http.Request) {
	if aerr := newQuery(r).finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	as := h.authStore()
	if as == nil {
		writeError(w, errInternal)
		return
	}
	items, err := as.ListActivePasskeys(r.Context(), TraceFrom(r.Context()).Actor)
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	if items == nil {
		items = []model.PasskeySummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *handler) beginPasskeyRegister(w http.ResponseWriter, r *http.Request) {
	if aerr := newQuery(r).finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	b, aerr := readOptionalBody(w, r, map[string]bool{"name": true})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var name string
	if _, _, aerr := field(b, "name", &name); aerr != nil {
		writeError(w, aerr)
		return
	}
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > maxPasskeyNameRunes {
		writeError(w, validationFailed([]Detail{{
			Field:   "name",
			Reason:  "too_long",
			Message: "패스키 이름은 128자를 넘을 수 없습니다.",
		}}))
		return
	}

	actor := TraceFrom(r.Context()).Actor
	if !h.isActiveHumanUser(actor) {
		writeError(w, forbidden("활성 사용자 행위자만 패스키를 등록할 수 있습니다.", Detail{
			Field:   "actor",
			Reason:  "forbidden_actor",
			Message: "system 행위자는 패스키를 등록할 수 없습니다.",
		}))
		return
	}
	rpID, origin, aerr := resolveRPAndOrigin(r)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	as := h.authStore()
	if as == nil {
		writeError(w, errInternal)
		return
	}
	existing, err := as.ListActivePasskeys(r.Context(), actor)
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	ch, err := h.webAuthn.create("register", actor, rpID, origin, name)
	if err != nil {
		if errors.Is(err, errTooManyChallenges) {
			writeError(w, tooManyRequests("대기 중인 패스키 등록 요청이 너무 많습니다. 잠시 뒤에 다시 시도하세요."))
			return
		}
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": ch.id,
		"publicKey": map[string]any{
			"challenge": ch.challenge,
			"rp": map[string]any{
				"name": "agent-board",
				"id":   ch.rpID,
			},
			"user": map[string]any{
				"id":          base64.RawURLEncoding.EncodeToString([]byte(actor)),
				"name":        actor,
				"displayName": actor,
			},
			"pubKeyCredParams": []map[string]any{
				{"type": "public-key", "alg": webauthn.AlgES256},
				{"type": "public-key", "alg": webauthn.AlgEdDSA},
				{"type": "public-key", "alg": webauthn.AlgRS256},
			},
			"timeout": 60000,
			"authenticatorSelection": map[string]any{
				"residentKey":      "preferred",
				"userVerification": "preferred",
			},
			"attestation":        "none",
			"excludeCredentials": passkeyDescriptors(existing),
		},
	})
}

type passkeyRegisterCredential struct {
	ID         string   `json:"id"`
	RawID      string   `json:"rawId"`
	Type       string   `json:"type"`
	Transports []string `json:"transports"`
	Response   struct {
		ClientDataJSON    string `json:"clientDataJSON"`
		AttestationObject string `json:"attestationObject"`
	} `json:"response"`
}

func (h *handler) finishPasskeyRegister(w http.ResponseWriter, r *http.Request) {
	if aerr := newQuery(r).finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	b, aerr := readBody(w, r, map[string]bool{"challenge_id": true, "name": true, "credential": true})
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	var challengeID, reqName string
	if _, _, aerr := field(b, "challenge_id", &challengeID); aerr != nil {
		writeError(w, aerr)
		return
	}
	if _, _, aerr := field(b, "name", &reqName); aerr != nil {
		writeError(w, aerr)
		return
	}
	var credReq passkeyRegisterCredential
	present, null, aerr := field(b, "credential", &credReq)
	if aerr != nil {
		writeError(w, aerr)
		return
	}
	challengeID = strings.TrimSpace(challengeID)
	reqName = strings.TrimSpace(reqName)
	if challengeID == "" || !present || null {
		writeError(w, validationFailed([]Detail{{
			Field:   "challenge_id",
			Reason:  "required",
			Message: "challenge_id와 credential이 필요합니다.",
		}}))
		return
	}
	if utf8.RuneCountInString(reqName) > maxPasskeyNameRunes {
		writeError(w, validationFailed([]Detail{{
			Field:   "name",
			Reason:  "too_long",
			Message: "패스키 이름은 128자를 넘을 수 없습니다.",
		}}))
		return
	}
	if credReq.Type != "" && credReq.Type != "public-key" {
		writeError(w, validationFailed([]Detail{{
			Field:   "credential.type",
			Reason:  "invalid_value",
			Message: "credential.type은 public-key여야 합니다.",
		}}))
		return
	}

	actor := TraceFrom(r.Context()).Actor
	if !h.isActiveHumanUser(actor) {
		writeError(w, forbidden("활성 사용자 행위자만 패스키를 등록할 수 있습니다.", Detail{
			Field:   "actor",
			Reason:  "forbidden_actor",
			Message: "system 행위자는 패스키를 등록할 수 없습니다.",
		}))
		return
	}
	ch, ok := h.webAuthn.takeForActor(challengeID, "register", actor)
	if !ok {
		writeError(w, badRequest("패스키 등록 챌린지가 없거나 만료되었습니다.", Detail{
			Field:  "challenge_id",
			Reason: "invalid_challenge",
		}))
		return
	}

	clientDataJSON, err := decodeBase64URL(credReq.Response.ClientDataJSON)
	if err != nil {
		writeError(w, badRequest("clientDataJSON 형식이 올바르지 않습니다.", Detail{
			Field:  "credential.response.clientDataJSON",
			Reason: "invalid_encoding",
		}))
		return
	}
	attObj, err := decodeBase64URL(credReq.Response.AttestationObject)
	if err != nil {
		writeError(w, badRequest("attestationObject 형식이 올바르지 않습니다.", Detail{
			Field:  "credential.response.attestationObject",
			Reason: "invalid_encoding",
		}))
		return
	}

	verified, err := webauthn.VerifyRegistration(webauthn.RegistrationInput{
		ExpectedChallenge: ch.challenge,
		ExpectedOrigin:    ch.origin,
		ExpectedRPID:      ch.rpID,
		ClientDataJSON:    clientDataJSON,
		AttestationObject: attObj,
	})
	if err != nil {
		writeError(w, validationFailed([]Detail{{
			Field:   "credential",
			Reason:  "verification_failed",
			Message: err.Error(),
		}}))
		return
	}

	for _, provided := range []string{strings.TrimSpace(credReq.ID), strings.TrimSpace(credReq.RawID)} {
		if provided == "" {
			continue
		}
		decoded, decErr := decodeBase64URL(provided)
		if decErr != nil || !bytes.Equal(decoded, verified.CredentialID) {
			writeError(w, validationFailed([]Detail{{
				Field:   "credential.id",
				Reason:  "credential_id_mismatch",
				Message: "credential id가 attestationObject의 자격 증명 ID와 일치하지 않습니다.",
			}}))
			return
		}
	}

	name := reqName
	if name == "" {
		name = ch.name
	}
	if name == "" {
		name = "Passkey"
	}

	as := h.authStore()
	if as == nil {
		writeError(w, errInternal)
		return
	}
	stored, err := as.CreatePasskey(r.Context(), model.PasskeyInput{
		Actor:        ch.actor,
		CredentialID: base64.RawURLEncoding.EncodeToString(verified.CredentialID),
		Alg:          verified.Alg,
		PublicKeyDER: verified.PublicKeyDER,
		SignCount:    verified.SignCount,
		Transports:   credReq.Transports,
		Name:         name,
		Now:          h.opts.Now(),
	})
	if isStoreDuplicateKey(err) {
		writeError(w, conflict("duplicate_passkey", "이미 등록된 패스키입니다."))
		return
	}
	if err != nil {
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	writeJSON(w, http.StatusCreated, stored.Summary())
}

func (h *handler) revokePasskey(w http.ResponseWriter, r *http.Request) {
	if aerr := newQuery(r).finish(); aerr != nil {
		writeError(w, aerr)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, notFound("대상이 없습니다."))
		return
	}
	as := h.authStore()
	if as == nil {
		writeError(w, errInternal)
		return
	}
	if err := as.RevokePasskey(r.Context(), TraceFrom(r.Context()).Actor, id, h.opts.Now()); err != nil {
		if isStoreNotFound(err) {
			writeError(w, notFound("대상이 없습니다."))
			return
		}
		writeError(w, h.webAuthStoreError(r, err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
