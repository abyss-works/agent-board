package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/webauthn"
)

// Test-only CBOR & WebAuthn fixture helpers (P-256 / ES256).

func waCBORHead(major byte, n uint64) []byte {
	mt := major << 5
	switch {
	case n < 24:
		return []byte{mt | byte(n)}
	case n <= 0xff:
		return []byte{mt | 24, byte(n)}
	case n <= 0xffff:
		var b [3]byte
		b[0] = mt | 25
		binary.BigEndian.PutUint16(b[1:], uint16(n))
		return b[:]
	default:
		var b [5]byte
		b[0] = mt | 26
		binary.BigEndian.PutUint32(b[1:], uint32(n))
		return b[:]
	}
}

func waCBORUint(n uint64) []byte { return waCBORHead(0, n) }

func waCBORInt(n int64) []byte {
	if n >= 0 {
		return waCBORHead(0, uint64(n))
	}
	return waCBORHead(1, uint64(-1-n))
}

func waCBORBytes(b []byte) []byte {
	return append(waCBORHead(2, uint64(len(b))), b...)
}

func waCBORText(s string) []byte {
	return append(waCBORHead(3, uint64(len(s))), s...)
}

type waCBORKV struct {
	k []byte
	v []byte
}

func waCBORMap(entries ...waCBORKV) []byte {
	out := waCBORHead(5, uint64(len(entries)))
	for _, e := range entries {
		out = append(out, e.k...)
		out = append(out, e.v...)
	}
	return out
}

func waEncodeCOSEEC2(pub *ecdsa.PublicKey) []byte {
	x := make([]byte, 32)
	y := make([]byte, 32)
	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)
	return waCBORMap(
		waCBORKV{waCBORUint(1), waCBORUint(2)},                // kty: EC2
		waCBORKV{waCBORUint(3), waCBORInt(webauthn.AlgES256)}, // alg: ES256
		waCBORKV{waCBORInt(-1), waCBORInt(1)},                 // crv: P-256
		waCBORKV{waCBORInt(-2), waCBORBytes(x)},
		waCBORKV{waCBORInt(-3), waCBORBytes(y)},
	)
}

func waBuildAuthData(rpID string, flags byte, signCount uint32, credID, cosePubKey []byte) []byte {
	rpHash := sha256.Sum256([]byte(rpID))
	var buf bytes.Buffer
	buf.Write(rpHash[:])
	buf.WriteByte(flags)
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], signCount)
	buf.Write(sc[:])
	if flags&0x40 != 0 {
		var aaguid [16]byte
		buf.Write(aaguid[:])
		var l [2]byte
		binary.BigEndian.PutUint16(l[:], uint16(len(credID)))
		buf.Write(l[:])
		buf.Write(credID)
		buf.Write(cosePubKey)
	}
	return buf.Bytes()
}

func waBuildAttestationObject(authData []byte) []byte {
	return waCBORMap(
		waCBORKV{waCBORText("fmt"), waCBORText("none")},
		waCBORKV{waCBORText("attStmt"), waCBORMap()},
		waCBORKV{waCBORText("authData"), waCBORBytes(authData)},
	)
}

func waBuildClientData(typ, challenge, origin string) []byte {
	b, err := json.Marshal(map[string]any{
		"type":      typ,
		"challenge": challenge,
		"origin":    origin,
	})
	if err != nil {
		panic(err)
	}
	return b
}

func waSignAssertion(t *testing.T, priv *ecdsa.PrivateKey, authData, clientData []byte) []byte {
	t.Helper()
	cdHash := sha256.Sum256(clientData)
	signed := append(append([]byte(nil), authData...), cdHash[:]...)
	digest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatalf("sign assertion: %v", err)
	}
	return sig
}

func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func doRaw(h http.Handler, method, target, body string, headers map[string]string, cookies []*http.Cookie, remoteAddr string) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestWebAuthEmptyTokenRejectsEmptyBearer(t *testing.T) {
	e := newEnvWith(t, testActors, func(o *Options) {
		o.Token = ""
	})

	for _, authVal := range []string{"Bearer ", "Bearer", ""} {
		headers := map[string]string{
			"X-Actor":       "owner",
			"X-Session-Id":  "s1",
			"X-Client-Host": "browser",
		}
		if authVal != "" {
			headers["Authorization"] = authVal
		}
		rec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", headers, nil, "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("Authorization=%q: status = %d, want 401; body=%s", authVal, rec.Code, rec.Body.String())
		}
		if eb := decodeErr(t, rec); eb.Error.Code != "unauthorized" {
			t.Fatalf("Authorization=%q: code = %q, want unauthorized", authVal, eb.Error.Code)
		}
	}
}

