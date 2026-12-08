package webauthn

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"testing"
)

// Test-only CBOR encoder helpers to build realistic WebAuthn fixtures without
// external dependencies.

func cborHead(major byte, n uint64) []byte {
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
	case n <= 0xffffffff:
		var b [5]byte
		b[0] = mt | 26
		binary.BigEndian.PutUint32(b[1:], uint32(n))
		return b[:]
	default:
		var b [9]byte
		b[0] = mt | 27
		binary.BigEndian.PutUint64(b[1:], n)
		return b[:]
	}
}

func cborUint(n uint64) []byte { return cborHead(0, n) }

func cborInt(n int64) []byte {
	if n >= 0 {
		return cborHead(0, uint64(n))
	}
	return cborHead(1, uint64(-1-n))
}

func cborBytes(b []byte) []byte {
	out := cborHead(2, uint64(len(b)))
	return append(out, b...)
}

func cborText(s string) []byte {
	out := cborHead(3, uint64(len(s)))
	return append(out, s...)
}

type cborKV struct {
	k []byte
	v []byte
}

func cborMap(entries ...cborKV) []byte {
	out := cborHead(5, uint64(len(entries)))
	for _, e := range entries {
		out = append(out, e.k...)
		out = append(out, e.v...)
	}
	return out
}

func encodeCOSEEC2(pub *ecdsa.PublicKey, alg int64, crv int64) []byte {
	x := make([]byte, 32)
	y := make([]byte, 32)
	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)
	return cborMap(
		cborKV{cborUint(1), cborUint(2)}, // kty: EC2
		cborKV{cborUint(3), cborInt(alg)},
		cborKV{cborInt(-1), cborInt(crv)},
		cborKV{cborInt(-2), cborBytes(x)},
		cborKV{cborInt(-3), cborBytes(y)},
	)
}

func encodeCOSERSA(pub *rsa.PublicKey, alg int64) []byte {
	eBytes := big.NewInt(int64(pub.E)).Bytes()
	return cborMap(
		cborKV{cborUint(1), cborUint(3)}, // kty: RSA
		cborKV{cborUint(3), cborInt(alg)},
		cborKV{cborInt(-1), cborBytes(pub.N.Bytes())},
		cborKV{cborInt(-2), cborBytes(eBytes)},
	)
}

func encodeCOSEEd25519(pub ed25519.PublicKey, alg int64, crv int64) []byte {
	return cborMap(
		cborKV{cborUint(1), cborUint(1)}, // kty: OKP
		cborKV{cborUint(3), cborInt(alg)},
		cborKV{cborInt(-1), cborInt(crv)},
		cborKV{cborInt(-2), cborBytes(pub)},
	)
}

func buildAuthData(rpID string, flags byte, signCount uint32, credID []byte, cosePubKey []byte, extCBOR []byte) []byte {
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
	if len(extCBOR) > 0 {
		buf.Write(extCBOR)
	}
	return buf.Bytes()
}

func buildAttestationObject(authData []byte) []byte {
	return cborMap(
		cborKV{cborText("fmt"), cborText("none")},
		cborKV{cborText("attStmt"), cborMap()},
		cborKV{cborText("authData"), cborBytes(authData)},
	)
}

