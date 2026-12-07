package webauthn

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"unicode/utf8"
)

const (
	maxCBORDepth      = 16
	maxCBORElements   = 1024
	maxCBORTotalItems = 4096

	coseKtyOKP = 1
	coseKtyEC2 = 2
	coseKtyRSA = 3

	coseCrvP256    = 1
	coseCrvEd25519 = 6

	minRSAModulusBits = 2048
	maxRSAModulusBits = 16384
)

type cborDecoder struct {
	items int
}

// decodeCBORPrefix decodes a single definite-length RFC 8949 CBOR data item
// from the start of data and returns the decoded value along with any
// remaining bytes.
func decodeCBORPrefix(data []byte) (val any, rest []byte, err error) {
	d := &cborDecoder{}
	return d.decodeValue(data, 0)
}

// decodeCBOR decodes a single definite-length RFC 8949 CBOR data item and
// rejects trailing bytes.
func decodeCBOR(data []byte) (any, error) {
	val, rest, err := decodeCBORPrefix(data)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("%w: unexpected trailing bytes", ErrMalformedCBOR)
	}
	return val, nil
}

func decodeCBORArg(ai byte, data []byte) (uint64, []byte, error) {
	switch {
	case ai < 24:
		return uint64(ai), data, nil
	case ai == 24:
		if len(data) < 1 {
			return 0, nil, fmt.Errorf("%w: truncated 1-byte argument", ErrMalformedCBOR)
		}
		return uint64(data[0]), data[1:], nil
	case ai == 25:
		if len(data) < 2 {
			return 0, nil, fmt.Errorf("%w: truncated 2-byte argument", ErrMalformedCBOR)
		}
		return uint64(binary.BigEndian.Uint16(data[:2])), data[2:], nil
	case ai == 26:
		if len(data) < 4 {
			return 0, nil, fmt.Errorf("%w: truncated 4-byte argument", ErrMalformedCBOR)
		}
		return uint64(binary.BigEndian.Uint32(data[:4])), data[4:], nil
	case ai == 27:
		if len(data) < 8 {
			return 0, nil, fmt.Errorf("%w: truncated 8-byte argument", ErrMalformedCBOR)
		}
		return binary.BigEndian.Uint64(data[:8]), data[8:], nil
	default:
		return 0, nil, fmt.Errorf("%w: unsupported additional info %d", ErrMalformedCBOR, ai)
	}
}

