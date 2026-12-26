package cli

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mrgon134/zeromac/internal/signing"
	"golang.org/x/crypto/nacl/box"
)

// mockASC emulates the App Store Connect API endpoints zeromac uses.
type mockASC struct {
	mu             sync.Mutex
	authSeen       []string
	csrPEM         string
	certDER        []byte
	bundleExists   bool
	profileBody    map[string]any
	builds         []map[string]any
	buildCalls     int
	profileBytes   []byte
	createdBundle  bool
	capabilities   []string
	capPosts       []map[string]any
	capListCalls   int
	capEnableCalls int
	requestOrder   []string
}

func (m *mockASC) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") || strings.Count(auth, ".") != 2 {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"errors":[{"title":"NOT_AUTHORIZED","detail":"missing token"}]}`)
			return
		}
		m.authSeen = append(m.authSeen, auth)
		m.requestOrder = append(m.requestOrder, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/certificates":
			var body struct {
				Data struct {
					Type       string `json:"type"`
					Attributes struct {
						CertificateType string `json:"certificateType"`
						CSRContent      string `json:"csrContent"`
					} `json:"attributes"`
				} `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Data.Attributes.CertificateType != "IOS_DISTRIBUTION" || body.Data.Type != "certificates" {
				t.Errorf("unexpected certificate request: %+v", body)
			}
			csr, err := signing.ParseCSR([]byte(body.Data.Attributes.CSRContent))
			if err != nil {
				w.WriteHeader(409)
				fmt.Fprintf(w, `{"errors":[{"title":"bad csr","detail":%q}]}`, err.Error())
				return
			}
			m.csrPEM = body.Data.Attributes.CSRContent
			ca, _ := rsa.GenerateKey(rand.Reader, 2048)
			tmpl := &x509.Certificate{SerialNumber: big.NewInt(777), Subject: pkix.Name{CommonName: "iPhone Distribution: Mock"}, NotBefore: time.Now(), NotAfter: time.Now().Add(365 * 24 * time.Hour)}
			der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, csr.PublicKey, ca)
			m.certDER = der
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"type": "certificates", "id": "CERT1", "attributes": map[string]any{
				"certificateType": "IOS_DISTRIBUTION", "serialNumber": "309", "expirationDate": "2027-12-25T00:00:00.000Z",
				"certificateContent": base64.StdEncoding.EncodeToString(der),
			}}})
		case r.Method == "GET" && r.URL.Path == "/v1/bundleIds":
			data := []any{}
			if m.bundleExists {
				// Include a prefix sibling to verify exact matching.
				data = append(data, map[string]any{"type": "bundleIds", "id": "OTHER", "attributes": map[string]any{"identifier": "com.example.demo.extra"}})
				data = append(data, map[string]any{"type": "bundleIds", "id": "BID1", "attributes": map[string]any{"identifier": "com.example.demo", "name": "Demo"}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case r.Method == "POST" && r.URL.Path == "/v1/bundleIds":
			m.createdBundle = true
			m.bundleExists = true
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"type": "bundleIds", "id": "BID1", "attributes": map[string]any{"identifier": "com.example.demo"}}})
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/bundleIds/") && strings.HasSuffix(r.URL.Path, "/bundleIdCapabilities"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/bundleIds/"), "/bundleIdCapabilities")
			if id != "BID1" {
				t.Errorf("capabilities list bundle id = %q", id)
			}
			m.capListCalls++
			data := []any{}
			for i, capType := range m.capabilities {
				data = append(data, map[string]any{"type": "bundleIdCapabilities", "id": fmt.Sprintf("CAP%d", i+1), "attributes": map[string]any{"capabilityType": capType}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case r.Method == "POST" && r.URL.Path == "/v1/bundleIdCapabilities":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.capPosts = append(m.capPosts, body)
			m.capEnableCalls++
			data, _ := body["data"].(map[string]any)
			attrs, _ := data["attributes"].(map[string]any)
			capType, _ := attrs["capabilityType"].(string)
			if capType == "" {
				t.Errorf("capability POST missing capabilityType: %v", body)
			}
			rels, _ := data["relationships"].(map[string]any)
			bundleRel, _ := rels["bundleId"].(map[string]any)
			bundleData, _ := bundleRel["data"].(map[string]any)
			if bundleData["id"] != "BID1" {
				t.Errorf("capability POST bundleId = %v", bundleData)
			}
			if capType == "ICLOUD" {
				settings, _ := attrs["settings"].([]any)
				if len(settings) == 0 {
					t.Errorf("ICLOUD capability POST missing settings: %v", attrs)
				} else {
					s0, _ := settings[0].(map[string]any)
					if s0["key"] != "ICLOUD_VERSION" {
						t.Errorf("ICLOUD setting key = %v", s0["key"])
					}
				}
			}
			already := false
			for _, existing := range m.capabilities {
				if existing == capType {
					already = true
					break
				}
			}
			if already {
				w.WriteHeader(409)
				fmt.Fprint(w, `{"errors":[{"title":"conflict","detail":"capability already enabled"}]}`)
				return
			}
			m.capabilities = append(m.capabilities, capType)
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"type": "bundleIdCapabilities", "id": "NEWCAP", "attributes": map[string]any{"capabilityType": capType}}})
		case r.Method == "POST" && r.URL.Path == "/v1/profiles":
			_ = json.NewDecoder(r.Body).Decode(&m.profileBody)
			m.profileBytes = []byte("mock-mobileprovision-cms-bytes")
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"type": "profiles", "id": "PROF1", "attributes": map[string]any{
				"name": "zeromac profile", "uuid": "11111111-2222-3333-4444-555555555555", "profileType": "IOS_APP_STORE", "profileState": "ACTIVE",
				"profileContent": base64.StdEncoding.EncodeToString(m.profileBytes),
			}}})
		case r.Method == "GET" && r.URL.Path == "/v1/apps":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"type": "apps", "id": "APP123", "attributes": map[string]any{"bundleId": "com.example.demo", "name": "Demo"}}}})
		case r.Method == "GET" && r.URL.Path == "/v1/builds":
			if r.URL.Query().Get("filter[app]") != "APP123" {
				t.Errorf("builds filter[app] = %q", r.URL.Query().Get("filter[app]"))
			}
			m.buildCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{"data": m.builds})
		default:
			w.WriteHeader(404)
			fmt.Fprintf(w, `{"errors":[{"title":"not found","detail":%q}]}`, r.Method+" "+r.URL.Path)
		}
	})
}

// mockGH emulates GitHub REST endpoints used by zeromac.
type mockGH struct {
	mu          sync.Mutex
	pub         *[32]byte
	priv        *[32]byte
	secrets     map[string]string
	dispatches  []map[string]any
	conclusion  string
	pollCount   int
	returnRunID bool
	logs        string
	runCreated  time.Time
}

func newMockGH(conclusion string) *mockGH {
	pub, priv, _ := box.GenerateKey(rand.Reader)
	return &mockGH{pub: pub, priv: priv, secrets: map[string]string{}, conclusion: conclusion, returnRunID: true}
}

func zipLogs(content string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("ios/3_Build.txt")
	_, _ = io.WriteString(f, content)
	_ = zw.Close()
	return buf.Bytes()
}

func (m *mockGH) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"message":"Bad credentials"}`)
			return
		}
		p := r.URL.Path
		switch {
		case r.Method == "GET" && p == "/repos/acme/demo":
			fmt.Fprint(w, `{"full_name":"acme/demo","default_branch":"main"}`)
		case r.Method == "GET" && p == "/repos/acme/demo/actions/secrets/public-key":
			_ = json.NewEncoder(w).Encode(map[string]string{"key_id": "kid-1", "key": base64.StdEncoding.EncodeToString(m.pub[:])})
		case r.Method == "PUT" && strings.HasPrefix(p, "/repos/acme/demo/actions/secrets/"):
			name := strings.TrimPrefix(p, "/repos/acme/demo/actions/secrets/")
			var body struct {
				Encrypted string `json:"encrypted_value"`
				KeyID     string `json:"key_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.KeyID != "kid-1" {
				t.Errorf("key_id = %q", body.KeyID)
			}
			ct, err := base64.StdEncoding.DecodeString(body.Encrypted)
			if err != nil {
				t.Errorf("encrypted_value not base64: %v", err)
			}
			plain, ok := box.OpenAnonymous(nil, ct, m.pub, m.priv)
			if !ok {
				t.Errorf("sealed box for %s did not open", name)
			}
			m.secrets[name] = string(plain)
			w.WriteHeader(201)
		case r.Method == "GET" && p == "/repos/acme/demo/actions/secrets":
			var list []map[string]string
			for n := range m.secrets {
				list = append(list, map[string]string{"name": n})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"total_count": len(list), "secrets": list})
		case r.Method == "POST" && p == "/repos/acme/demo/actions/workflows/zeromac-ios.yml/dispatches":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.dispatches = append(m.dispatches, body)
			m.runCreated = time.Now()
			m.pollCount = 0
			if m.returnRunID && body["return_run_details"] == true {
				_ = json.NewEncoder(w).Encode(map[string]any{"workflow_run_id": 4242, "html_url": "https://github.com/acme/demo/actions/runs/4242"})
				return
			}
			w.WriteHeader(204)
		case r.Method == "GET" && p == "/repos/acme/demo/actions/workflows/zeromac-ios.yml/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"workflow_runs": []map[string]any{m.runJSON("completed")}})
		case r.Method == "GET" && p == "/repos/acme/demo/actions/runs/4242":
			m.pollCount++
			status := "in_progress"
			if m.pollCount >= 2 {
				status = "completed"
			}
			_ = json.NewEncoder(w).Encode(m.runJSON(status))
		case r.Method == "GET" && p == "/repos/acme/demo/actions/runs/4242/logs":
			http.Redirect(w, r, "http://"+r.Host+"/signed-logs.zip", http.StatusFound)
		case r.Method == "GET" && p == "/signed-logs.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipLogs(m.logs))
		default:
			w.WriteHeader(404)
			fmt.Fprintf(w, `{"message":"Not Found: %s %s"}`, r.Method, p)
		}
	})
	return mux
}

func (m *mockGH) runJSON(status string) map[string]any {
	concl := ""
	if status == "completed" {
		concl = m.conclusion
	}
	created := m.runCreated
	if created.IsZero() {
		created = time.Now()
	}
	return map[string]any{
		"id": 4242, "name": "zeromac iOS", "status": status, "conclusion": concl, "event": "workflow_dispatch",
		"head_branch": "main", "html_url": "https://github.com/acme/demo/actions/runs/4242",
		"created_at": created.UTC().Format(time.RFC3339),
	}
}

func writeP8(t *testing.T, dir string) string {
	t.Helper()
	// generated by openssl-compatible PKCS#8 via Go
	key := mustECKey(t)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	p := dir + "/AuthKey_TEST.p8"
	if err := writeFile(p, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err != nil {
		t.Fatal(err)
	}
	return p
}