func TestWebAuthLocalLoginAndSecurityGuards(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	actors := []model.Actor{
		{ID: "system", Kind: model.ActorUser},
		{ID: "owner", Kind: model.ActorUser},
		{ID: "claude", Kind: model.ActorAgent},
	}

	// Non-local mode rejects POST /v1/auth/local with 403 local_mode_only.
	eRemote := newEnvWith(t, actors, func(o *Options) {
		o.LocalMode = false
		o.Now = func() time.Time { return now }
	})
	rec := doRaw(eRemote.h, "POST", "http://localhost:8420/v1/auth/local", "", map[string]string{
		"X-Client-Host": "browser",
	}, nil, "127.0.0.1:41234")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-local mode status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if eb := decodeErr(t, rec); eb.Error.Code != "forbidden" || len(eb.Error.Details) == 0 || eb.Error.Details[0].Reason != "local_mode_only" {
		t.Fatalf("non-local error = %+v", eb)
	}

	// Local mode env.
	eLocal := newEnvWith(t, actors, func(o *Options) {
		o.LocalMode = true
		o.Token = ""
		o.Now = func() time.Time { return now }
	})

	// Initial GET /v1/auth/session reports local_mode=true, needs_setup=false.
	sessRec := doRaw(eLocal.h, "GET", "http://localhost:8420/v1/auth/session", "", nil, nil, "127.0.0.1:41234")
	if sessRec.Code != http.StatusOK {
		t.Fatalf("GET /v1/auth/session status = %d: %s", sessRec.Code, sessRec.Body.String())
	}
	var sess map[string]any
	decodeJSON(t, sessRec, &sess)
	if sess["authenticated"] != false || sess["local_mode"] != true || sess["needs_setup"] != false {
		t.Fatalf("initial local session = %+v", sess)
	}

	// Non-loopback remote address rejected with 403 local_mode_only.
	rec = doRaw(eLocal.h, "POST", "http://localhost:8420/v1/auth/local", "", map[string]string{
		"X-Client-Host": "browser",
	}, nil, "203.0.113.10:5555")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback status = %d, want 403", rec.Code)
	}
	if eb := decodeErr(t, rec); eb.Error.Details[0].Reason != "local_mode_only" {
		t.Fatalf("non-loopback reason = %+v", eb)
	}

	// Cross-origin Origin header rejected with 403 cross_origin.
	rec = doRaw(eLocal.h, "POST", "http://localhost:8420/v1/auth/local", "", map[string]string{
		"X-Client-Host": "browser",
		"Origin":        "https://evil.example",
	}, nil, "127.0.0.1:41234")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("evil origin status = %d, want 403", rec.Code)
	}
	if eb := decodeErr(t, rec); eb.Error.Code != "forbidden" || eb.Error.Details[0].Reason != "cross_origin" {
		t.Fatalf("evil origin err = %+v", eb)
	}

	// Sec-Fetch-Site: cross-site rejected with 403 cross_origin.
	rec = doRaw(eLocal.h, "POST", "http://localhost:8420/v1/auth/local", "", map[string]string{
		"X-Client-Host":  "browser",
		"Sec-Fetch-Site": "cross-site",
	}, nil, "127.0.0.1:41234")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site status = %d, want 403", rec.Code)
	}
	if eb := decodeErr(t, rec); eb.Error.Code != "forbidden" || eb.Error.Details[0].Reason != "cross_origin" {
		t.Fatalf("cross-site err = %+v", eb)
	}

	// Missing X-Client-Host rejected with 400 bad_request.
	rec = doRaw(eLocal.h, "POST", "http://localhost:8420/v1/auth/local", "", nil, nil, "127.0.0.1:41234")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing X-Client-Host status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if eb := decodeErr(t, rec); eb.Error.Code != "bad_request" {
		t.Fatalf("missing X-Client-Host err = %+v", eb)
	}

	// Valid loopback local login succeeds and sets HttpOnly cookie.
	rec = doRaw(eLocal.h, "POST", "http://localhost:8420/v1/auth/local", "", map[string]string{
		"X-Client-Host":  "browser",
		"Origin":         "http://localhost:8420",
		"Sec-Fetch-Site": "same-origin",
	}, nil, "127.0.0.1:41234")
	if rec.Code != http.StatusOK {
		t.Fatalf("local login status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(rec, "agb_session")
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Secure {
		t.Fatalf("unexpected cookie: %+v", cookie)
	}
	decodeJSON(t, rec, &sess)
	if sess["authenticated"] != true || sess["actor"] != "owner" {
		t.Fatalf("local login body = %+v", sess)
	}

	// Cookie authenticates protected endpoint even without X-Actor (auto-filled).
	meRec := doRaw(eLocal.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Session-Id":  "web-1",
		"X-Client-Host": "browser",
	}, []*http.Cookie{cookie}, "127.0.0.1:41234")
	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /v1/actors/me with cookie = %d: %s", meRec.Code, meRec.Body.String())
	}
	var me model.Actor
	decodeJSON(t, meRec, &me)
	if me.ID != "owner" {
		t.Fatalf("me.ID = %q, want owner", me.ID)
	}
}