func (d *cborDecoder) decodeValue(data []byte, depth int) (any, []byte, error) {
	if len(data) == 0 {
		return nil, nil, fmt.Errorf("%w: unexpected EOF", ErrMalformedCBOR)
	}
	d.items++
	if d.items > maxCBORTotalItems {
		return nil, nil, fmt.Errorf("%w: item limit exceeded", ErrMalformedCBOR)
	}

	initial := data[0]
	major := initial >> 5
	ai := initial & 0x1f
	rest := data[1:]

	switch major {
	case 0: // unsigned integer
		arg, rem, err := decodeCBORArg(ai, rest)
		if err != nil {
			return nil, nil, err
		}
		return arg, rem, nil

	case 1: // negative integer (-1 - arg)
		arg, rem, err := decodeCBORArg(ai, rest)
		if err != nil {
			return nil, nil, err
		}
		if arg > math.MaxInt64 {
			return nil, nil, fmt.Errorf("%w: negative integer out of int64 range", ErrMalformedCBOR)
		}
		return int64(^arg), rem, nil

	case 2: // byte string
		n, rem, err := decodeCBORArg(ai, rest)
		if err != nil {
			return nil, nil, err
		}
		if n > uint64(len(rem)) {
			return nil, nil, fmt.Errorf("%w: truncated byte string", ErrMalformedCBOR)
		}
		out := make([]byte, int(n))
		copy(out, rem[:n])
		return out, rem[n:], nil

	case 3: // UTF-8 text string
		n, rem, err := decodeCBORArg(ai, rest)
		if err != nil {
			return nil, nil, err
		}
		if n > uint64(len(rem)) {
			return nil, nil, fmt.Errorf("%w: truncated text string", ErrMalformedCBOR)
		}
		if !utf8.Valid(rem[:n]) {
			return nil, nil, fmt.Errorf("%w: invalid UTF-8 text string", ErrMalformedCBOR)
		}
		return string(rem[:n]), rem[n:], nil

	case 4: // array
		if depth >= maxCBORDepth {
			return nil, nil, fmt.Errorf("%w: maximum nesting depth exceeded", ErrMalformedCBOR)
		}
		n, rem, err := decodeCBORArg(ai, rest)
		if err != nil {
			return nil, nil, err
		}
		if n > maxCBORElements || n > uint64(len(rem)) {
			return nil, nil, fmt.Errorf("%w: invalid array length", ErrMalformedCBOR)
		}
		arr := make([]any, 0, int(n))
		for i := uint64(0); i < n; i++ {
			elem, next, err := d.decodeValue(rem, depth+1)
			if err != nil {
				return nil, nil, err
			}
			arr = append(arr, elem)
			rem = next
		}
		return arr, rem, nil

	case 5: // map
		if depth >= maxCBORDepth {
			return nil, nil, fmt.Errorf("%w: maximum nesting depth exceeded", ErrMalformedCBOR)
		}
		n, rem, err := decodeCBORArg(ai, rest)
		if err != nil {
			return nil, nil, err
		}
		if n > maxCBORElements || n > uint64(len(rem))/2 {
			return nil, nil, fmt.Errorf("%w: invalid map length", ErrMalformedCBOR)
		}
		m := make(map[any]any, int(n))
		for i := uint64(0); i < n; i++ {
			k, next, err := d.decodeValue(rem, depth+1)
			if err != nil {
				return nil, nil, err
			}
			switch k.(type) {
			case uint64, int64, string, bool, nil:
			default:
				return nil, nil, fmt.Errorf("%w: unsupported map key type", ErrMalformedCBOR)
			}
			if _, dup := m[k]; dup {
				return nil, nil, fmt.Errorf("%w: duplicate map key", ErrMalformedCBOR)
			}
			v, after, err := d.decodeValue(next, depth+1)
			if err != nil {
				return nil, nil, err
			}
			m[k] = v
			rem = after
		}
		return m, rem, nil

	case 7: // simple values (bool and null)
		switch ai {
		case 20:
			return false, rest, nil
		case 21:
			return true, rest, nil
		case 22:
			return nil, rest, nil
		default:
			return nil, nil, fmt.Errorf("%w: unsupported simple value %d", ErrMalformedCBOR, ai)
		}

	default:
		return nil, nil, fmt.Errorf("%w: unsupported major type %d", ErrMalformedCBOR, major)
	}
}

// ParseCOSEPublicKey parses a CBOR-encoded COSE_Key (ES256, RS256, or EdDSA)
// and returns its COSE algorithm identifier and PKIX (SPKI) DER public key.
func ParseCOSEPublicKey(data []byte) (alg int64, der []byte, err error) {
	val, err := decodeCBOR(data)
	if err != nil {
		return 0, nil, err
	}
	return parseCOSEKeyMap(val)
}

