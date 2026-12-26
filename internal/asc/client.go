package asc

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// DefaultBaseURL is the production App Store Connect API endpoint.
const DefaultBaseURL = "https://api.appstoreconnect.apple.com"

// BaseURL returns the API base URL, overridable via ZEROMAC_ASC_BASE_URL (tests).
func BaseURL() string {
	if v := strings.TrimRight(os.Getenv("ZEROMAC_ASC_BASE_URL"), "/"); v != "" {
		return v
	}
	return DefaultBaseURL
}

// Client talks to the App Store Connect API with a freshly signed JWT per request.
type Client struct {
	BaseURL  string
	KeyID    string
	IssuerID string
	Key      *ecdsa.PrivateKey
	HTTP     *http.Client
	Now      func() time.Time
}

// NewClient builds a client. baseURL may be empty to use BaseURL().
func NewClient(baseURL, keyID, issuerID string, key *ecdsa.PrivateKey) *Client {
	if baseURL == "" {
		baseURL = BaseURL()
	}
	return &Client{
		BaseURL:  strings.TrimRight(baseURL, "/"),
		KeyID:    keyID,
		IssuerID: issuerID,
		Key:      key,
		HTTP:     &http.Client{Timeout: 60 * time.Second},
		Now:      time.Now,
	}
}

// APIError is a non-2xx App Store Connect response.
type APIError struct {
	Status int
	Method string
	Path   string
	Detail string
}

// Hint returns actionable guidance for common App Store Connect failures.
func (e *APIError) Hint() string {
	switch e.Status {
	case 401:
		return "authentication failed: check ASC_KEY_ID, ASC_ISSUER_ID and that the .p8 file belongs to that key ID; also check the system clock"
	case 403:
		return "the API key is not allowed to do this: use a key with the Admin role (App Store Connect > Users and Access > Integrations)"
	case 409:
		if strings.Contains(e.Path, "/certificates") {
			return "Apple limits distribution certificates per team: open https://developer.apple.com/account/resources/certificates/list, revoke an unused distribution certificate, then rerun (zeromac never revokes certificates automatically)"
		}
		return "conflict: the resource may already exist or violate an Apple limit"
	}
	return ""
}

func (e *APIError) Error() string {
	msg := ""
	if e.Detail != "" {
		msg = fmt.Sprintf("App Store Connect API %s %s: HTTP %d: %s", e.Method, e.Path, e.Status, e.Detail)
	} else {
		msg = fmt.Sprintf("App Store Connect API %s %s: HTTP %d", e.Method, e.Path, e.Status)
	}
	if h := e.Hint(); h != "" {
		msg += "\nhint: " + h
	}
	return msg
}

