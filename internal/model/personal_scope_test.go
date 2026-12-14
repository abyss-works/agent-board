package model

import "testing"

func TestPersonalScopeHelpers(t *testing.T) {
	if got, ok := ParseScopeKind("personal"); !ok || got != ScopePersonal {
		t.Fatalf("ParseScopeKind(personal) = (%q, %v), want (%q, true)", got, ok, ScopePersonal)
	}
	for _, alias := range []string{"personal", "PERSONAL", "Personal", "  personal  "} {
		if !IsPersonalScopeAlias(alias) {
			t.Errorf("IsPersonalScopeAlias(%q) = false, want true", alias)
		}
	}
	for _, nonAlias := range []string{"", "GLOBAL", "DEMO", "personal2"} {
		if IsPersonalScopeAlias(nonAlias) {
			t.Errorf("IsPersonalScopeAlias(%q) = true, want false", nonAlias)
		}
	}

	k1 := PersonalProjectKeyForUser("alice")
	k2 := PersonalProjectKeyForUser("alice")
	k3 := PersonalProjectKeyForUser("bob")
	if k1 != k2 {
		t.Fatalf("PersonalProjectKeyForUser not deterministic: %q != %q", k1, k2)
	}
	if k1 == k3 {
		t.Fatalf("PersonalProjectKeyForUser collision between alice and bob: %q", k1)
	}
	if len(k1) != 10 || k1[0] != 'U' {
		t.Fatalf("PersonalProjectKeyForUser(alice) = %q, want 10 chars starting with U", k1)
	}
	if !ValidProjectKey(k1) {
		t.Fatalf("PersonalProjectKeyForUser(alice) = %q fails ValidProjectKey", k1)
	}
}