func buildClientData(typ, challenge, origin string) []byte {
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

func makeChallenge(seed string) string {
	h := sha256.Sum256([]byte(seed))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func TestResolveRPID(t *testing.T) {
	valid := []struct {
		host string
		want string
	}{
		{"localhost", "localhost"},
		{"LOCALHOST:8080", "localhost"},
		{"board.example.com", "board.example.com"},
		{"Board.Example.COM:443", "board.example.com"},
		{"board.example.com.", "board.example.com"},
		{"sub-1.example.co.kr:8443", "sub-1.example.co.kr"},
	}
	for _, tc := range valid {
		got, err := ResolveRPID(tc.host)
		if err != nil {
			t.Errorf("ResolveRPID(%q) unexpected error: %v", tc.host, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ResolveRPID(%q) = %q, want %q", tc.host, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		".",
		"..",
		"127.0.0.1",
		"127.0.0.1:8080",
		"::1",
		"[::1]",
		"[::1]:8443",
		"2001:db8::1",
		"example.com:",
		"example.com:abc",
		"example.com:99999",
		"foo bar.com",
		"foo\tbar.com",
		"foo\nbar.com",
		"example..com",
		"example.com..",
		"-example.com",
		"example-.com",
		"foo/bar",
		"user@example.com",
		"bad_host.example.com",
	}
	for _, host := range invalid {
		got, err := ResolveRPID(host)
		if !errors.Is(err, ErrInvalidRPID) {
			t.Errorf("ResolveRPID(%q) = (%q, %v), want ErrInvalidRPID", host, got, err)
		}
	}
}

func TestResolveOrigin(t *testing.T) {
	if got := ResolveOrigin("HTTPS", "board.example.com"); got != "https://board.example.com" {
		t.Fatalf("got %q, want https://board.example.com", got)
	}
	if got := ResolveOrigin("http", " localhost:8420 "); got != "http://localhost:8420" {
		t.Fatalf("got %q, want http://localhost:8420", got)
	}
}

func TestCBORDecoderLimitsAndErrors(t *testing.T) {
	// Primitives round-trip check
	sample := cborMap(
		cborKV{cborText("u"), cborUint(100000)},
		cborKV{cborText("n"), cborInt(-257)},
		cborKV{cborText("b"), cborBytes([]byte{1, 2, 3})},
		cborKV{cborText("t"), cborText("ok")},
		cborKV{cborText("a"), append(cborHead(4, 2), append([]byte{0xf5}, 0xf4)...)},
		cborKV{cborText("z"), []byte{0xf6}},
	)
	val, err := decodeCBOR(sample)
	if err != nil {
		t.Fatalf("decodeCBOR valid sample failed: %v", err)
	}
	m, ok := val.(map[any]any)
	if !ok {
		t.Fatalf("expected map, got %T", val)
	}
	if m["u"] != uint64(100000) || m["n"] != int64(-257) || m["t"] != "ok" || m["z"] != nil {
		t.Fatalf("unexpected decoded map values: %#v", m)
	}

	// Trailing bytes must fail decodeCBOR, but succeed decodeCBORPrefix.
	withTrail := append(cborUint(7), 0x01)
	if _, rest, err := decodeCBORPrefix(withTrail); err != nil || !bytes.Equal(rest, []byte{0x01}) {
		t.Fatalf("decodeCBORPrefix failed: rest=%x err=%v", rest, err)
	}
	if _, err := decodeCBOR(withTrail); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on trailing bytes, got %v", err)
	}

	// Indefinite-length array (0x9f ... 0xff) must be rejected.
	if _, err := decodeCBOR([]byte{0x9f, 0x01, 0xff}); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on indefinite length, got %v", err)
	}

	// Truncated byte string must be rejected.
	if _, err := decodeCBOR([]byte{0x44, 0x01, 0x02}); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on truncated bytes, got %v", err)
	}

	// Deep nesting beyond max depth (e.g., 20 nested arrays) must be rejected.
	deep := make([]byte, 21)
	for i := 0; i < 20; i++ {
		deep[i] = 0x81 // array(1)
	}
	deep[20] = 0x00 // uint(0)
	if _, err := decodeCBOR(deep); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on excessive nesting, got %v", err)
	}

	// Unhashable map key (byte string) must return ErrMalformedCBOR without panicking.
	unhashable := cborMap(cborKV{cborBytes([]byte{1, 2}), cborUint(1)})
	if _, err := decodeCBOR(unhashable); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on unhashable map key, got %v", err)
	}

	// Duplicate map key must be rejected.
	dupKey := cborMap(
		cborKV{cborText("a"), cborUint(1)},
		cborKV{cborText("a"), cborUint(2)},
	)
	if _, err := decodeCBOR(dupKey); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on duplicate map key, got %v", err)
	}

	// Invalid UTF-8 text string must be rejected.
	badUTF8 := append(cborHead(3, 2), 0xff, 0xfe)
	if _, err := decodeCBOR(badUTF8); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on invalid UTF-8, got %v", err)
	}

	// Negative integer overflowing int64 (-1 - 0xffffffffffffffff) must be rejected.
	overflowNeg := []byte{0x3b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	if _, err := decodeCBOR(overflowNeg); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on negative int overflow, got %v", err)
	}

	// Array exceeding element limit (1025 elements) must be rejected.
	tooMany := append(cborHead(4, 1025), make([]byte, 1025)...)
	if _, err := decodeCBOR(tooMany); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on array exceeding element limit, got %v", err)
	}

	// ParseCOSEPublicKey must reject trailing bytes.
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256 key: %v", err)
	}
	coseTrailing := append(encodeCOSEEC2(&ecKey.PublicKey, AlgES256, 1), 0x00)
	if _, _, err := ParseCOSEPublicKey(coseTrailing); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR on trailing COSE bytes, got %v", err)
	}
}

