// Package webauthn implements W3C WebAuthn Passkey registration and assertion
// verification using only the Go standard library.
package webauthn

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"unicode"
)

// Sentinel errors returned by WebAuthn verification and RP ID resolution.
var (
	ErrInvalidRPID          = errors.New("invalid RP ID")
	ErrInvalidClientData    = errors.New("invalid clientDataJSON")
	ErrChallengeMismatch    = errors.New("challenge mismatch")
	ErrOriginMismatch       = errors.New("origin mismatch")
	ErrRPIDMismatch         = errors.New("RP ID hash mismatch")
	ErrUserNotPresent       = errors.New("user present flag not set")
	ErrNoAttestedCredential = errors.New("attested credential data missing or invalid")
	ErrUnsupportedAlgorithm = errors.New("unsupported COSE algorithm")
	ErrInvalidSignature     = errors.New("invalid assertion signature")
	ErrClonedAuthenticator  = errors.New("cloned authenticator detected")
	ErrMalformedCBOR        = errors.New("malformed CBOR")
)

// Supported COSE algorithm identifiers.
const (
	AlgES256 int64 = -7
	AlgEdDSA int64 = -8
	AlgRS256 int64 = -257
)

const (
	minAuthDataLen             = 37
	aaguidLen                  = 16
	maxCredentialIDLen         = 1023
	flagUserPresent            = 0x01
	flagAttestedCredentialData = 0x40
	flagExtensionData          = 0x80
)

// ResolveRPID derives and validates a WebAuthn Relying Party ID from an HTTP
// Host header. It strips any port, lowercases the hostname, removes a single
// trailing dot, and rejects empty values, IP literals, whitespace, control
// characters, and invalid DNS hostnames.
func ResolveRPID(hostHeader string) (string, error) {
	if hostHeader == "" {
		return "", ErrInvalidRPID
	}
	for _, r := range hostHeader {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", ErrInvalidRPID
		}
	}

	host := hostHeader
	if strings.HasPrefix(hostHeader, "[") {
		if h, port, err := net.SplitHostPort(hostHeader); err == nil {
			if !validPort(port) {
				return "", ErrInvalidRPID
			}
			host = h
		} else {
			return "", ErrInvalidRPID
		}
	} else if strings.Contains(hostHeader, ":") {
		h, port, err := net.SplitHostPort(hostHeader)
		if err != nil || !validPort(port) {
			return "", ErrInvalidRPID
		}
		host = h
	}

	host = strings.ToLower(host)
	host = strings.TrimSuffix(host, ".")
	if host == "" || len(host) > 253 {
		return "", ErrInvalidRPID
	}
	if net.ParseIP(host) != nil {
		return "", ErrInvalidRPID
	}
	if !validDNSName(host) {
		return "", ErrInvalidRPID
	}
	return host, nil
}

func validPort(port string) bool {
	if port == "" {
		return false
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func validDNSName(host string) bool {
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			isAlnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
			if !isAlnum && c != '-' {
				return false
			}
			if (i == 0 || i == len(label)-1) && !isAlnum {
				return false
			}
		}
	}
	return true
}

// ResolveOrigin constructs a WebAuthn origin string from scheme and Host header.
func ResolveOrigin(scheme, hostHeader string) string {
	return strings.ToLower(strings.TrimSpace(scheme)) + "://" + strings.ToLower(strings.TrimSpace(hostHeader))
}

type collectedClientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin,omitempty"`
}

func verifyClientData(raw []byte, expectedType, expectedChallenge, expectedOrigin string) error {
	if expectedChallenge == "" {
		return ErrChallengeMismatch
	}
	if expectedOrigin == "" {
		return ErrOriginMismatch
	}

	var cd collectedClientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidClientData, err)
	}
	if cd.Type != expectedType {
		return fmt.Errorf("%w: unexpected type %q", ErrInvalidClientData, cd.Type)
	}
	if subtle.ConstantTimeCompare([]byte(cd.Challenge), []byte(expectedChallenge)) != 1 {
		return ErrChallengeMismatch
	}
	if cd.Origin != expectedOrigin || cd.CrossOrigin {
		return ErrOriginMismatch
	}
	return nil
}

// RegistrationInput holds the client response and server expectations for a
// WebAuthn registration ceremony.
type RegistrationInput struct {
	ExpectedChallenge string
	ExpectedOrigin    string
	ExpectedRPID      string
	ClientDataJSON    []byte
	AttestationObject []byte
}

// VerifiedCredential is the extracted credential material from a verified
// registration response.
type VerifiedCredential struct {
	CredentialID []byte
	Alg          int64
	PublicKeyDER []byte
	SignCount    int64
}

