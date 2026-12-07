package model

import "time"

// Web authentication prefixes and lifetimes.
const (
	// WebSessionPrefix starts every web session secret.
	WebSessionPrefix = "agbs_"
	// AuthLinkPrefix starts every one-time authentication link secret.
	AuthLinkPrefix = "agbl_"

	// WebSessionTTL is the lifetime of a web session.
	WebSessionTTL = 90 * 24 * time.Hour
	// WebSessionRenewBefore is the remaining-lifetime threshold below which
	// a web session is renewed on use.
	WebSessionRenewBefore = 60 * 24 * time.Hour

	// DefaultAuthLinkTTL is the default lifetime of a login or invite link.
	DefaultAuthLinkTTL = 15 * time.Minute
	// SetupAuthLinkTTL is the default lifetime of an initial setup link.
	SetupAuthLinkTTL = 24 * time.Hour
	// MinAuthLinkTTL is the shortest allowed authentication link lifetime.
	MinAuthLinkTTL = time.Minute
	// MaxAuthLinkTTL is the longest allowed authentication link lifetime.
	MaxAuthLinkTTL = 24 * time.Hour
)

// AuthLinkKind classifies a one-time authentication link.
type AuthLinkKind string

const (
	AuthLinkSetup  AuthLinkKind = "setup"
	AuthLinkInvite AuthLinkKind = "invite"
	AuthLinkLogin  AuthLinkKind = "login"
)

// WebSession is a browser authentication session for an actor.
type WebSession struct {
	ID         int64  `json:"id"`
	Actor      string `json:"actor"`
	Label      string `json:"label"`
	CreatedAt  Time   `json:"created_at"`
	ExpiresAt  Time   `json:"expires_at"`
	LastUsedAt *Time  `json:"last_used_at"`
	RevokedAt  *Time  `json:"revoked_at"`
}

// WebSessionInput carries the parameters needed to create a web session.
type WebSessionInput struct {
	Actor     string
	Secret    string
	Label     string
	Now       time.Time
	ExpiresAt time.Time
}

// PasskeyCredential is a registered WebAuthn passkey credential for an actor.
type PasskeyCredential struct {
	ID           int64    `json:"id"`
	Actor        string   `json:"actor"`
	CredentialID string   `json:"credential_id"`
	Alg          int64    `json:"alg"`
	PublicKeyDER []byte   `json:"public_key_der"`
	SignCount    int64    `json:"sign_count"`
	Transports   []string `json:"transports"`
	Name         string   `json:"name"`
	CreatedAt    Time     `json:"created_at"`
	LastUsedAt   *Time    `json:"last_used_at"`
	RevokedAt    *Time    `json:"revoked_at"`
}

// PasskeySummary is the public metadata view of a registered passkey.
type PasskeySummary struct {
	ID           int64    `json:"id"`
	Actor        string   `json:"actor"`
	CredentialID string   `json:"credential_id"`
	Name         string   `json:"name"`
	Transports   []string `json:"transports"`
	CreatedAt    Time     `json:"created_at"`
	LastUsedAt   *Time    `json:"last_used_at"`
}

// Summary converts a PasskeyCredential into its public summary representation.
func (p PasskeyCredential) Summary() PasskeySummary {
	transports := make([]string, len(p.Transports))
	copy(transports, p.Transports)
	return PasskeySummary{
		ID:           p.ID,
		Actor:        p.Actor,
		CredentialID: p.CredentialID,
		Name:         p.Name,
		Transports:   transports,
		CreatedAt:    p.CreatedAt,
		LastUsedAt:   p.LastUsedAt,
	}
}

// PasskeyInput carries the parameters needed to store a passkey credential.
type PasskeyInput struct {
	Actor        string
	CredentialID string
	Alg          int64
	PublicKeyDER []byte
	SignCount    int64
	Transports   []string
	Name         string
	Now          time.Time
}

// AuthLink is a one-time authentication link record.
type AuthLink struct {
	ID        int64        `json:"id"`
	Actor     string       `json:"actor"`
	Kind      AuthLinkKind `json:"kind"`
	CreatedBy string       `json:"created_by"`
	CreatedAt Time         `json:"created_at"`
	ExpiresAt Time         `json:"expires_at"`
	UsedAt    *Time        `json:"used_at"`
	RevokedAt *Time        `json:"revoked_at"`
}

// AuthLinkInput carries the parameters needed to issue an authentication link.
type AuthLinkInput struct {
	Actor     string
	Secret    string
	Kind      AuthLinkKind
	CreatedBy string
	Now       time.Time
	ExpiresAt time.Time
}