func TestParseCOSEPublicKeyErrors(t *testing.T) {
	// Off-curve EC2 point.
	offCurve := cborMap(
		cborKV{cborUint(1), cborUint(2)},
		cborKV{cborUint(3), cborInt(AlgES256)},
		cborKV{cborInt(-1), cborInt(1)},
		cborKV{cborInt(-2), cborBytes(bytes.Repeat([]byte{0x01}, 32))},
		cborKV{cborInt(-3), cborBytes(bytes.Repeat([]byte{0x02}, 32))},
	)
	if _, _, err := ParseCOSEPublicKey(offCurve); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR for off-curve EC2 point, got %v", err)
	}

	// Short RSA key (< 2048 bits).
	shortRSA, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("generate 1024-bit RSA key: %v", err)
	}
	if _, _, err := ParseCOSEPublicKey(encodeCOSERSA(&shortRSA.PublicKey, AlgRS256)); !errors.Is(err, ErrMalformedCBOR) {
		t.Fatalf("expected ErrMalformedCBOR for 1024-bit RSA key, got %v", err)
	}

	// Unsupported algorithm.
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256 key: %v", err)
	}
	if _, _, err := ParseCOSEPublicKey(encodeCOSEEC2(&ecKey.PublicKey, -35, 1)); !errors.Is(err, ErrUnsupportedAlgorithm) {
		t.Fatalf("expected ErrUnsupportedAlgorithm for alg -35, got %v", err)
	}
	if _, _, err := ParseCOSEPublicKey(encodeCOSEEC2(&ecKey.PublicKey, AlgES256, 2)); !errors.Is(err, ErrUnsupportedAlgorithm) {
		t.Fatalf("expected ErrUnsupportedAlgorithm for P-384 curve, got %v", err)
	}
}

func TestVerifyRegistrationAndAssertion_ES256(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256 key: %v", err)
	}

	const rpID = "board.example.com"
	const origin = "https://board.example.com"
	regChallenge := makeChallenge("reg-es256")
	credID := []byte("cred-es256-001")

	coseKey := encodeCOSEEC2(&priv.PublicKey, AlgES256, 1)
	authData := buildAuthData(rpID, 0x01|0x40, 1, credID, coseKey, nil)
	attObj := buildAttestationObject(authData)
	regClientData := buildClientData("webauthn.create", regChallenge, origin)

	verified, err := VerifyRegistration(RegistrationInput{
		ExpectedChallenge: regChallenge,
		ExpectedOrigin:    origin,
		ExpectedRPID:      rpID,
		ClientDataJSON:    regClientData,
		AttestationObject: attObj,
	})
	if err != nil {
		t.Fatalf("VerifyRegistration(ES256) failed: %v", err)
	}
	if !bytes.Equal(verified.CredentialID, credID) {
		t.Fatalf("CredentialID mismatch: got %x want %x", verified.CredentialID, credID)
	}
	if verified.Alg != AlgES256 {
		t.Fatalf("Alg = %d, want %d", verified.Alg, AlgES256)
	}
	if verified.SignCount != 1 {
		t.Fatalf("SignCount = %d, want 1", verified.SignCount)
	}

	// Assertion with incremented signCount.
	authChallenge := makeChallenge("auth-es256")
	assertClientData := buildClientData("webauthn.get", authChallenge, origin)
	assertAuthData := buildAuthData(rpID, 0x01, 2, nil, nil, nil)

	cdHash := sha256.Sum256(assertClientData)
	signed := append(append([]byte(nil), assertAuthData...), cdHash[:]...)
	digest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatalf("sign ES256: %v", err)
	}

	newCount, err := VerifyAssertion(AssertionInput{
		ExpectedChallenge: authChallenge,
		ExpectedOrigin:    origin,
		ExpectedRPID:      rpID,
		ClientDataJSON:    assertClientData,
		AuthenticatorData: assertAuthData,
		Signature:         sig,
		Alg:               verified.Alg,
		PublicKeyDER:      verified.PublicKeyDER,
		StoredSignCount:   verified.SignCount,
	})
	if err != nil {
		t.Fatalf("VerifyAssertion(ES256) failed: %v", err)
	}
	if newCount != 2 {
		t.Fatalf("newCount = %d, want 2", newCount)
	}
}

