// Package gh is a minimal GitHub REST API client for Actions workflow
// dispatch, run polling, log download and Actions secrets management.
package gh

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/nacl/box"
)

// DefaultBaseURL is the public GitHub REST API.
const DefaultBaseURL = "https://api.github.com"

// BaseURL returns the API base, overridable via ZEROMAC_GITHUB_API_URL.
func BaseURL() string {
	if v := strings.TrimRight(os.Getenv("ZEROMAC_GITHUB_API_URL"), "/"); v != "" {
		return v
	}
	return DefaultBaseURL
}

// TokenSource describes where a GitHub token was found.
type TokenSource struct {
	Token  string
	Source string
}

// FindToken looks for a token in GITHUB_TOKEN, GH_TOKEN, then "gh auth token".
func FindToken() TokenSource {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return TokenSource{Token: v, Source: k}
		}
	}
	if path, err := exec.LookPath("gh"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, path, "auth", "token").Output()
		if err == nil {
			if t := strings.TrimSpace(string(out)); t != "" {
				return TokenSource{Token: t, Source: "gh auth token"}
			}
		}
	}
	return TokenSource{}
}

// Client is a GitHub API client.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewClient creates a client. baseURL may be empty.
func NewClient(baseURL, token string) *Client {
	if baseURL == "" {
		baseURL = BaseURL()
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), Token: token, HTTP: &http.Client{Timeout: 120 * time.Second}}
}

// APIError is a non-2xx GitHub response.
type APIError struct {
	Status  int
	Method  string
	Path    string
	Message string
}

func (e *APIError) Error() string {
	hint := ""
	switch e.Status {
	case 401:
		hint = " (token invalid or expired)"
	case 403:
		hint = " (token lacks permission: needs repo scope or Actions/Secrets write access)"
	case 404:
		hint = " (not found, or token cannot access this repository)"
	}
	if e.Message != "" {
		return fmt.Sprintf("GitHub API %s %s: HTTP %d: %s%s", e.Method, e.Path, e.Status, e.Message, hint)
	}
	return fmt.Sprintf("GitHub API %s %s: HTTP %d%s", e.Method, e.Path, e.Status, hint)
}

func (c *Client) request(ctx context.Context, method, path string, body any, accept string) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.HTTP.Do(req)
}

