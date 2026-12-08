package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDeviceStatuses(t *testing.T) {
	want := []DeviceStatus{DevicePending, DeviceApproved, DeviceDenied}
	if !reflect.DeepEqual(DeviceStatuses, want) {
		t.Fatalf("DeviceStatuses = %v, want %v", DeviceStatuses, want)
	}
	for _, v := range []string{"pending", "approved", "denied"} {
		if got, ok := ParseDeviceStatus(v); !ok || string(got) != v {
			t.Errorf("ParseDeviceStatus(%q) = %q, %v", v, got, ok)
		}
	}
	for _, v := range []string{"", "Approved", "approve", "expired", "all"} {
		if _, ok := ParseDeviceStatus(v); ok {
			t.Errorf("ParseDeviceStatus(%q) must fail", v)
		}
	}
}

func TestParseTokenFilter(t *testing.T) {
	for _, v := range []string{"active", "revoked", "all"} {
		if got, ok := ParseTokenFilter(v); !ok || string(got) != v {
			t.Errorf("ParseTokenFilter(%q) = %q, %v", v, got, ok)
		}
	}
	// The filter is one value; a comma separated list is not part of the contract.
	for _, v := range []string{"", "Active", "active,revoked", "open", "deleted"} {
		if _, ok := ParseTokenFilter(v); ok {
			t.Errorf("ParseTokenFilter(%q) must fail", v)
		}
	}
}