func TestVerifyRegistrationAndAssertion_RS256(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA-2048 key: %v", err)
	}

	const rpID = "localhost"
	const origin = "http://localhost:8420"
	regChallenge := makeChallenge("reg-rs256")
	credID := []byte("cred-rs256-001")

	coseKey := encodeCOSERSA(&priv.PublicKey, AlgRS256)
	authData := buildAuthData(rpID, 0x01|0x40, 0, credID, coseKey, nil)
	attObj := buildAttestationObject(authData)
	regClientData := buildClientData("webauthn.create", regChallenge, origin)

	verified, err := VerifyRegistration(RegistrationInput{
		ExpectedChallenge: regChallenge,
		ExpectedOrigin:    origin,
		ExpectedRPID:      rpID,
		ClientDataJSON:    regClientData,
		AttestationObject: attObj,
	})
	if err != nil {
		t.Fatalf("VerifyRegistration(RS256) failed: %v", err)
	}
	if verified.Alg != AlgRS256 {
		t.Fatalf("Alg = %d, want %d", verified.Alg, AlgRS256)
	}

	// Synced passkey: stored=0 and new=0 is allowed.
	authChallenge := makeChallenge("auth-rs256")
	assertClientData := buildClientData("webauthn.get", authChallenge, origin)
	assertAuthData := buildAuthData(rpID, 0x01, 0, nil, nil, nil)

	cdHash := sha256.Sum256(assertClientData)
	signed := append(append([]byte(nil), assertAuthData...), cdHash[:]...)
	digest := sha256.Sum256(signed)
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign RS256: %v", err)
	}

	newCount, err := VerifyAssertion(AssertionInput{
		ExpectedChallenge: authChallenge,
		ExpectedOrigin:    origin,
		ExpectedRPID:      rpID,
		ClientDataJSON:    assertClientData,
		AuthenticatorData: assertAuthData,
		Signature:         sig,
		Alg:               verified.Alg,
		PublicKeyDER:      verified.PublicKeyDER,
		StoredSignCount:   0,
	})
	if err != nil {
		t.Fatalf("VerifyAssertion(RS256 synced passkey) failed: %v", err)
	}
	if newCount != 0 {
		t.Fatalf("newCount = %d, want 0", newCount)
	}
}

func TestVerifyRegistrationAndAssertion_EdDSA(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate Ed25519 key: %v", err)
	}

	const rpID = "board.example.com"
	const origin = "https://board.example.com"
	regChallenge := makeChallenge("reg-eddsa")
	credID := []byte("cred-eddsa-001")

	coseKey := encodeCOSEEd25519(pub, AlgEdDSA, 6)
	// Also exercise ED (0x80) extension data present after COSE key.
	extMap := cborMap(cborKV{cborText("credProps"), cborMap(cborKV{cborText("rk"), []byte{0xf5}})})
	authData := buildAuthData(rpID, 0x01|0x40|0x80, 0, credID, coseKey, extMap)
	attObj := buildAttestationObject(authData)
	regClientData := buildClientData("webauthn.create", regChallenge, origin)

	verified, err := VerifyRegistration(RegistrationInput{
		ExpectedChallenge: regChallenge,
		ExpectedOrigin:    origin,
		ExpectedRPID:      rpID,
		ClientDataJSON:    regClientData,
		AttestationObject: attObj,
	})
	if err != nil {
		t.Fatalf("VerifyRegistration(EdDSA) failed: %v", err)
	}
	if verified.Alg != AlgEdDSA {
		t.Fatalf("Alg = %d, want %d", verified.Alg, AlgEdDSA)
	}

	// Assertion with stored=0 and new=1.
	authChallenge := makeChallenge("auth-eddsa")
	assertClientData := buildClientData("webauthn.get", authChallenge, origin)
	assertAuthData := buildAuthData(rpID, 0x01, 1, nil, nil, nil)

	cdHash := sha256.Sum256(assertClientData)
	signed := append(append([]byte(nil), assertAuthData...), cdHash[:]...)
	sig := ed25519.Sign(priv, signed)

	newCount, err := VerifyAssertion(AssertionInput{
		ExpectedChallenge: authChallenge,
		ExpectedOrigin:    origin,
		ExpectedRPID:      rpID,
		ClientDataJSON:    assertClientData,
		AuthenticatorData: assertAuthData,
		Signature:         sig,
		Alg:               verified.Alg,
		PublicKeyDER:      verified.PublicKeyDER,
		StoredSignCount:   0,
	})
	if err != nil {
		t.Fatalf("VerifyAssertion(EdDSA) failed: %v", err)
	}
	if newCount != 1 {
		t.Fatalf("newCount = %d, want 1", newCount)
	}
}