func parseCOSEKeyMap(val any) (int64, []byte, error) {
	m, ok := val.(map[any]any)
	if !ok {
		return 0, nil, fmt.Errorf("%w: COSE key must be a map", ErrMalformedCBOR)
	}

	kty, ok := coseLookupInt(m, 1)
	if !ok {
		return 0, nil, fmt.Errorf("%w: missing or invalid COSE kty", ErrMalformedCBOR)
	}
	alg, ok := coseLookupInt(m, 3)
	if !ok {
		return 0, nil, fmt.Errorf("%w: missing or invalid COSE alg", ErrMalformedCBOR)
	}

	switch alg {
	case AlgES256:
		if kty != coseKtyEC2 {
			return 0, nil, ErrUnsupportedAlgorithm
		}
		crv, ok := coseLookupInt(m, -1)
		if !ok {
			return 0, nil, fmt.Errorf("%w: missing or invalid EC2 crv", ErrMalformedCBOR)
		}
		if crv != coseCrvP256 {
			return 0, nil, ErrUnsupportedAlgorithm
		}
		xBytes, ok := coseLookupBytes(m, -2)
		if !ok || len(xBytes) != 32 {
			return 0, nil, fmt.Errorf("%w: invalid EC2 x coordinate", ErrMalformedCBOR)
		}
		yBytes, ok := coseLookupBytes(m, -3)
		if !ok || len(yBytes) != 32 {
			return 0, nil, fmt.Errorf("%w: invalid EC2 y coordinate", ErrMalformedCBOR)
		}

		var uncompressed [65]byte
		uncompressed[0] = 0x04
		copy(uncompressed[1:33], xBytes)
		copy(uncompressed[33:65], yBytes)
		if _, err := ecdh.P256().NewPublicKey(uncompressed[:]); err != nil {
			return 0, nil, fmt.Errorf("%w: EC2 point is not on P-256", ErrMalformedCBOR)
		}

		pub := &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}
		der, err := x509.MarshalPKIXPublicKey(pub)
		if err != nil {
			return 0, nil, fmt.Errorf("%w: marshal EC2 key: %v", ErrMalformedCBOR, err)
		}
		return AlgES256, der, nil

	case AlgRS256:
		if kty != coseKtyRSA {
			return 0, nil, ErrUnsupportedAlgorithm
		}
		nBytes, ok := coseLookupBytes(m, -1)
		if !ok || len(nBytes) == 0 {
			return 0, nil, fmt.Errorf("%w: invalid RSA modulus", ErrMalformedCBOR)
		}
		eBytes, ok := coseLookupBytes(m, -2)
		if !ok || len(eBytes) == 0 {
			return 0, nil, fmt.Errorf("%w: invalid RSA exponent", ErrMalformedCBOR)
		}
		n := new(big.Int).SetBytes(nBytes)
		if n.Sign() <= 0 || n.BitLen() < minRSAModulusBits || n.BitLen() > maxRSAModulusBits {
			return 0, nil, fmt.Errorf("%w: RSA modulus length out of range", ErrMalformedCBOR)
		}
		e := new(big.Int).SetBytes(eBytes)
		if e.Sign() <= 0 || !e.IsInt64() || e.Int64() < 3 || e.Int64() > math.MaxInt32 {
			return 0, nil, fmt.Errorf("%w: RSA exponent out of range", ErrMalformedCBOR)
		}
		pub := &rsa.PublicKey{
			N: n,
			E: int(e.Int64()),
		}
		der, err := x509.MarshalPKIXPublicKey(pub)
		if err != nil {
			return 0, nil, fmt.Errorf("%w: marshal RSA key: %v", ErrMalformedCBOR, err)
		}
		return AlgRS256, der, nil

	case AlgEdDSA:
		if kty != coseKtyOKP {
			return 0, nil, ErrUnsupportedAlgorithm
		}
		crv, ok := coseLookupInt(m, -1)
		if !ok {
			return 0, nil, fmt.Errorf("%w: missing or invalid OKP crv", ErrMalformedCBOR)
		}
		if crv != coseCrvEd25519 {
			return 0, nil, ErrUnsupportedAlgorithm
		}
		xBytes, ok := coseLookupBytes(m, -2)
		if !ok || len(xBytes) != ed25519.PublicKeySize {
			return 0, nil, fmt.Errorf("%w: invalid Ed25519 public key", ErrMalformedCBOR)
		}
		der, err := x509.MarshalPKIXPublicKey(ed25519.PublicKey(xBytes))
		if err != nil {
			return 0, nil, fmt.Errorf("%w: marshal Ed25519 key: %v", ErrMalformedCBOR, err)
		}
		return AlgEdDSA, der, nil

	default:
		return 0, nil, ErrUnsupportedAlgorithm
	}
}

func coseLookup(m map[any]any, key int64) (any, bool) {
	if key >= 0 {
		v, ok := m[uint64(key)]
		return v, ok
	}
	v, ok := m[key]
	return v, ok
}

func coseLookupInt(m map[any]any, key int64) (int64, bool) {
	v, ok := coseLookup(m, key)
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case uint64:
		if n > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	case int64:
		return n, true
	default:
		return 0, false
	}
}

func coseLookupBytes(m map[any]any, key int64) ([]byte, bool) {
	v, ok := coseLookup(m, key)
	if !ok {
		return nil, false
	}
	b, ok := v.([]byte)
	return b, ok
}
