// Package signing generates RSA keys, CSRs and PKCS#12 bundles natively in Go.
package signing

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"

	pkcs12 "software.sslmate.com/src/go-pkcs12"
)

// GenerateRSAKey creates a 2048-bit RSA private key (Apple requires RSA 2048 for CSRs).
func GenerateRSAKey() (*rsa.PrivateKey, error) {
	return rsa.GenerateKey(rand.Reader, 2048)
}

// EncodeRSAPrivateKeyPEM encodes a key as PKCS#1 PEM ("RSA PRIVATE KEY").
func EncodeRSAPrivateKeyPEM(key *rsa.PrivateKey) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
}

// ParseRSAPrivateKeyPEM parses PKCS#1 or PKCS#8 PEM RSA keys.
func ParseRSAPrivateKeyPEM(data []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block in private key")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("key is %T, not RSA", k)
	}
	return rk, nil
}

// CreateCSR creates a PEM-encoded PKCS#10 certificate signing request.
func CreateCSR(key *rsa.PrivateKey, commonName, email string) ([]byte, error) {
	tmpl := &x509.CertificateRequest{
		Subject:            pkix.Name{CommonName: commonName, Country: []string{"US"}},
		SignatureAlgorithm: x509.SHA256WithRSA,
	}
	if email != "" {
		tmpl.EmailAddresses = []string{email}
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), nil
}

// ParseCSR parses and verifies a PEM CSR.
func ParseCSR(data []byte) (*x509.CertificateRequest, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return nil, errors.New("no CERTIFICATE REQUEST PEM block")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, err
	}
	return csr, csr.CheckSignature()
}

// EncodeP12 bundles an RSA private key and its certificate into a
// password-protected PKCS#12 file using legacy algorithms (SHA-1 MAC,
// 3DES/RC2) that macOS "security import" accepts.
func EncodeP12(key *rsa.PrivateKey, certDER []byte, password string) ([]byte, error) {
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, fmt.Errorf("parse certificate DER: %w", err)
	}
	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("certificate public key is %T, expected RSA", cert.PublicKey)
	}
	if pub.N.Cmp(key.N) != 0 {
		return nil, errors.New("certificate does not match the generated private key")
	}
	if password == "" {
		return nil, errors.New("p12 password must not be empty")
	}
	return pkcs12.LegacyRC2.Encode(key, cert, nil, password)
}

// DecodeP12 opens a PKCS#12 bundle.
func DecodeP12(pfx []byte, password string) (*rsa.PrivateKey, *x509.Certificate, error) {
	k, cert, err := pkcs12.Decode(pfx, password)
	if err != nil {
		return nil, nil, err
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, nil, fmt.Errorf("p12 key is %T, not RSA", k)
	}
	return rk, cert, nil
}

const pwAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// RandomPassword returns a random alphanumeric password of length n.
func RandomPassword(n int) (string, error) {
	out := make([]byte, n)
	max := big.NewInt(int64(len(pwAlphabet)))
	for i := range out {
		x, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = pwAlphabet[x.Int64()]
	}
	return string(out), nil
}