func TestVerifyRegistrationFailures(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256 key: %v", err)
	}
	const rpID = "board.example.com"
	const origin = "https://board.example.com"
	challenge := makeChallenge("reg-fail")
	credID := []byte("cred-001")
	coseKey := encodeCOSEEC2(&priv.PublicKey, AlgES256, 1)
	validAuthData := buildAuthData(rpID, 0x01|0x40, 0, credID, coseKey, nil)
	validAtt := buildAttestationObject(validAuthData)
	validCD := buildClientData("webauthn.create", challenge, origin)

	cases := []struct {
		name string
		in   RegistrationInput
		want error
	}{
		{
			name: "invalid clientData JSON",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    []byte("{not-json"),
				AttestationObject: validAtt,
			},
			want: ErrInvalidClientData,
		},
		{
			name: "wrong clientData type",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    buildClientData("webauthn.get", challenge, origin),
				AttestationObject: validAtt,
			},
			want: ErrInvalidClientData,
		},
		{
			name: "challenge mismatch",
			in: RegistrationInput{
				ExpectedChallenge: makeChallenge("other"),
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: validAtt,
			},
			want: ErrChallengeMismatch,
		},
		{
			name: "origin mismatch",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    "https://evil.example.com",
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: validAtt,
			},
			want: ErrOriginMismatch,
		},
		{
			name: "rpIdHash mismatch",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      "other.example.com",
				ClientDataJSON:    validCD,
				AttestationObject: validAtt,
			},
			want: ErrRPIDMismatch,
		},
		{
			name: "UP flag not set",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: buildAttestationObject(buildAuthData(rpID, 0x40, 0, credID, coseKey, nil)),
			},
			want: ErrUserNotPresent,
		},
		{
			name: "AT flag not set",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: buildAttestationObject(buildAuthData(rpID, 0x01, 0, nil, nil, nil)),
			},
			want: ErrNoAttestedCredential,
		},
		{
			name: "malformed CBOR attestationObject",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: []byte{0xa2, 0x61, 'a'},
			},
			want: ErrMalformedCBOR,
		},
		{
			name: "empty credential ID",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: buildAttestationObject(buildAuthData(rpID, 0x01|0x40, 0, nil, coseKey, nil)),
			},
			want: ErrNoAttestedCredential,
		},
		{
			name: "trailing bytes after COSE key without ED flag",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: buildAttestationObject(buildAuthData(rpID, 0x01|0x40, 0, credID, coseKey, []byte{0x01})),
			},
			want: ErrMalformedCBOR,
		},
		{
			name: "unsupported COSE algorithm",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: buildAttestationObject(buildAuthData(rpID, 0x01|0x40, 0, credID, encodeCOSEEC2(&priv.PublicKey, -35, 1), nil)),
			},
			want: ErrUnsupportedAlgorithm,
		},
		{
			name: "credential ID exceeds 1023 bytes",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: buildAttestationObject(buildAuthData(rpID, 0x01|0x40, 0, bytes.Repeat([]byte{'a'}, 1024), coseKey, nil)),
			},
			want: ErrNoAttestedCredential,
		},
		{
			name: "truncated authData below 37 bytes",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: buildAttestationObject(make([]byte, 36)),
			},
			want: ErrMalformedCBOR,
		},
		{
			name: "ED flag set without extension data",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AttestationObject: buildAttestationObject(buildAuthData(rpID, 0x01|0x40|0x80, 0, credID, coseKey, nil)),
			},
			want: ErrMalformedCBOR,
		},
		{
			name: "crossOrigin true rejected",
			in: RegistrationInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    []byte(`{"type":"webauthn.create","challenge":"` + challenge + `","origin":"` + origin + `","crossOrigin":true}`),
				AttestationObject: validAtt,
			},
			want: ErrOriginMismatch,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := VerifyRegistration(tc.in)
			if !errors.Is(err, tc.want) {
				t.Fatalf("VerifyRegistration() err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifyAssertionFailures(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256 key: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}

	const rpID = "board.example.com"
	const origin = "https://board.example.com"
	challenge := makeChallenge("assert-fail")
	validCD := buildClientData("webauthn.get", challenge, origin)

	sign := func(authData, cd []byte) []byte {
		cdHash := sha256.Sum256(cd)
		signed := append(append([]byte(nil), authData...), cdHash[:]...)
		digest := sha256.Sum256(signed)
		sig, signErr := ecdsa.SignASN1(rand.Reader, priv, digest[:])
		if signErr != nil {
			t.Fatalf("sign: %v", signErr)
		}
		return sig
	}

	authCount6 := buildAuthData(rpID, 0x01, 6, nil, nil, nil)
	sigCount6 := sign(authCount6, validCD)
	badSig := append([]byte(nil), sigCount6...)
	badSig[len(badSig)-1] ^= 0xff

	authCount5 := buildAuthData(rpID, 0x01, 5, nil, nil, nil)
	sigCount5 := sign(authCount5, validCD)

	authCount4 := buildAuthData(rpID, 0x01, 4, nil, nil, nil)
	sigCount4 := sign(authCount4, validCD)

	authCount0 := buildAuthData(rpID, 0x01, 0, nil, nil, nil)
	sigCount0 := sign(authCount0, validCD)

	authNoUP := buildAuthData(rpID, 0x00, 6, nil, nil, nil)
	sigNoUP := sign(authNoUP, validCD)

	cases := []struct {
		name string
		in   AssertionInput
		want error
	}{
		{
			name: "wrong clientData type",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    buildClientData("webauthn.create", challenge, origin),
				AuthenticatorData: authCount6,
				Signature:         sigCount6,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrInvalidClientData,
		},
		{
			name: "challenge mismatch",
			in: AssertionInput{
				ExpectedChallenge: makeChallenge("wrong"),
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount6,
				Signature:         sigCount6,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrChallengeMismatch,
		},
		{
			name: "origin mismatch",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    "https://wrong.example.com",
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount6,
				Signature:         sigCount6,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrOriginMismatch,
		},
		{
			name: "rpIdHash mismatch",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      "wrong.example.com",
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount6,
				Signature:         sigCount6,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrRPIDMismatch,
		},
		{
			name: "UP flag not set",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authNoUP,
				Signature:         sigNoUP,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrUserNotPresent,
		},
		{
			name: "invalid signature",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount6,
				Signature:         badSig,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrInvalidSignature,
		},
		{
			name: "cloned authenticator equal signCount",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount5,
				Signature:         sigCount5,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrClonedAuthenticator,
		},
		{
			name: "cloned authenticator regressed signCount",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount4,
				Signature:         sigCount4,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrClonedAuthenticator,
		},
		{
			name: "cloned authenticator regressed to zero",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount0,
				Signature:         sigCount0,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrClonedAuthenticator,
		},
		{
			name: "unsupported algorithm",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount6,
				Signature:         sigCount6,
				Alg:               -35,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrUnsupportedAlgorithm,
		},
		{
			name: "algorithm and key type mismatch",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount6,
				Signature:         sigCount6,
				Alg:               AlgEdDSA,
				PublicKeyDER:      pubDER,
				StoredSignCount:   5,
			},
			want: ErrInvalidSignature,
		},
		{
			name: "truncated authenticatorData",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: make([]byte, 36),
				Signature:         sigCount6,
				Alg:               AlgES256,
				PublicKeyDER:      pubDER,
				StoredSignCount:   0,
			},
			want: ErrInvalidSignature,
		},
		{
			name: "malformed public key DER",
			in: AssertionInput{
				ExpectedChallenge: challenge,
				ExpectedOrigin:    origin,
				ExpectedRPID:      rpID,
				ClientDataJSON:    validCD,
				AuthenticatorData: authCount6,
				Signature:         sigCount6,
				Alg:               AlgES256,
				PublicKeyDER:      []byte{0x01, 0x02, 0x03},
				StoredSignCount:   5,
			},
			want: ErrInvalidSignature,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := VerifyAssertion(tc.in)
			if !errors.Is(err, tc.want) {
				t.Fatalf("VerifyAssertion() err = %v, want %v", err, tc.want)
			}
		})
	}
}
