// Package asc implements a minimal App Store Connect REST API v1 client,
// including native ES256 JWT signing for API keys (.p8).
package asc

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Audience is the required "aud" claim for App Store Connect API tokens.
const Audience = "appstoreconnect-v1"

// MaxTokenLifetime is Apple's maximum accepted token lifetime (20 minutes).
const MaxTokenLifetime = 20 * time.Minute

// TokenLifetime is the lifetime zeromac uses for generated tokens.
const TokenLifetime = 19 * time.Minute

// ParseP8 parses an App Store Connect API private key (.p8), which Apple
// issues as a PKCS#8 PEM-encoded ECDSA P-256 key. SEC1 EC keys are accepted too.
func ParseP8(data []byte) (*ecdsa.PrivateKey, error) {
	// Tolerate a UTF-8 BOM and CRLF line endings (common when a key is saved on Windows).
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block found in key file (expected a PKCS#8 .p8 key)")
	}
	var key *ecdsa.PrivateKey
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		ec, ok := k.(*ecdsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("key is %T, expected an ECDSA private key", k)
		}
		key = ec
	} else if k, err2 := x509.ParseECPrivateKey(block.Bytes); err2 == nil {
		key = k
	} else {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	if key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("key uses curve %s, App Store Connect requires P-256", key.Curve.Params().Name)
	}
	return key, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// SignJWT creates an ES256 JWT for the App Store Connect API.
// The signature is the raw 64-byte R||S (IEEE P1363) encoding required by JWS.
func SignJWT(key *ecdsa.PrivateKey, keyID, issuerID string, now time.Time, lifetime time.Duration) (string, error) {
	if keyID == "" || issuerID == "" {
		return "", errors.New("key id and issuer id are required to sign an App Store Connect token")
	}
	if lifetime <= 0 || lifetime > MaxTokenLifetime {
		return "", fmt.Errorf("token lifetime %s must be > 0 and <= %s", lifetime, MaxTokenLifetime)
	}
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": keyID, "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{
		"iss": issuerID,
		"iat": now.Unix(),
		"exp": now.Add(lifetime).Unix(),
		"aud": Audience,
	})
	signingInput := b64(header) + "." + b64(claims)
	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signingInput + "." + b64(sig), nil
}

// VerifyJWT checks the ES256 signature and standard claims of a token and
// returns the decoded claims. Used by tests and "signing setup --dry-run".
func VerifyJWT(pub *ecdsa.PublicKey, token string, now time.Time) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("token must have 3 parts")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("decode signature: %w", err)
	}
	if len(sig) != 64 {
		return nil, fmt.Errorf("ES256 signature must be 64 bytes (R||S), got %d", len(sig))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(pub, digest[:], r, s) {
		return nil, errors.New("invalid ES256 signature")
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	var hdr map[string]string
	if err := json.Unmarshal(hb, &hdr); err != nil {
		return nil, err
	}
	if hdr["alg"] != "ES256" {
		return nil, fmt.Errorf("unexpected alg %q", hdr["alg"])
	}
	cb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims map[string]any
	if err := json.Unmarshal(cb, &claims); err != nil {
		return nil, err
	}
	if claims["aud"] != Audience {
		return nil, fmt.Errorf("unexpected aud %v", claims["aud"])
	}
	exp, _ := claims["exp"].(float64)
	iat, _ := claims["iat"].(float64)
	if exp-iat > MaxTokenLifetime.Seconds() {
		return nil, errors.New("token lifetime exceeds 20 minutes")
	}
	if now.Unix() >= int64(exp) {
		return nil, errors.New("token expired")
	}
	return claims, nil
}