func TestWebAuthOneTimeLinkLifecycle(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	actors := []model.Actor{
		{ID: "owner", Kind: model.ActorUser},
		{ID: "alice", Kind: model.ActorUser},
		{ID: "claude", Kind: model.ActorAgent},
	}
	e := newEnvWith(t, actors, func(o *Options) {
		o.Now = func() time.Time { return now }
	})

	// Before any auth exists, GET /v1/auth/session reports needs_setup=true.
	rec := doRaw(e.h, "GET", "https://board.example.com/v1/auth/session", "", map[string]string{
		"X-Forwarded-Proto": "https",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("session status = %d", rec.Code)
	}
	var sess map[string]any
	decodeJSON(t, rec, &sess)
	if sess["needs_setup"] != true || sess["passkey_available"] != false {
		t.Fatalf("initial session = %+v", sess)
	}

	// Create invite link for alice (as owner).
	createRec := e.do(t, "POST", "/v1/auth/links", `{"actor":"alice","ttl_seconds":300}`, map[string]string{
		"X-Actor": "owner",
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create link status = %d: %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		ID        int64              `json:"id"`
		Actor     string             `json:"actor"`
		Kind      model.AuthLinkKind `json:"kind"`
		Code      string             `json:"code"`
		Path      string             `json:"path"`
		ExpiresAt model.Time         `json:"expires_at"`
		CreatedBy string             `json:"created_by"`
	}
	decodeJSON(t, createRec, &created)
	if created.Actor != "alice" || created.Kind != model.AuthLinkInvite || !strings.HasPrefix(created.Code, model.AuthLinkPrefix) || created.Path != "/?login="+created.Code || created.CreatedBy != "owner" {
		t.Fatalf("unexpected created link: %+v", created)
	}

	// Consume link over HTTPS (via X-Forwarded-Proto) -> Secure HttpOnly cookie.
	consumeRec := doRaw(e.h, "POST", "http://board.example.com/v1/auth/links/consume", `{"code":"`+created.Code+`"}`, map[string]string{
		"X-Client-Host":     "browser",
		"X-Forwarded-Proto": "https",
		"Origin":            "https://board.example.com",
	}, nil, "")
	if consumeRec.Code != http.StatusOK {
		t.Fatalf("consume link status = %d: %s", consumeRec.Code, consumeRec.Body.String())
	}
	cookie := findCookie(consumeRec, "agb_session")
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected secure cookie: %+v", cookie)
	}
	decodeJSON(t, consumeRec, &sess)
	if sess["authenticated"] != true || sess["actor"] != "alice" || sess["needs_setup"] != false {
		t.Fatalf("consume session = %+v", sess)
	}

	// Cookie authenticates protected request as alice.
	meRec := doRaw(e.h, "GET", "http://board.example.com/v1/actors/me", "", map[string]string{
		"X-Session-Id":  "web-alice",
		"X-Client-Host": "browser",
	}, []*http.Cookie{cookie}, "")
	if meRec.Code != http.StatusOK {
		t.Fatalf("actors/me status = %d: %s", meRec.Code, meRec.Body.String())
	}

	// Re-consuming the same link fails with 401 invalid_auth_link.
	reRec := doRaw(e.h, "POST", "http://board.example.com/v1/auth/links/consume", `{"code":"`+created.Code+`"}`, map[string]string{
		"X-Client-Host": "browser",
	}, nil, "")
	if reRec.Code != http.StatusUnauthorized {
		t.Fatalf("re-consume status = %d, want 401: %s", reRec.Code, reRec.Body.String())
	}
	if eb := decodeErr(t, reRec); eb.Error.Code != "invalid_auth_link" {
		t.Fatalf("re-consume err = %+v", eb)
	}

	// Create another link and expire it -> 401 invalid_auth_link.
	expCreate := e.do(t, "POST", "/v1/auth/links", `{"ttl_seconds":60}`, map[string]string{
		"X-Actor": "owner",
	})
	if expCreate.Code != http.StatusCreated {
		t.Fatalf("create login link status = %d: %s", expCreate.Code, expCreate.Body.String())
	}
	var loginLink struct {
		Kind model.AuthLinkKind `json:"kind"`
		Code string             `json:"code"`
	}
	decodeJSON(t, expCreate, &loginLink)
	if loginLink.Kind != model.AuthLinkLogin {
		t.Fatalf("self link kind = %q, want login", loginLink.Kind)
	}

	now = now.Add(61 * time.Second)
	expRec := doRaw(e.h, "POST", "http://board.example.com/v1/auth/links/consume", `{"code":"`+loginLink.Code+`"}`, map[string]string{
		"X-Client-Host": "browser",
	}, nil, "")
	if expRec.Code != http.StatusUnauthorized {
		t.Fatalf("expired consume status = %d, want 401: %s", expRec.Code, expRec.Body.String())
	}
	if eb := decodeErr(t, expRec); eb.Error.Code != "invalid_auth_link" {
		t.Fatalf("expired consume err = %+v", eb)
	}
}

func TestWebAuthPasskeyRegisterLoginCloneAndRevoke(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	e := newEnvWith(t, testActors, func(o *Options) {
		o.Now = func() time.Time { return now }
	})

	// IP-literal Host fails with 422 passkey_requires_domain_or_localhost.
	ipRec := doRaw(e.h, "POST", "http://127.0.0.1:8420/v1/auth/passkey/login/begin", `{}`, map[string]string{
		"X-Client-Host": "browser",
	}, nil, "")
	if ipRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("IP host login/begin status = %d, want 422: %s", ipRec.Code, ipRec.Body.String())
	}
	if eb := decodeErr(t, ipRec); eb.Error.Code != "validation_failed" || len(eb.Error.Details) == 0 || eb.Error.Details[0].Reason != "passkey_requires_domain_or_localhost" {
		t.Fatalf("IP host err = %+v", eb)
	}

	// Register passkey for owner on https://board.example.com.
	const host = "board.example.com"
	const origin = "https://board.example.com"
	regBeginRec := doRaw(e.h, "POST", "http://"+host+"/v1/auth/passkey/register/begin", `{"name":"MacBook Touch ID"}`, map[string]string{
		"Authorization":     "Bearer " + testToken,
		"X-Actor":           "owner",
		"X-Session-Id":      "s1",
		"X-Client-Host":     "browser",
		"X-Forwarded-Proto": "https",
	}, nil, "")
	if regBeginRec.Code != http.StatusOK {
		t.Fatalf("register/begin status = %d: %s", regBeginRec.Code, regBeginRec.Body.String())
	}
	var regBegin struct {
		ChallengeID string `json:"challenge_id"`
		PublicKey   struct {
			Challenge string `json:"challenge"`
			RP        struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"rp"`
			User struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"user"`
		} `json:"publicKey"`
	}
	decodeJSON(t, regBeginRec, &regBegin)
	if regBegin.ChallengeID == "" || regBegin.PublicKey.RP.ID != host || regBegin.PublicKey.RP.Name != "agent-board" {
		t.Fatalf("unexpected regBegin: %+v", regBegin)
	}
	if regBegin.PublicKey.User.ID != base64.RawURLEncoding.EncodeToString([]byte("owner")) {
		t.Fatalf("user.id = %q", regBegin.PublicKey.User.ID)
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256 key: %v", err)
	}
	credIDBytes := []byte("passkey-cred-owner-01")
	credIDB64 := base64.RawURLEncoding.EncodeToString(credIDBytes)
	coseKey := waEncodeCOSEEC2(&priv.PublicKey)
	regAuthData := waBuildAuthData(host, 0x01|0x40, 1, credIDBytes, coseKey)
	attObj := waBuildAttestationObject(regAuthData)
	regClientData := waBuildClientData("webauthn.create", regBegin.PublicKey.Challenge, origin)

	regFinishPayload, _ := json.Marshal(map[string]any{
		"challenge_id": regBegin.ChallengeID,
		"name":         "MacBook Touch ID",
		"credential": map[string]any{
			"id":         credIDB64,
			"rawId":      credIDB64,
			"type":       "public-key",
			"transports": []string{"internal", "hybrid"},
			"response": map[string]any{
				"clientDataJSON":    base64.RawURLEncoding.EncodeToString(regClientData),
				"attestationObject": base64.RawURLEncoding.EncodeToString(attObj),
			},
		},
	})
	regFinishRec := doRaw(e.h, "POST", "http://"+host+"/v1/auth/passkey/register/finish", string(regFinishPayload), map[string]string{
		"Authorization":     "Bearer " + testToken,
		"X-Actor":           "owner",
		"X-Session-Id":      "s1",
		"X-Client-Host":     "browser",
		"X-Forwarded-Proto": "https",
	}, nil, "")
	if regFinishRec.Code != http.StatusCreated {
		t.Fatalf("register/finish status = %d: %s", regFinishRec.Code, regFinishRec.Body.String())
	}
	var pkSummary model.PasskeySummary
	decodeJSON(t, regFinishRec, &pkSummary)
	if pkSummary.ID < 1 || pkSummary.Actor != "owner" || pkSummary.CredentialID != credIDB64 || pkSummary.Name != "MacBook Touch ID" {
		t.Fatalf("unexpected passkey summary: %+v", pkSummary)
	}

	// List passkeys returns the registered credential.
	listRec := e.do(t, "GET", "/v1/auth/passkeys", "", map[string]string{"X-Actor": "owner"})
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /v1/auth/passkeys status = %d: %s", listRec.Code, listRec.Body.String())
	}
	var listBody struct {
		Items []model.PasskeySummary `json:"items"`
	}
	decodeJSON(t, listRec, &listBody)
	if len(listBody.Items) != 1 || listBody.Items[0].ID != pkSummary.ID {
		t.Fatalf("passkeys list = %+v", listBody)
	}

	// Discoverable login (no actor in body) with incremented signCount (2 > 1).
	doLogin := func(signCount uint32, userHandle string) *httptest.ResponseRecorder {
		t.Helper()
		beginRec := doRaw(e.h, "POST", "http://"+host+"/v1/auth/passkey/login/begin", `{}`, map[string]string{
			"X-Client-Host":     "browser",
			"X-Forwarded-Proto": "https",
			"Origin":            origin,
		}, nil, "")
		if beginRec.Code != http.StatusOK {
			t.Fatalf("login/begin status = %d: %s", beginRec.Code, beginRec.Body.String())
		}
		var lb struct {
			ChallengeID string `json:"challenge_id"`
			PublicKey   struct {
				Challenge string `json:"challenge"`
				RPID      string `json:"rpId"`
			} `json:"publicKey"`
		}
		decodeJSON(t, beginRec, &lb)
		cd := waBuildClientData("webauthn.get", lb.PublicKey.Challenge, origin)
		ad := waBuildAuthData(host, 0x01, signCount, nil, nil)
		sig := waSignAssertion(t, priv, ad, cd)
		respObj := map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(cd),
			"authenticatorData": base64.RawURLEncoding.EncodeToString(ad),
			"signature":         base64.RawURLEncoding.EncodeToString(sig),
		}
		if userHandle != "" {
			respObj["userHandle"] = base64.RawURLEncoding.EncodeToString([]byte(userHandle))
		}
		finishPayload, _ := json.Marshal(map[string]any{
			"challenge_id": lb.ChallengeID,
			"credential": map[string]any{
				"id":       credIDB64,
				"rawId":    credIDB64,
				"type":     "public-key",
				"response": respObj,
			},
		})
		return doRaw(e.h, "POST", "http://"+host+"/v1/auth/passkey/login/finish", string(finishPayload), map[string]string{
			"X-Client-Host":     "browser",
			"X-Forwarded-Proto": "https",
			"Origin":            origin,
		}, nil, "")
	}

	loginRec := doLogin(2, "owner")
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login/finish status = %d: %s", loginRec.Code, loginRec.Body.String())
	}
	cookie := findCookie(loginRec, "agb_session")
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure {
		t.Fatalf("login cookie = %+v", cookie)
	}
	var sess map[string]any
	decodeJSON(t, loginRec, &sess)
	if sess["authenticated"] != true || sess["actor"] != "owner" || sess["has_passkey"] != true || sess["passkey_count"] != float64(1) || sess["passkey_available"] != true {
		t.Fatalf("login session = %+v", sess)
	}

	// Cloned authenticator (signCount 2 <= stored 2) fails with 401.
	cloneRec := doLogin(2, "owner")
	if cloneRec.Code != http.StatusUnauthorized {
		t.Fatalf("cloned login status = %d, want 401: %s", cloneRec.Code, cloneRec.Body.String())
	}

	// Mismatched userHandle fails with 401.
	badHandleRec := doLogin(3, "other")
	if badHandleRec.Code != http.StatusUnauthorized {
		t.Fatalf("bad userHandle status = %d, want 401: %s", badHandleRec.Code, badHandleRec.Body.String())
	}

	// Revoke passkey -> 204, then login with incremented signCount fails with 401.
	delRec := doRaw(e.h, "DELETE", "http://"+host+"/v1/auth/passkeys/"+strconv.FormatInt(pkSummary.ID, 10), "", map[string]string{
		"X-Session-Id":  "s-del",
		"X-Client-Host": "browser",
		"Origin":        origin,
	}, []*http.Cookie{cookie}, "")
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE passkey status = %d, want 204: %s", delRec.Code, delRec.Body.String())
	}

	afterRevokeRec := doLogin(4, "owner")
	if afterRevokeRec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked passkey login status = %d, want 401: %s", afterRevokeRec.Code, afterRevokeRec.Body.String())
	}
}

