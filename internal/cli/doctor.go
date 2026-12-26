package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Mrgon134/zeromac/internal/asc"
	"github.com/Mrgon134/zeromac/internal/config"
	"github.com/Mrgon134/zeromac/internal/entitlements"
	"github.com/Mrgon134/zeromac/internal/gh"
	"github.com/Mrgon134/zeromac/internal/project"
	"gopkg.in/yaml.v3"
)

// Check is one doctor result.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // pass | warn | fail
	Detail string `json:"detail"`
}

// RequiredSecrets are the Actions secrets the ship workflow needs.
var RequiredSecrets = []string{"ASC_KEY_P8", "ASC_KEY_ID", "ASC_ISSUER_ID", "IOS_DIST_P12_BASE64", "IOS_DIST_P12_PASSWORD", "IOS_PROVISION_PROFILE_BASE64"}

func (a *app) cmdDoctor(args []string) error {
	fs := newFlagSet("doctor")
	repoFlag := fs.String("repo", "", "GitHub repository")
	if err := fs.Parse(args); err != nil {
		return flagErr(fs, err)
	}
	dir := a.g.Dir
	var checks []Check
	add := func(name, status, detail string) {
		checks = append(checks, Check{Name: name, Status: status, Detail: detail})
	}

	cfg, cfgErr := config.Load(dir)
	if cfgErr != nil {
		add("zeromac.yml", "fail", cfgErr.Error())
	} else {
		add("zeromac.yml", "pass", fmt.Sprintf("app %s, bundle %s, scheme %s, min iOS %s", cfg.AppName, cfg.BundleID, cfg.Scheme, cfg.MinIOS))
	}

	if _, err := os.Stat(filepath.Join(dir, "project.yml")); err != nil {
		add("project.yml", "fail", "project.yml not found")
	} else if data, err := os.ReadFile(filepath.Join(dir, "project.yml")); err != nil {
		add("project.yml", "fail", err.Error())
	} else {
		var m map[string]any
		if err := yaml.Unmarshal(data, &m); err != nil {
			add("project.yml", "fail", "invalid YAML: "+err.Error())
		} else if _, ok := m["targets"]; !ok {
			add("project.yml", "warn", "valid YAML but no targets section")
		} else {
			add("project.yml", "pass", "XcodeGen spec found")
		}
	}

	if cfg != nil && cfg.Capabilities.Enabled() {
		rel := entitlements.RelPath(cfg.AppName)
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			add("entitlements", "warn", rel+" missing (capabilities are set in zeromac.yml; run: zeromac signing setup)")
		} else {
			add("entitlements", "pass", rel)
		}
	}

	wf := config.DefaultWorkflowFile
	if cfg != nil && cfg.WorkflowFile != "" {
		wf = cfg.WorkflowFile
	}
	if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(wf))); err != nil {
		add("workflow", "fail", wf+" not found")
	} else {
		var m map[string]any
		if err := yaml.Unmarshal(data, &m); err != nil {
			add("workflow", "fail", "invalid YAML: "+err.Error())
		} else if !strings.Contains(string(data), "workflow_dispatch") {
			add("workflow", "warn", wf+" has no workflow_dispatch trigger")
		} else {
			add("workflow", "pass", wf)
		}
	}

	if !project.GitInstalled() {
		add("git", "fail", "git is not installed or not on PATH")
	} else if !project.IsRepo(dir) {
		add("git", "fail", "not a git repository (run: git init)")
	} else {
		detail := "repository initialized"
		if b := project.CurrentBranch(dir); b != "" {
			detail += ", branch " + b
		}
		if project.IsDirty(dir) {
			detail += "; uncommitted changes (push before build/ship)"
		}
		add("git", "pass", detail)
	}

	repo, repoSrc, repoErr := a.resolveRepo(*repoFlag, cfg)
	if repoErr != nil {
		add("github remote", "fail", repoErr.Error())
	} else {
		add("github remote", "pass", repo+" (from "+repoSrc+")")
	}

	tok := gh.FindToken()
	var ghc *gh.Client
	if tok.Token == "" {
		add("github auth", "fail", gh.ErrNoToken.Error())
	} else {
		ghc = gh.NewClient("", tok.Token)
		add("github auth", "pass", "token from "+tok.Source)
	}

	creds, credErr := a.loadASC("", "", "")
	switch {
	case credErr != nil:
		add("app store connect", "fail", credErr.Error())
	case creds.KeyID == "" && creds.IssuerID == "" && creds.KeyPath == "":
		add("app store connect", "warn", "ASC_KEY_ID, ASC_ISSUER_ID and ASC_KEY_P8_PATH not set (needed for signing setup; ship can still upload using GitHub secrets)")
	case !creds.complete():
		var missing []string
		if creds.KeyID == "" {
			missing = append(missing, "ASC_KEY_ID")
		}
		if creds.IssuerID == "" {
			missing = append(missing, "ASC_ISSUER_ID")
		}
		if len(creds.KeyPEM) == 0 {
			missing = append(missing, "ASC_KEY_P8_PATH")
		}
		add("app store connect", "warn", "incomplete: missing "+strings.Join(missing, ", "))
	default:
		if _, err := asc.ParseP8(creds.KeyPEM); err != nil {
			add("app store connect", "fail", "invalid .p8 key: "+err.Error())
		} else {
			add("app store connect", "pass", "key "+creds.KeyID+" loaded from "+creds.KeyPath)
		}
	}

	if ghc != nil && repoErr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := ghc.GetRepo(ctx, repo); err != nil {
			add("github repository", "warn", err.Error())
		} else {
			add("github repository", "pass", repo+" reachable")
		}
		names, err := ghc.ListSecretNames(ctx, repo)
		if err != nil {
			add("github secrets", "warn", "could not list Actions secrets: "+err.Error())
		} else {
			have := map[string]bool{}
			for _, n := range names {
				have[n] = true
			}
			var missing []string
			for _, n := range RequiredSecrets {
				if !have[n] {
					missing = append(missing, n)
				}
			}
			if len(missing) > 0 {
				add("github secrets", "warn", "missing: "+strings.Join(missing, ", ")+" (run: zeromac signing setup)")
			} else {
				add("github secrets", "pass", "all 6 signing secrets present")
			}
		}
	} else {
		add("github secrets", "warn", "skipped (needs GitHub token and repository)")
	}

	summary := map[string]int{"pass": 0, "warn": 0, "fail": 0}
	for _, c := range checks {
		summary[c.Status]++
	}
	ok := summary["fail"] == 0
	if a.g.JSON {
		if ok {
			a.emit(map[string]any{"ok": ok, "command": "doctor", "dir": dir, "checks": checks, "summary": summary})
		}
	} else {
		tw := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "STATUS\tCHECK\tDETAIL")
		for _, c := range checks {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", strings.ToUpper(c.Status), c.Name, c.Detail)
		}
		tw.Flush()
		fmt.Fprintf(a.stdout, "\n%d passed, %d warning(s), %d failed\n", summary["pass"], summary["warn"], summary["fail"])
	}
	if !ok {
		return &detailsError{err: fmt.Errorf("doctor found %d failing check(s)", summary["fail"]), details: map[string]any{"checks": checks, "summary": summary, "dir": dir}}
	}
	return nil
}