type errorDoc struct {
	Errors []struct {
		Status string `json:"status"`
		Code   string `json:"code"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
	} `json:"errors"`
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	tok, err := SignJWT(c.Key, c.KeyID, c.IssuerID, c.Now(), TokenLifetime)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		ae := &APIError{Status: resp.StatusCode, Method: method, Path: path}
		var ed errorDoc
		if json.Unmarshal(data, &ed) == nil && len(ed.Errors) > 0 {
			var parts []string
			for _, e := range ed.Errors {
				parts = append(parts, strings.TrimSpace(e.Title+": "+e.Detail+" ("+e.Code+")"))
			}
			ae.Detail = strings.Join(parts, "; ")
		} else if len(data) > 0 {
			ae.Detail = strings.TrimSpace(string(data[:min(len(data), 300)]))
		}
		return ae
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode %s %s response: %w", method, path, err)
		}
	}
	return nil
}

// Resource is a generic JSON:API resource.
type Resource struct {
	Type       string          `json:"type"`
	ID         string          `json:"id"`
	Attributes json.RawMessage `json:"attributes"`
}

type singleDoc struct {
	Data Resource `json:"data"`
}

type listDoc struct {
	Data []Resource `json:"data"`
}

// Certificate is the subset of certificate attributes zeromac uses.
type Certificate struct {
	ID                 string
	Name               string `json:"name"`
	CertificateType    string `json:"certificateType"`
	SerialNumber       string `json:"serialNumber"`
	ExpirationDate     string `json:"expirationDate"`
	CertificateContent string `json:"certificateContent"`
}

// CreateDistributionCertificate submits a PEM CSR and returns the issued
// IOS_DISTRIBUTION certificate (CertificateContent is base64-encoded DER).
func (c *Client) CreateDistributionCertificate(ctx context.Context, csrPEM []byte) (*Certificate, error) {
	body := map[string]any{"data": map[string]any{
		"type": "certificates",
		"attributes": map[string]any{
			"certificateType": "IOS_DISTRIBUTION",
			"csrContent":      string(csrPEM),
		},
	}}
	var doc singleDoc
	if err := c.do(ctx, http.MethodPost, "/v1/certificates", body, &doc); err != nil {
		return nil, err
	}
	cert := &Certificate{ID: doc.Data.ID}
	if err := json.Unmarshal(doc.Data.Attributes, cert); err != nil {
		return nil, err
	}
	return cert, nil
}

// DER returns the decoded certificate bytes.
func (cert *Certificate) DER() ([]byte, error) {
	s := strings.Join(strings.Fields(cert.CertificateContent), "")
	der, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("decode certificateContent: %w", err)
	}
	return der, nil
}

// BundleID is a registered bundle identifier resource.
type BundleID struct {
	ID         string
	Name       string `json:"name"`
	Identifier string `json:"identifier"`
	Platform   string `json:"platform"`
}

// FindBundleID returns the bundle ID resource whose identifier matches exactly,
// or nil if it is not registered. Apple's filter[identifier] is a partial match,
// so results are compared exactly.
func (c *Client) FindBundleID(ctx context.Context, identifier string) (*BundleID, error) {
	q := url.Values{}
	q.Set("filter[identifier]", identifier)
	q.Set("limit", "200")
	var doc listDoc
	if err := c.do(ctx, http.MethodGet, "/v1/bundleIds?"+q.Encode(), nil, &doc); err != nil {
		return nil, err
	}
	for _, r := range doc.Data {
		var b BundleID
		if err := json.Unmarshal(r.Attributes, &b); err != nil {
			return nil, err
		}
		if b.Identifier == identifier {
			b.ID = r.ID
			return &b, nil
		}
	}
	return nil, nil
}

// CreateBundleID registers a new explicit iOS bundle identifier.
func (c *Client) CreateBundleID(ctx context.Context, name, identifier string) (*BundleID, error) {
	body := map[string]any{"data": map[string]any{
		"type": "bundleIds",
		"attributes": map[string]any{
			"name":       name,
			"identifier": identifier,
			"platform":   "IOS",
		},
	}}
	var doc singleDoc
	if err := c.do(ctx, http.MethodPost, "/v1/bundleIds", body, &doc); err != nil {
		return nil, err
	}
	b := &BundleID{ID: doc.Data.ID}
	if err := json.Unmarshal(doc.Data.Attributes, b); err != nil {
		return nil, err
	}
	return b, nil
}

// CapabilityType values accepted by POST /v1/bundleIdCapabilities.
const (
	CapabilityPushNotifications = "PUSH_NOTIFICATIONS"
	CapabilitySignInWithApple   = "APPLE_ID_AUTH"
	CapabilityAppGroups         = "APP_GROUPS"
	CapabilityICloud            = "ICLOUD"
	CapabilityAssociatedDomains = "ASSOCIATED_DOMAINS"
)

// ICloudCloudKitSettings is the ICLOUD capability setting that selects the
// CloudKit-compatible (Xcode 6+) iCloud version, as documented by Apple.
func ICloudCloudKitSettings() []CapabilitySetting {
	return []CapabilitySetting{{
		Key:     "ICLOUD_VERSION",
		Options: []CapabilityOption{{Key: "XCODE_6", Enabled: true}},
	}}
}

// CapabilitySetting is a Bundle ID capability setting (for example ICLOUD_VERSION).
type CapabilitySetting struct {
	Key     string             `json:"key"`
	Options []CapabilityOption `json:"options,omitempty"`
}

// CapabilityOption is one choice within a CapabilitySetting.
type CapabilityOption struct {
	Key     string `json:"key"`
	Enabled bool   `json:"enabled,omitempty"`
}

// BundleIDCapability is an enabled capability on a bundle ID.
type BundleIDCapability struct {
	ID             string
	CapabilityType string `json:"capabilityType"`
}

// ListBundleIDCapabilities returns the capabilities currently enabled on a
// bundle ID resource (GET /v1/bundleIds/{id}/bundleIdCapabilities).
func (c *Client) ListBundleIDCapabilities(ctx context.Context, bundleID string) ([]BundleIDCapability, error) {
	q := url.Values{}
	q.Set("limit", "200")
	q.Set("fields[bundleIdCapabilities]", "capabilityType,settings")
	path := "/v1/bundleIds/" + url.PathEscape(bundleID) + "/bundleIdCapabilities?" + q.Encode()
	var doc listDoc
	if err := c.do(ctx, http.MethodGet, path, nil, &doc); err != nil {
		return nil, err
	}
	out := make([]BundleIDCapability, 0, len(doc.Data))
	for _, r := range doc.Data {
		cap := BundleIDCapability{ID: r.ID}
		if err := json.Unmarshal(r.Attributes, &cap); err != nil {
			return nil, err
		}
		out = append(out, cap)
	}
	return out, nil
}

// EnableBundleIDCapability enables capabilityType on a bundle ID resource
// (POST /v1/bundleIdCapabilities). settings may be nil.
func (c *Client) EnableBundleIDCapability(ctx context.Context, bundleID, capabilityType string, settings []CapabilitySetting) (*BundleIDCapability, error) {
	attrs := map[string]any{"capabilityType": capabilityType}
	if len(settings) > 0 {
		attrs["settings"] = settings
	}
	body := map[string]any{"data": map[string]any{
		"type":       "bundleIdCapabilities",
		"attributes": attrs,
		"relationships": map[string]any{
			"bundleId": map[string]any{"data": map[string]any{"type": "bundleIds", "id": bundleID}},
		},
	}}
	var doc singleDoc
	if err := c.do(ctx, http.MethodPost, "/v1/bundleIdCapabilities", body, &doc); err != nil {
		return nil, err
	}
	cap := &BundleIDCapability{ID: doc.Data.ID}
	if err := json.Unmarshal(doc.Data.Attributes, cap); err != nil {
		return nil, err
	}
	return cap, nil
}

// Profile is a provisioning profile resource.
type Profile struct {
	ID             string
	Name           string `json:"name"`
	UUID           string `json:"uuid"`
	ProfileType    string `json:"profileType"`
	ProfileState   string `json:"profileState"`
	ExpirationDate string `json:"expirationDate"`
	ProfileContent string `json:"profileContent"`
}

// CreateAppStoreProfile creates an IOS_APP_STORE profile for a bundle ID and certificate.
func (c *Client) CreateAppStoreProfile(ctx context.Context, name, bundleIDResourceID, certID string) (*Profile, error) {
	body := map[string]any{"data": map[string]any{
		"type": "profiles",
		"attributes": map[string]any{
			"name":        name,
			"profileType": "IOS_APP_STORE",
		},
		"relationships": map[string]any{
			"bundleId":     map[string]any{"data": map[string]any{"type": "bundleIds", "id": bundleIDResourceID}},
			"certificates": map[string]any{"data": []map[string]any{{"type": "certificates", "id": certID}}},
		},
	}}
	var doc singleDoc
	if err := c.do(ctx, http.MethodPost, "/v1/profiles", body, &doc); err != nil {
		return nil, err
	}
	p := &Profile{ID: doc.Data.ID}
	if err := json.Unmarshal(doc.Data.Attributes, p); err != nil {
		return nil, err
	}
	return p, nil
}

// Content returns the decoded .mobileprovision bytes.
func (p *Profile) Content() ([]byte, error) {
	s := strings.Join(strings.Fields(p.ProfileContent), "")
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("decode profileContent: %w", err)
	}
	return b, nil
}

// App is an App Store Connect app record.
type App struct {
	ID       string
	Name     string `json:"name"`
	BundleID string `json:"bundleId"`
}

// FindApp looks up the app record for a bundle identifier.
func (c *Client) FindApp(ctx context.Context, bundleID string) (*App, error) {
	q := url.Values{}
	q.Set("filter[bundleId]", bundleID)
	q.Set("limit", "50")
	var doc listDoc
	if err := c.do(ctx, http.MethodGet, "/v1/apps?"+q.Encode(), nil, &doc); err != nil {
		return nil, err
	}
	for _, r := range doc.Data {
		var a App
		if err := json.Unmarshal(r.Attributes, &a); err != nil {
			return nil, err
		}
		if a.BundleID == bundleID {
			a.ID = r.ID
			return &a, nil
		}
	}
	return nil, nil
}

// Build is an uploaded build resource.
type Build struct {
	ID              string
	Version         string `json:"version"`
	UploadedDate    string `json:"uploadedDate"`
	ProcessingState string `json:"processingState"`
	Expired         bool   `json:"expired"`
}

// ListBuilds returns the most recently uploaded builds for an app.
func (c *Client) ListBuilds(ctx context.Context, appID string, limit int) ([]Build, error) {
	q := url.Values{}
	q.Set("filter[app]", appID)
	q.Set("sort", "-uploadedDate")
	q.Set("limit", fmt.Sprint(limit))
	q.Set("fields[builds]", "version,uploadedDate,processingState,expired")
	var doc listDoc
	if err := c.do(ctx, http.MethodGet, "/v1/builds?"+q.Encode(), nil, &doc); err != nil {
		return nil, err
	}
	out := make([]Build, 0, len(doc.Data))
	for _, r := range doc.Data {
		b := Build{ID: r.ID}
		if err := json.Unmarshal(r.Attributes, &b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// ErrUnauthorized is returned for 401 responses.
var ErrUnauthorized = errors.New("unauthorized")