func TestWebAuthMultiUserIsolationAndDeviceAttribution(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	actors := []model.Actor{
		{ID: "owner", Kind: model.ActorUser},
		{ID: "alice", Kind: model.ActorUser},
		{ID: "claude", Kind: model.ActorAgent},
	}
	e := newEnvWith(t, actors, func(o *Options) {
		o.Now = func() time.Time { return now }
	})

	// Issue invite link for alice and consume it to get alice's cookie.
	linkRec := e.do(t, "POST", "/v1/auth/links", `{"actor":"alice"}`, map[string]string{"X-Actor": "owner"})
	if linkRec.Code != http.StatusCreated {
		t.Fatalf("create link status = %d: %s", linkRec.Code, linkRec.Body.String())
	}
	var linkBody struct {
		Code string `json:"code"`
	}
	decodeJSON(t, linkRec, &linkBody)

	consumeRec := doRaw(e.h, "POST", "http://localhost:8420/v1/auth/links/consume", `{"code":"`+linkBody.Code+`"}`, map[string]string{
		"X-Client-Host": "browser",
	}, nil, "")
	if consumeRec.Code != http.StatusOK {
		t.Fatalf("consume status = %d: %s", consumeRec.Code, consumeRec.Body.String())
	}
	aliceCookie := findCookie(consumeRec, "agb_session")
	if aliceCookie == nil {
		t.Fatal("missing alice cookie")
	}

	// alice's cookie with X-Actor: owner MUST fail with 403 actor_mismatch.
	spoofRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Actor":       "owner",
		"X-Session-Id":  "web-1",
		"X-Client-Host": "browser",
	}, []*http.Cookie{aliceCookie}, "")
	if spoofRec.Code != http.StatusForbidden {
		t.Fatalf("spoof status = %d, want 403: %s", spoofRec.Code, spoofRec.Body.String())
	}
	if eb := decodeErr(t, spoofRec); eb.Error.Code != "forbidden" || len(eb.Error.Details) == 0 || eb.Error.Details[0].Reason != "actor_mismatch" {
		t.Fatalf("spoof err = %+v", eb)
	}

	// CSRF guard on state-changing cookie request.
	csrfRec := doRaw(e.h, "POST", "http://localhost:8420/v1/projects", `{"key":"TST","name":"Test"}`, map[string]string{
		"X-Session-Id":   "web-1",
		"X-Client-Host":  "browser",
		"Sec-Fetch-Site": "cross-site",
	}, []*http.Cookie{aliceCookie}, "")
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("CSRF state change status = %d, want 403: %s", csrfRec.Code, csrfRec.Body.String())
	}

	// Device authorization flow approved by alice's cookie attributes token & session to alice.
	devRec := doRaw(e.h, "POST", "http://localhost:8420/v1/device-authorizations", `{"actor":"claude","client_host":"cli-box"}`, nil, nil, "")
	if devRec.Code != http.StatusCreated {
		t.Fatalf("device auth start = %d: %s", devRec.Code, devRec.Body.String())
	}
	var grant model.DeviceGrant
	decodeJSON(t, devRec, &grant)

	approveRec := doRaw(e.h, "PATCH", "http://localhost:8420/v1/device-authorizations/"+grant.UserCode, `{"status":"approved"}`, map[string]string{
		"X-Session-Id":  "web-alice",
		"X-Client-Host": "browser",
		"Origin":        "http://localhost:8420",
	}, []*http.Cookie{aliceCookie}, "")
	if approveRec.Code != http.StatusOK {
		t.Fatalf("device approve by alice = %d: %s", approveRec.Code, approveRec.Body.String())
	}

	exchRec := doRaw(e.h, "POST", "http://localhost:8420/v1/tokens", `{"device_code":"`+grant.DeviceCode+`"}`, nil, nil, "")
	if exchRec.Code != http.StatusCreated {
		t.Fatalf("token exchange = %d: %s", exchRec.Code, exchRec.Body.String())
	}
	var issued model.IssuedToken
	decodeJSON(t, exchRec, &issued)
	if issued.CreatedBy != "alice" {
		t.Fatalf("issued.CreatedBy = %q, want alice", issued.CreatedBy)
	}

	// Agent using that token gets Trace.UserID == "alice" through the auth+trace+bind pipeline.
	var capturedTrace model.Trace
	probe := &handler{
		opts:   Options{Token: testToken, Now: func() time.Time { return now }},
		store:  e.st,
		actors: map[string]model.Actor{},
	}
	for _, a := range actors {
		a.Active = true
		probe.actors[a.ID] = a
	}
	inspectHandler := probe.auth(probe.trace(probe.bind(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedTrace = TraceFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	}))))
	agentRec := doRaw(inspectHandler, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"Authorization": "Bearer " + issued.Secret,
		"X-Actor":       "claude",
		"X-Session-Id":  "agent-sess-1",
		"X-Client-Host": "cli-box",
	}, nil, "")
	if agentRec.Code != http.StatusOK {
		t.Fatalf("agent actors/me = %d: %s", agentRec.Code, agentRec.Body.String())
	}
	if capturedTrace.UserID != "alice" || capturedTrace.Actor != "claude" {
		t.Fatalf("agent trace = %+v, want Actor=claude UserID=alice", capturedTrace)
	}

	// alice's own cookie request also resolves Trace.UserID == "alice" and auto-fills Actor == "alice".
	aliceRec := doRaw(inspectHandler, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Session-Id":  "web-alice",
		"X-Client-Host": "browser",
	}, []*http.Cookie{aliceCookie}, "")
	if aliceRec.Code != http.StatusOK {
		t.Fatalf("alice cookie inspect = %d: %s", aliceRec.Code, aliceRec.Body.String())
	}
	if capturedTrace.UserID != "alice" || capturedTrace.Actor != "alice" {
		t.Fatalf("alice trace = %+v, want Actor=alice UserID=alice", capturedTrace)
	}

	// Deactivating alice immediately revokes alice's web session cookie (401/403).
	deactRec := e.do(t, "PATCH", "/v1/actors/alice", `{"active":false}`, map[string]string{"X-Actor": "owner"})
	if deactRec.Code != http.StatusOK {
		t.Fatalf("deactivate alice = %d: %s", deactRec.Code, deactRec.Body.String())
	}
	blockedRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Session-Id":  "web-alice",
		"X-Client-Host": "browser",
	}, []*http.Cookie{aliceCookie}, "")
	if blockedRec.Code != http.StatusUnauthorized && blockedRec.Code != http.StatusForbidden {
		t.Fatalf("deactivated alice cookie status = %d, want 401 or 403: %s", blockedRec.Code, blockedRec.Body.String())
	}
}