func TestNormalizeUserCode(t *testing.T) {
	// Case and hyphens do not matter; the canonical form is XXXX-XXXX.
	for in, want := range map[string]string{
		"BDFG-HJKL":  "BDFG-HJKL",
		"bdfg-hjkl":  "BDFG-HJKL",
		"BDFGHJKL":   "BDFG-HJKL",
		"bdfghjkl":   "BDFG-HJKL",
		"BdFg-HjKl":  "BDFG-HJKL",
		"BD-FGH-JKL": "BDFG-HJKL",
		"BCDF-GHJK":  "BCDF-GHJK",
		"ZXWV-TSRQ":  "ZXWV-TSRQ",
	} {
		if got, ok := NormalizeUserCode(in); !ok || got != want {
			t.Errorf("NormalizeUserCode(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	// Vowels and digits are not in the alphabet, nor are spaces, other lengths,
	// and letters that only fold to an alphabet letter outside ASCII.
	for _, in := range []string{
		"", "-", "BDFG-HJK", "BDFG-HJKLM", "BDFG-HJKA", "ADFG-HJKL", "BDFG-HJK1", "BDFG HJKL", " BDFG-HJKL", "BDFG-HJKL ",
		"BDFG--HJK", "BDFG-HJKſ", "BDFG-HJK_", "BDFG/HJKL", "한글한글한글한글",
	} {
		if got, ok := NormalizeUserCode(in); ok {
			t.Errorf("NormalizeUserCode(%q) = %q, want a failure", in, got)
		}
	}
}

func TestUserCodeAlphabetHasNoVowelsOrLookalikes(t *testing.T) {
	if len(UserCodeAlphabet) != 20 {
		t.Fatalf("alphabet = %q", UserCodeAlphabet)
	}
	if UserCodeAlphabet != "BCDFGHJKLMNPQRSTVWXZ" {
		t.Errorf("alphabet = %q", UserCodeAlphabet)
	}
	if strings.ContainsAny(UserCodeAlphabet, "AEIOUY01") {
		t.Errorf("alphabet %q holds a vowel or a digit lookalike", UserCodeAlphabet)
	}
}

func TestValidateDeviceRequest(t *testing.T) {
	actors := map[string]Actor{
		"owner":   {ID: "owner", Kind: ActorUser, Active: true},
		"claude":  {ID: "claude", Kind: ActorAgent, Active: true},
		"codex":   {ID: "codex", Kind: ActorAgent, Active: true},
		"agent42": {ID: "agent42", Kind: ActorAgent, Active: true},
	}
	cases := []struct {
		name       string
		actor      string
		clientHost string
		want       []string // field of each violation, in order
		wantReason string
	}{
		{"agent and host", "codex", "DESKTOP-RPLTFHM", nil, ""},
		{"alphanumeric registered agent", "agent42", "desk", nil, ""},
		{"host with dots", "claude", "desk-win10.local", nil, ""},
		{"host of 64 characters", "claude", strings.Repeat("h", 62) + ".a", nil, ""},
		{"unregistered valid actor", "unregbot", "desk", nil, ""},
		{"unregistered valid actor and empty host", "unregbot", "", []string{"client_host"}, ""},
		{"user actor", "owner", "desk", nil, ""},
		{"invalid actor format uppercase", "BadActor", "desk", []string{"actor"}, ""},
		{"invalid actor format hyphen", "bad-actor", "desk", []string{"actor"}, ""},
		{"invalid actor format underscore", "Bad_Actor", "desk", []string{"actor"}, ""},
		{"invalid actor format too long", strings.Repeat("a", 33), "desk", []string{"actor"}, ""},
		{"empty actor", "", "desk", []string{"actor"}, ""},
		{"empty host", "claude", "", []string{"client_host"}, ""},
		{"host with a space", "claude", "my host", []string{"client_host"}, ""},
		{"host with a leading hyphen", "claude", "-desk", []string{"client_host"}, ""},
		{"host of 65 characters", "claude", strings.Repeat("h", 65), []string{"client_host"}, ""},
		{"every violation at once", "BadActor", "", []string{"actor", "client_host"}, ""},
	}
	for _, c := range cases {
		err := ValidateDeviceRequest(c.actor, c.clientHost, actors)
		var got []string
		var gotReason string
		if err != nil {
			ve, ok := err.(*ValidationError)
			if !ok {
				t.Errorf("%s: err = %v, want a *ValidationError", c.name, err)
				continue
			}
			for _, f := range ve.Fields {
				got = append(got, f.Field)
			}
			if len(ve.Fields) > 0 {
				gotReason = ve.Fields[0].Reason
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: violations = %v, want %v", c.name, got, c.want)
		}
		if c.wantReason != "" && gotReason != c.wantReason {
			t.Errorf("%s: reason = %q, want %q", c.name, gotReason, c.wantReason)
		}
	}
}

func TestTokenJSON(t *testing.T) {
	created, err := ParseTime("2026-10-19T01:21:10.000Z")
	if err != nil {
		t.Fatal(err)
	}
	fresh := Token{ID: 7, Actor: "codex", ClientHost: "DESKTOP-RPLTFHM", CreatedAt: created, CreatedBy: "owner"}
	b, err := json.Marshal(fresh)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":7,"actor":"codex","client_host":"DESKTOP-RPLTFHM","created_at":"2026-10-19T01:21:10.000Z","created_by":"owner",` +
		`"last_used_at":null,"revoked_at":null,"revoked_by":null,"revoked_session":null,"revoked_host":null}`
	if string(b) != want {
		t.Errorf("token JSON =\n%s\nwant\n%s", b, want)
	}

	used, revoked, by, session, host := created, created, "owner", "s-1", "pc"
	full := Token{ID: 8, Actor: "claude", ClientHost: "desk", CreatedAt: created, CreatedBy: "owner", LastUsedAt: &used, RevokedAt: &revoked, RevokedBy: &by,
		RevokedSession: &session, RevokedHost: &host}
	b, _ = json.Marshal(full)
	want = `{"id":8,"actor":"claude","client_host":"desk","created_at":"2026-10-19T01:21:10.000Z","created_by":"owner",` +
		`"last_used_at":"2026-10-19T01:21:10.000Z","revoked_at":"2026-10-19T01:21:10.000Z","revoked_by":"owner","revoked_session":"s-1","revoked_host":"pc"}`
	if string(b) != want {
		t.Errorf("revoked token JSON =\n%s\nwant\n%s", b, want)
	}

	// The exchange response is the token followed by its secret, which no other view shows.
	b, _ = json.Marshal(IssuedToken{Token: fresh, Secret: "agb_secret"})
	want = `{"id":7,"actor":"codex","client_host":"DESKTOP-RPLTFHM","created_at":"2026-10-19T01:21:10.000Z","created_by":"owner",` +
		`"last_used_at":null,"revoked_at":null,"revoked_by":null,"revoked_session":null,"revoked_host":null,"token":"agb_secret"}`
	if string(b) != want {
		t.Errorf("issued token JSON =\n%s\nwant\n%s", b, want)
	}
	if strings.Contains(string(mustJSON(t, fresh)), `"token"`) {
		t.Error("a token view must not carry the secret")
	}

	reqJSON := string(mustJSON(t, IssueTokenRequest{Actor: "claude", ClientHost: "laptop"}))
	if reqJSON != `{"actor":"claude","client_host":"laptop"}` {
		t.Errorf("IssueTokenRequest JSON = %s", reqJSON)
	}
}

func TestDeviceAuthorizationJSON(t *testing.T) {
	created, _ := ParseTime("2026-10-19T01:20:00.000Z")
	expires, _ := ParseTime("2026-10-19T01:30:00.000Z")
	d := DeviceAuthorization{UserCode: "BDFG-HJKL", Actor: "codex", ClientHost: "DESKTOP-RPLTFHM", Status: DevicePending, CreatedAt: created, ExpiresAt: expires}
	want := `{"user_code":"BDFG-HJKL","actor":"codex","client_host":"DESKTOP-RPLTFHM","status":"pending","new_actor":false,` +
		`"created_at":"2026-10-19T01:20:00.000Z","expires_at":"2026-10-19T01:30:00.000Z"}`
	if got := string(mustJSON(t, d)); got != want {
		t.Errorf("device authorization JSON =\n%s\nwant\n%s", got, want)
	}
	d.NewActor = true
	wantNew := `{"user_code":"BDFG-HJKL","actor":"codex","client_host":"DESKTOP-RPLTFHM","status":"pending","new_actor":true,` +
		`"created_at":"2026-10-19T01:20:00.000Z","expires_at":"2026-10-19T01:30:00.000Z"}`
	if got := string(mustJSON(t, d)); got != wantNew {
		t.Errorf("device authorization (new_actor) JSON =\n%s\nwant\n%s", got, wantNew)
	}

	g := DeviceGrant{DeviceCode: "dev", UserCode: "BDFG-HJKL", ExpiresIn: DeviceExpiresIn, Interval: DeviceInterval}
	want = `{"device_code":"dev","user_code":"BDFG-HJKL","expires_in":600,"interval":5}`
	if got := string(mustJSON(t, g)); got != want {
		t.Errorf("device grant JSON =\n%s\nwant\n%s", got, want)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