// VerifyRegistration validates a WebAuthn registration response and returns
// the verified credential metadata and PKIX DER public key.
func VerifyRegistration(in RegistrationInput) (*VerifiedCredential, error) {
	if in.ExpectedRPID == "" {
		return nil, ErrInvalidRPID
	}
	if err := verifyClientData(in.ClientDataJSON, "webauthn.create", in.ExpectedChallenge, in.ExpectedOrigin); err != nil {
		return nil, err
	}

	attVal, err := decodeCBOR(in.AttestationObject)
	if err != nil {
		return nil, err
	}
	attMap, ok := attVal.(map[any]any)
	if !ok {
		return nil, fmt.Errorf("%w: attestationObject must be a map", ErrMalformedCBOR)
	}
	authDataVal, ok := attMap["authData"]
	if !ok {
		return nil, fmt.Errorf("%w: missing authData", ErrMalformedCBOR)
	}
	authData, ok := authDataVal.([]byte)
	if !ok || len(authData) < minAuthDataLen {
		return nil, fmt.Errorf("%w: invalid authData", ErrMalformedCBOR)
	}

	expectedRPHash := sha256.Sum256([]byte(in.ExpectedRPID))
	if subtle.ConstantTimeCompare(authData[:32], expectedRPHash[:]) != 1 {
		return nil, ErrRPIDMismatch
	}

	flags := authData[32]
	if flags&flagUserPresent == 0 {
		return nil, ErrUserNotPresent
	}
	if flags&flagAttestedCredentialData == 0 {
		return nil, ErrNoAttestedCredential
	}

	signCount := int64(binary.BigEndian.Uint32(authData[33:37]))

	offset := minAuthDataLen
	if len(authData) < offset+aaguidLen+2 {
		return nil, ErrNoAttestedCredential
	}
	offset += aaguidLen
	credIDLen := int(binary.BigEndian.Uint16(authData[offset : offset+2]))
	offset += 2
	if credIDLen < 1 || credIDLen > maxCredentialIDLen || len(authData) < offset+credIDLen {
		return nil, ErrNoAttestedCredential
	}
	credID := make([]byte, credIDLen)
	copy(credID, authData[offset:offset+credIDLen])
	offset += credIDLen

	if offset >= len(authData) {
		return nil, fmt.Errorf("%w: missing credential public key", ErrMalformedCBOR)
	}

	coseVal, rest, err := decodeCBORPrefix(authData[offset:])
	if err != nil {
		return nil, err
	}
	if flags&flagExtensionData != 0 {
		if len(rest) == 0 {
			return nil, fmt.Errorf("%w: ED flag set without extension data", ErrMalformedCBOR)
		}
		extVal, err := decodeCBOR(rest)
		if err != nil {
			return nil, err
		}
		if _, ok := extVal.(map[any]any); !ok {
			return nil, fmt.Errorf("%w: extension data must be a map", ErrMalformedCBOR)
		}
	} else if len(rest) != 0 {
		return nil, fmt.Errorf("%w: unexpected trailing bytes in authData", ErrMalformedCBOR)
	}

	alg, der, err := parseCOSEKeyMap(coseVal)
	if err != nil {
		return nil, err
	}

	return &VerifiedCredential{
		CredentialID: credID,
		Alg:          alg,
		PublicKeyDER: der,
		SignCount:    signCount,
	}, nil
}

// AssertionInput holds the client response, stored credential key, and server
// expectations for a WebAuthn authentication assertion.
type AssertionInput struct {
	ExpectedChallenge string
	ExpectedOrigin    string
	ExpectedRPID      string
	ClientDataJSON    []byte
	AuthenticatorData []byte
	Signature         []byte
	Alg               int64
	PublicKeyDER      []byte
	StoredSignCount   int64
}

// VerifyAssertion validates a WebAuthn authentication assertion and returns
// the updated authenticator signature counter.
func VerifyAssertion(in AssertionInput) (int64, error) {
	if in.ExpectedRPID == "" {
		return 0, ErrInvalidRPID
	}
	if err := verifyClientData(in.ClientDataJSON, "webauthn.get", in.ExpectedChallenge, in.ExpectedOrigin); err != nil {
		return 0, err
	}

	if len(in.AuthenticatorData) < minAuthDataLen {
		return 0, fmt.Errorf("%w: authenticatorData too short", ErrInvalidSignature)
	}

	expectedRPHash := sha256.Sum256([]byte(in.ExpectedRPID))
	if subtle.ConstantTimeCompare(in.AuthenticatorData[:32], expectedRPHash[:]) != 1 {
		return 0, ErrRPIDMismatch
	}
	if in.AuthenticatorData[32]&flagUserPresent == 0 {
		return 0, ErrUserNotPresent
	}

	newCount := int64(binary.BigEndian.Uint32(in.AuthenticatorData[33:37]))

	clientDataHash := sha256.Sum256(in.ClientDataJSON)
	signed := make([]byte, 0, len(in.AuthenticatorData)+len(clientDataHash))
	signed = append(signed, in.AuthenticatorData...)
	signed = append(signed, clientDataHash[:]...)

	pub, err := x509.ParsePKIXPublicKey(in.PublicKeyDER)
	if err != nil {
		return 0, fmt.Errorf("%w: parse public key: %v", ErrInvalidSignature, err)
	}

	switch in.Alg {
	case AlgES256:
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok || ecPub.Curve != elliptic.P256() {
			return 0, ErrInvalidSignature
		}
		digest := sha256.Sum256(signed)
		if !ecdsa.VerifyASN1(ecPub, digest[:], in.Signature) {
			return 0, ErrInvalidSignature
		}
	case AlgRS256:
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return 0, ErrInvalidSignature
		}
		digest := sha256.Sum256(signed)
		if err := rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, digest[:], in.Signature); err != nil {
			return 0, ErrInvalidSignature
		}
	case AlgEdDSA:
		edPub, ok := pub.(ed25519.PublicKey)
		if !ok {
			return 0, ErrInvalidSignature
		}
		if !ed25519.Verify(edPub, signed, in.Signature) {
			return 0, ErrInvalidSignature
		}
	default:
		return 0, ErrUnsupportedAlgorithm
	}

	if (in.StoredSignCount > 0 || newCount > 0) && newCount <= in.StoredSignCount {
		return 0, ErrClonedAuthenticator
	}

	return newCount, nil
}