func TestWebAuthLegacyUpgradeAndLogout(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	e := newEnvWith(t, testActors, func(o *Options) {
		o.Now = func() time.Time { return now }
	})

	// Legacy shared token upgrades to HttpOnly web session cookie.
	upRec := e.do(t, "POST", "/v1/auth/session/upgrade", "", map[string]string{
		"X-Actor": "owner",
	})
	if upRec.Code != http.StatusOK {
		t.Fatalf("upgrade status = %d: %s", upRec.Code, upRec.Body.String())
	}
	cookie := findCookie(upRec, "agb_session")
	if cookie == nil || !cookie.HttpOnly || cookie.Value == "" {
		t.Fatalf("upgrade cookie = %+v", cookie)
	}
	var sess map[string]any
	decodeJSON(t, upRec, &sess)
	if sess["authenticated"] != true || sess["actor"] != "owner" {
		t.Fatalf("upgrade body = %+v", sess)
	}

	// Cookie works on protected API.
	meRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Session-Id":  "web-1",
		"X-Client-Host": "browser",
	}, []*http.Cookie{cookie}, "")
	if meRec.Code != http.StatusOK {
		t.Fatalf("actors/me after upgrade = %d: %s", meRec.Code, meRec.Body.String())
	}

	// Logout revokes session and clears cookie.
	outRec := doRaw(e.h, "POST", "http://localhost:8420/v1/auth/logout", "", map[string]string{
		"X-Client-Host": "browser",
		"Origin":        "http://localhost:8420",
	}, []*http.Cookie{cookie}, "")
	if outRec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204: %s", outRec.Code, outRec.Body.String())
	}
	cleared := findCookie(outRec, "agb_session")
	if cleared == nil || cleared.MaxAge != -1 || cleared.Value != "" {
		t.Fatalf("logout cleared cookie = %+v", cleared)
	}

	// Old cookie is now invalidated -> 401.
	afterOutRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Session-Id":  "web-1",
		"X-Client-Host": "browser",
	}, []*http.Cookie{cookie}, "")
	if afterOutRec.Code != http.StatusUnauthorized {
		t.Fatalf("actors/me after logout = %d, want 401: %s", afterOutRec.Code, afterOutRec.Body.String())
	}
}

