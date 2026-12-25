package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Mrgon134/zeromac/internal/config"
	"github.com/Mrgon134/zeromac/internal/project"
)

// resolveRepo picks the GitHub repository: explicit flag, zeromac.yml, git remote.
func (a *app) resolveRepo(flagRepo string, cfg *config.Config) (string, string, error) {
	repo, src := "", ""
	switch {
	case flagRepo != "":
		repo, src = flagRepo, "--repo"
	case cfg != nil && cfg.GitHubRepo != "":
		repo, src = cfg.GitHubRepo, "zeromac.yml"
	default:
		if r := project.ParseGitHubRemote(project.RemoteURL(a.g.Dir)); r != "" {
			repo, src = r, "git remote origin"
		}
	}
	if repo == "" {
		return "", "", fmt.Errorf("cannot determine GitHub repository: pass --repo owner/repo, set github_repo in zeromac.yml, or add a GitHub remote named origin")
	}
	if parsed := project.ParseGitHubRemote(repo); parsed != "" {
		repo = parsed
	}
	repo = strings.TrimSuffix(strings.Trim(repo, "/"), ".git")
	if err := config.ValidateRepo(repo); err != nil {
		return "", "", err
	}
	return repo, src, nil
}

// resolveRef picks the git ref: flag, current branch, main.
func (a *app) resolveRef(flagRef string) string {
	if flagRef != "" {
		return flagRef
	}
	if b := project.CurrentBranch(a.g.Dir); b != "" && b != "HEAD" {
		return b
	}
	return "main"
}

// ascCreds holds App Store Connect credentials.
type ascCreds struct {
	KeyID    string
	IssuerID string
	KeyPath  string
	KeyPEM   []byte
}

func (c ascCreds) complete() bool {
	return c.KeyID != "" && c.IssuerID != "" && len(c.KeyPEM) > 0
}

// loadASC resolves credentials from flags then environment.
func (a *app) loadASC(keyID, issuerID, keyPath string) (ascCreds, error) {
	c := ascCreds{KeyID: keyID, IssuerID: issuerID, KeyPath: keyPath}
	if c.KeyID == "" {
		c.KeyID = strings.TrimSpace(os.Getenv("ASC_KEY_ID"))
	}
	if c.IssuerID == "" {
		c.IssuerID = strings.TrimSpace(os.Getenv("ASC_ISSUER_ID"))
	}
	if c.KeyPath == "" {
		c.KeyPath = strings.TrimSpace(os.Getenv("ASC_KEY_P8_PATH"))
	}
	if c.KeyPath != "" {
		p := c.KeyPath
		if !filepath.IsAbs(p) {
			if _, err := os.Stat(p); err != nil {
				p = filepath.Join(a.g.Dir, p)
			}
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return c, fmt.Errorf("read App Store Connect key: %w", err)
		}
		c.KeyPEM = data
		c.KeyPath = p
	}
	return c, nil
}