func apiErr(method, path string, resp *http.Response, data []byte) *APIError {
	e := &APIError{Status: resp.StatusCode, Method: method, Path: path}
	var m struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(data, &m) == nil {
		e.Message = m.Message
		for _, x := range m.Errors {
			if x.Message != "" {
				e.Message += "; " + x.Message
			}
		}
	}
	return e
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) (int, error) {
	resp, err := c.request(ctx, method, path, body, "")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, apiErr(method, path, resp, data)
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, fmt.Errorf("decode %s %s: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}

// Repo describes a repository.
type Repo struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
}

// GetRepo fetches repository metadata.
func (c *Client) GetRepo(ctx context.Context, repo string) (*Repo, error) {
	var r Repo
	if _, err := c.do(ctx, http.MethodGet, "/repos/"+repo, nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// DispatchResult is returned by workflow dispatch.
type DispatchResult struct {
	RunID   int64  `json:"workflow_run_id"`
	HTMLURL string `json:"html_url"`
}

// DispatchWorkflow triggers workflow_dispatch. It asks GitHub to return the run
// id (return_run_details); older GitHub Enterprise servers reply 204 instead.
func (c *Client) DispatchWorkflow(ctx context.Context, repo, workflowFile, ref string, inputs map[string]string) (*DispatchResult, error) {
	id := workflowFile
	if i := strings.LastIndex(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	body := map[string]any{"ref": ref, "inputs": inputs, "return_run_details": true}
	var res DispatchResult
	status, err := c.do(ctx, http.MethodPost, "/repos/"+repo+"/actions/workflows/"+url.PathEscape(id)+"/dispatches", body, &res)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNoContent {
		return &DispatchResult{}, nil
	}
	return &res, nil
}

// Run is a workflow run.
type Run struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	Event      string    `json:"event"`
	HeadBranch string    `json:"head_branch"`
	HeadSHA    string    `json:"head_sha"`
	HTMLURL    string    `json:"html_url"`
	CreatedAt  time.Time `json:"created_at"`
	RunNumber  int       `json:"run_number"`
}

// GetRun fetches one workflow run.
func (c *Client) GetRun(ctx context.Context, repo string, id int64) (*Run, error) {
	var r Run
	if _, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/actions/runs/%d", repo, id), nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ListWorkflowRuns lists recent workflow_dispatch runs for a workflow.
func (c *Client) ListWorkflowRuns(ctx context.Context, repo, workflowFile string) ([]Run, error) {
	id := workflowFile
	if i := strings.LastIndex(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	var doc struct {
		Runs []Run `json:"workflow_runs"`
	}
	p := "/repos/" + repo + "/actions/workflows/" + url.PathEscape(id) + "/runs?event=workflow_dispatch&per_page=20"
	if _, err := c.do(ctx, http.MethodGet, p, nil, &doc); err != nil {
		return nil, err
	}
	return doc.Runs, nil
}

// FindDispatchedRun locates the run created by a dispatch at "since" when the
// dispatch response did not include a run id.
func (c *Client) FindDispatchedRun(ctx context.Context, repo, workflowFile, ref string, since time.Time) (*Run, error) {
	runs, err := c.ListWorkflowRuns(ctx, repo, workflowFile)
	if err != nil {
		return nil, err
	}
	var best *Run
	for i := range runs {
		r := &runs[i]
		if r.CreatedAt.Before(since.Add(-10 * time.Second)) {
			continue
		}
		if ref != "" && r.HeadBranch != "" && r.HeadBranch != ref && !strings.HasPrefix(ref, "refs/") {
			// Tags also appear as head_branch; keep going only on mismatch.
			continue
		}
		if best == nil || r.CreatedAt.After(best.CreatedAt) || (r.CreatedAt.Equal(best.CreatedAt) && r.ID > best.ID) {
			best = r
		}
	}
	return best, nil
}

// DownloadRunLogs downloads the zip archive of logs for a run and returns the
// concatenated text of all log files (sorted by name), in memory.
func (c *Client) DownloadRunLogs(ctx context.Context, repo string, id int64) (string, error) {
	path := fmt.Sprintf("/repos/%s/actions/runs/%d/logs", repo, id)
	resp, err := c.request(ctx, http.MethodGet, path, nil, "application/vnd.github+json")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", apiErr(http.MethodGet, path, resp, data)
	}
	return ExtractZipLogs(data)
}

// ExtractZipLogs concatenates *.txt entries of a GitHub logs zip.
func ExtractZipLogs(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("open logs zip: %w", err)
	}
	files := make([]*zip.File, 0, len(zr.File))
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	var sb strings.Builder
	for _, f := range files {
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 64<<20))
		rc.Close()
		if err != nil {
			return "", err
		}
		sb.WriteString("=== " + f.Name + " ===\n")
		sb.Write(b)
		sb.WriteString("\n")
	}
	return sb.String(), nil
}

// ListSecretNames lists Actions secret names for a repository.
func (c *Client) ListSecretNames(ctx context.Context, repo string) ([]string, error) {
	var doc struct {
		Secrets []struct {
			Name string `json:"name"`
		} `json:"secrets"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/repos/"+repo+"/actions/secrets?per_page=100", nil, &doc); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(doc.Secrets))
	for _, s := range doc.Secrets {
		names = append(names, s.Name)
	}
	sort.Strings(names)
	return names, nil
}

// PublicKey is a repository Actions public key used to encrypt secrets.
type PublicKey struct {
	KeyID string `json:"key_id"`
	Key   string `json:"key"`
}

// GetPublicKey fetches the repository public key for Actions secrets.
func (c *Client) GetPublicKey(ctx context.Context, repo string) (*PublicKey, error) {
	var pk PublicKey
	if _, err := c.do(ctx, http.MethodGet, "/repos/"+repo+"/actions/secrets/public-key", nil, &pk); err != nil {
		return nil, err
	}
	return &pk, nil
}

// SealSecret encrypts a secret value with a base64-encoded libsodium public key
// using an anonymous sealed box, returning base64 ciphertext.
func SealSecret(publicKeyB64, value string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(publicKeyB64)
	if err != nil {
		return "", fmt.Errorf("decode repository public key: %w", err)
	}
	if len(raw) != 32 {
		return "", fmt.Errorf("repository public key must be 32 bytes, got %d", len(raw))
	}
	var pk [32]byte
	copy(pk[:], raw)
	sealed, err := box.SealAnonymous(nil, []byte(value), &pk, rand.Reader)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// PutSecret creates or updates an Actions secret.
func (c *Client) PutSecret(ctx context.Context, repo, name, value string, pk *PublicKey) error {
	enc, err := SealSecret(pk.Key, value)
	if err != nil {
		return err
	}
	body := map[string]string{"encrypted_value": enc, "key_id": pk.KeyID}
	_, err = c.do(ctx, http.MethodPut, "/repos/"+repo+"/actions/secrets/"+url.PathEscape(name), body, nil)
	return err
}

// ErrNoToken is returned when no GitHub token can be found.
var ErrNoToken = errors.New("no GitHub token found: set GITHUB_TOKEN or GH_TOKEN, or run \"gh auth login\"")