func TestWebAuthSlidingRenewal405UserOnlyAndSSELogout(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	actors := []model.Actor{
		{ID: "owner", Kind: model.ActorUser},
		{ID: "alice", Kind: model.ActorUser},
		{ID: "claude", Kind: model.ActorAgent},
	}
	e := newEnvWith(t, actors, func(o *Options) {
		o.Now = func() time.Time { return now }
	})

	// 405 JSON on wrong method for pre-auth and protected web auth routes.
	m405 := doRaw(e.h, "DELETE", "http://localhost:8420/v1/auth/session", "", nil, nil, "")
	if m405.Code != http.StatusMethodNotAllowed || m405.Header().Get("Allow") != "GET" {
		t.Fatalf("DELETE /v1/auth/session = %d Allow=%q", m405.Code, m405.Header().Get("Allow"))
	}
	if eb := decodeErr(t, m405); eb.Error.Code != "method_not_allowed" {
		t.Fatalf("405 body = %+v", eb)
	}

	// Agent token is rejected with 403 user_only on protected auth endpoints.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{"POST", "/v1/auth/session/upgrade", ""},
		{"POST", "/v1/auth/links", `{}`},
		{"GET", "/v1/auth/passkeys", ""},
		{"POST", "/v1/auth/passkey/register/begin", `{}`},
		{"DELETE", "/v1/auth/passkeys/1", ""},
	} {
		rec := e.do(t, tc.method, tc.path, tc.body, map[string]string{"X-Actor": "claude"})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("agent %s %s = %d, want 403: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if eb := decodeErr(t, rec); len(eb.Error.Details) == 0 || eb.Error.Details[0].Reason != "user_only" {
			t.Fatalf("agent %s %s err = %+v", tc.method, tc.path, eb)
		}
	}

	// Upgrade owner to web session cookie and verify unnamed GET /v1/actors works with cookie.
	upRec := e.do(t, "POST", "/v1/auth/session/upgrade", "", map[string]string{"X-Actor": "owner"})
	if upRec.Code != http.StatusOK {
		t.Fatalf("upgrade = %d: %s", upRec.Code, upRec.Body.String())
	}
	cookie := findCookie(upRec, "agb_session")
	if cookie == nil {
		t.Fatal("missing cookie")
	}
	actorsRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors", "", map[string]string{
		"X-Session-Id":  "web-1",
		"X-Client-Host": "browser",
	}, []*http.Cookie{cookie}, "")
	if actorsRec.Code != http.StatusOK {
		t.Fatalf("unnamed GET /v1/actors with cookie = %d: %s", actorsRec.Code, actorsRec.Body.String())
	}

	// Advance clock by 31 days (remaining < 60d WebSessionRenewBefore) -> sliding Set-Cookie renewal!
	now = now.Add(31 * 24 * time.Hour)
	renewRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Session-Id":  "web-1",
		"X-Client-Host": "browser",
	}, []*http.Cookie{cookie}, "")
	if renewRec.Code != http.StatusOK {
		t.Fatalf("renew request = %d: %s", renewRec.Code, renewRec.Body.String())
	}
	renewedCookie := findCookie(renewRec, "agb_session")
	if renewedCookie == nil || renewedCookie.Value != cookie.Value || !renewedCookie.Expires.After(cookie.Expires) {
		t.Fatalf("expected renewed Set-Cookie: old=%+v new=%+v", cookie, renewedCookie)
	}

	// Duplicate passkey registration returns 409 conflict, and cross-actor delete returns 404.
	const host = "localhost:8420"
	const origin = "http://localhost:8420"
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	credID := []byte("dup-cred-01")
	credIDB64 := base64.RawURLEncoding.EncodeToString(credID)
	coseKey := waEncodeCOSEEC2(&priv.PublicKey)

	registerOnce := func() *httptest.ResponseRecorder {
		t.Helper()
		bRec := doRaw(e.h, "POST", origin+"/v1/auth/passkey/register/begin", `{"name":"Key1"}`, map[string]string{
			"X-Session-Id":  "web-1",
			"X-Client-Host": "browser",
			"Origin":        origin,
		}, []*http.Cookie{cookie}, "")
		if bRec.Code != http.StatusOK {
			t.Fatalf("register/begin = %d: %s", bRec.Code, bRec.Body.String())
		}
		var bBody struct {
			ChallengeID string `json:"challenge_id"`
			PublicKey   struct {
				Challenge string `json:"challenge"`
			} `json:"publicKey"`
		}
		decodeJSON(t, bRec, &bBody)
		ad := waBuildAuthData("localhost", 0x01|0x40, 0, credID, coseKey)
		att := waBuildAttestationObject(ad)
		cd := waBuildClientData("webauthn.create", bBody.PublicKey.Challenge, origin)
		payload, _ := json.Marshal(map[string]any{
			"challenge_id": bBody.ChallengeID,
			"credential": map[string]any{
				"id":    credIDB64,
				"rawId": credIDB64,
				"type":  "public-key",
				"response": map[string]any{
					"clientDataJSON":    base64.RawURLEncoding.EncodeToString(cd),
					"attestationObject": base64.RawURLEncoding.EncodeToString(att),
				},
			},
		})
		return doRaw(e.h, "POST", origin+"/v1/auth/passkey/register/finish", string(payload), map[string]string{
			"X-Session-Id":  "web-1",
			"X-Client-Host": "browser",
			"Origin":        origin,
		}, []*http.Cookie{cookie}, "")
	}
	firstReg := registerOnce()
	if firstReg.Code != http.StatusCreated {
		t.Fatalf("first register = %d: %s", firstReg.Code, firstReg.Body.String())
	}
	var pk model.PasskeySummary
	decodeJSON(t, firstReg, &pk)

	dupReg := registerOnce()
	if dupReg.Code != http.StatusConflict {
		t.Fatalf("duplicate register = %d, want 409: %s", dupReg.Code, dupReg.Body.String())
	}

	// alice cannot delete owner's passkey -> 404.
	crossDel := e.do(t, "DELETE", "/v1/auth/passkeys/"+strconv.FormatInt(pk.ID, 10), "", map[string]string{"X-Actor": "alice"})
	if crossDel.Code != http.StatusNotFound {
		t.Fatalf("cross-actor delete = %d, want 404: %s", crossDel.Code, crossDel.Body.String())
	}

	// SSE stream opened with web session cookie is disconnected on POST /v1/auth/logout.
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)

	sseReq, _ := http.NewRequest("GET", srv.URL+"/v1/events/stream", nil)
	sseReq.Header.Set("X-Session-Id", "web-sse")
	sseReq.Header.Set("X-Client-Host", "browser")
	sseReq.AddCookie(cookie)
	sseResp, err := srv.Client().Do(sseReq)
	if err != nil {
		t.Fatalf("open SSE: %v", err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", sseResp.StatusCode)
	}

	readDone := make(chan error, 1)
	go func() {
		_, rerr := io.ReadAll(sseResp.Body)
		readDone <- rerr
	}()

	outReq, _ := http.NewRequest("POST", srv.URL+"/v1/auth/logout", nil)
	outReq.Header.Set("X-Client-Host", "browser")
	outReq.AddCookie(cookie)
	outResp, err := srv.Client().Do(outReq)
	if err != nil {
		t.Fatalf("logout: %v", err)
	}
	outResp.Body.Close()
	if outResp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", outResp.StatusCode)
	}

	select {
	case err := <-readDone:
		if err != nil {
			t.Fatalf("SSE read after logout = %v, want EOF", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SSE stream was not disconnected on logout")
	}
}

func TestWebAuthPGSessionAttributionIfAvailable(t *testing.T) {
	if strings.TrimSpace(os.Getenv("AGB_TEST_PG_DSN")) == "" {
		t.Skip("AGB_TEST_PG_DSN not set")
	}
	a := newPGActorHarness(t)

	// Issue invite link for boss (active user in PG actor harness) and consume it.
	linkRec := a.do(t, "POST", "/v1/auth/links", `{"actor":"boss"}`, map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "owner",
		"X-Session-Id":  "s-owner",
		"X-Client-Host": "browser",
	})
	if linkRec.Code != http.StatusCreated {
		t.Fatalf("PG create link = %d: %s", linkRec.Code, linkRec.Body.String())
	}
	var lb struct {
		Code string `json:"code"`
	}
	decodeJSON(t, linkRec, &lb)

	consumeRec := doRaw(a.h, "POST", "http://localhost:8420/v1/auth/links/consume", `{"code":"`+lb.Code+`"}`, map[string]string{
		"X-Client-Host": "browser",
	}, nil, "")
	if consumeRec.Code != http.StatusOK {
		t.Fatalf("PG consume link = %d: %s", consumeRec.Code, consumeRec.Body.String())
	}
	bossCookie := findCookie(consumeRec, "agb_session")
	if bossCookie == nil {
		t.Fatal("missing PG boss cookie")
	}

	// Approve claude device auth using boss's cookie.
	devRec := doRaw(a.h, "POST", "http://localhost:8420/v1/device-authorizations", `{"actor":"claude","client_host":"cli-pg"}`, nil, nil, "")
	if devRec.Code != http.StatusCreated {
		t.Fatalf("PG device auth = %d: %s", devRec.Code, devRec.Body.String())
	}
	var grant model.DeviceGrant
	decodeJSON(t, devRec, &grant)

	appRec := doRaw(a.h, "PATCH", "http://localhost:8420/v1/device-authorizations/"+grant.UserCode, `{"status":"approved"}`, map[string]string{
		"X-Session-Id":  "web-boss",
		"X-Client-Host": "browser",
		"Origin":        "http://localhost:8420",
	}, []*http.Cookie{bossCookie}, "")
	if appRec.Code != http.StatusOK {
		t.Fatalf("PG approve = %d: %s", appRec.Code, appRec.Body.String())
	}

	exchRec := doRaw(a.h, "POST", "http://localhost:8420/v1/tokens", `{"device_code":"`+grant.DeviceCode+`"}`, nil, nil, "")
	if exchRec.Code != http.StatusCreated {
		t.Fatalf("PG exchange = %d: %s", exchRec.Code, exchRec.Body.String())
	}
	var issued model.IssuedToken
	decodeJSON(t, exchRec, &issued)
	if issued.CreatedBy != "boss" {
		t.Fatalf("PG issued.CreatedBy = %q, want boss", issued.CreatedBy)
	}

	// Agent request records session user_id == "boss" in PG.
	meRec := doRaw(a.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"Authorization": "Bearer " + issued.Secret,
		"X-Actor":       "claude",
		"X-Session-Id":  "pg-agent-s1",
		"X-Client-Host": "cli-pg",
	}, nil, "")
	if meRec.Code != http.StatusOK {
		t.Fatalf("PG agent actors/me = %d: %s", meRec.Code, meRec.Body.String())
	}
	sessRec := a.do(t, "GET", "/v1/sessions/claude/pg-agent-s1", "", map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "owner",
		"X-Session-Id":  "s-owner",
		"X-Client-Host": "browser",
	})
	if sessRec.Code != http.StatusOK {
		t.Fatalf("PG get session = %d: %s", sessRec.Code, sessRec.Body.String())
	}
	var sess model.Session
	decodeJSON(t, sessRec, &sess)
	if sess.UserID == nil || *sess.UserID != "boss" {
		t.Fatalf("PG session.UserID = %v, want boss", sess.UserID)
	}
}
