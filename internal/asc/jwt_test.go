package asc

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
	"time"
)

func testKey(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return k, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func TestParseP8PKCS8(t *testing.T) {
	k, p := testKey(t)
	got, err := ParseP8(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.D.Cmp(k.D) != 0 {
		t.Fatal("parsed key differs")
	}
}

func TestParseP8RejectsGarbage(t *testing.T) {
	if _, err := ParseP8([]byte("not a key")); err == nil {
		t.Fatal("expected error")
	}
	k, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	if _, err := ParseP8(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err == nil {
		t.Fatal("expected curve error for P-384")
	}
}

func TestJWTES256RawSignatureFormat(t *testing.T) {
	k, p := testKey(t)
	key, err := ParseP8(p)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tok, err := SignJWT(key, "KEY1234567", "issuer-uuid", now, TokenLifetime)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("parts = %d", len(parts))
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	if len(sig) != 64 {
		t.Fatalf("signature length %d, want 64 (R||S)", len(sig))
	}
	if sig[0] == 0x30 {
		t.Log("first byte 0x30 can occur randomly in R; length check is authoritative")
	}
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	var hdr map[string]string
	_ = json.Unmarshal(hb, &hdr)
	if hdr["alg"] != "ES256" || hdr["kid"] != "KEY1234567" || hdr["typ"] != "JWT" {
		t.Fatalf("header = %v", hdr)
	}
	claims, err := VerifyJWT(&k.PublicKey, tok, now)
	if err != nil {
		t.Fatal(err)
	}
	if claims["aud"] != "appstoreconnect-v1" || claims["iss"] != "issuer-uuid" {
		t.Fatalf("claims = %v", claims)
	}
	if claims["exp"].(float64)-claims["iat"].(float64) > 1200 {
		t.Fatal("lifetime exceeds 20 minutes")
	}
}

func TestJWTTamperAndExpiry(t *testing.T) {
	k, _ := testKey(t)
	now := time.Now()
	tok, _ := SignJWT(k, "K", "I", now, 5*time.Minute)
	parts := strings.Split(tok, ".")
	bad := parts[0] + "." + parts[1] + "." + strings.Repeat("A", len(parts[2]))
	if _, err := VerifyJWT(&k.PublicKey, bad, now); err == nil {
		t.Fatal("tampered signature accepted")
	}
	if _, err := VerifyJWT(&k.PublicKey, tok, now.Add(6*time.Minute)); err == nil {
		t.Fatal("expired token accepted")
	}
	if _, err := SignJWT(k, "K", "I", now, 21*time.Minute); err == nil {
		t.Fatal("lifetime > 20m accepted")
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if _, err := VerifyJWT(&other.PublicKey, tok, now); err == nil {
		t.Fatal("wrong key accepted")
	}
}
