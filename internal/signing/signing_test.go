package signing

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	pkcs12 "software.sslmate.com/src/go-pkcs12"
)

// selfSigned mimics what Apple returns: a certificate for our CSR public key.
func selfSigned(t *testing.T, key *rsa.PrivateKey) []byte {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: "iPhone Distribution: Test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func TestCSRAndP12Roundtrip(t *testing.T) {
	key, err := GenerateRSAKey()
	if err != nil {
		t.Fatal(err)
	}
	if key.N.BitLen() != 2048 {
		t.Fatalf("bits = %d", key.N.BitLen())
	}
	parsed, err := ParseRSAPrivateKeyPEM(EncodeRSAPrivateKeyPEM(key))
	if err != nil || parsed.D.Cmp(key.D) != 0 {
		t.Fatalf("private key PEM roundtrip: %v", err)
	}
	csrPEM, err := CreateCSR(key, "zeromac Test", "")
	if err != nil {
		t.Fatal(err)
	}
	csr, err := ParseCSR(csrPEM)
	if err != nil {
		t.Fatal(err)
	}
	if csr.Subject.CommonName != "zeromac Test" {
		t.Fatalf("CN = %q", csr.Subject.CommonName)
	}

	der := selfSigned(t, key)
	p12, err := EncodeP12(key, der, "s3cret-pw")
	if err != nil {
		t.Fatal(err)
	}
	gk, gc, err := DecodeP12(p12, "s3cret-pw")
	if err != nil {
		t.Fatal(err)
	}
	if gk.D.Cmp(key.D) != 0 || string(gc.Raw) != string(der) {
		t.Fatal("p12 roundtrip mismatch")
	}
	if _, _, err := DecodeP12(p12, "wrong"); err == nil {
		t.Fatal("wrong password accepted")
	}

	other, _ := GenerateRSAKey()
	if _, err := EncodeP12(other, der, "pw"); err == nil {
		t.Fatal("mismatched key accepted")
	}

	// Cross-check with OpenSSL when available: it must read the legacy p12.
	if ossl, err := exec.LookPath("openssl"); err == nil {
		dir := t.TempDir()
		p := filepath.Join(dir, "dist.p12")
		if err := os.WriteFile(p, p12, 0o600); err != nil {
			t.Fatal(err)
		}
		args := []string{"pkcs12", "-in", p, "-passin", "pass:s3cret-pw", "-nokeys", "-legacy"}
		out, err := exec.Command(ossl, args...).CombinedOutput()
		if err != nil {
			// OpenSSL builds without legacy provider: retry without -legacy.
			out, err = exec.Command(ossl, args[:len(args)-1]...).CombinedOutput()
		}
		if err != nil {
			t.Fatalf("openssl could not read p12: %v\n%s", err, out)
		}
		if !contains(string(out), "BEGIN CERTIFICATE") {
			t.Fatalf("openssl output missing certificate:\n%s", out)
		}
		kout, err := exec.Command(ossl, "pkcs12", "-in", p, "-passin", "pass:s3cret-pw", "-nocerts", "-nodes", "-legacy").CombinedOutput()
		if err != nil {
			kout, err = exec.Command(ossl, "pkcs12", "-in", p, "-passin", "pass:s3cret-pw", "-nocerts", "-nodes").CombinedOutput()
		}
		if err != nil || !contains(string(kout), "PRIVATE KEY") {
			t.Fatalf("openssl could not extract private key: %v\n%s", err, kout)
		}
	}
	_ = pkcs12.LegacyRC2
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

func TestRandomPassword(t *testing.T) {
	a, err := RandomPassword(24)
	if err != nil || len(a) != 24 {
		t.Fatalf("pw %q %v", a, err)
	}
	b, _ := RandomPassword(24)
	if a == b {
		t.Fatal("passwords not random")
	}
}
