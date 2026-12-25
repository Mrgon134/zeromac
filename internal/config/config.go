// Package config loads and validates zeromac.yml project configuration.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// FileName is the project configuration file written by "zeromac init".
const FileName = "zeromac.yml"

// DefaultWorkflowFile is the GitHub Actions workflow scaffolded by init.
const DefaultWorkflowFile = ".github/workflows/zeromac-ios.yml"

// DefaultRunner is the GitHub-hosted macOS runner label used by default.
const DefaultRunner = "macos-15"

// Config mirrors zeromac.yml.
type Config struct {
	AppName      string `yaml:"app_name" json:"app_name"`
	BundleID     string `yaml:"bundle_id" json:"bundle_id"`
	Scheme       string `yaml:"scheme" json:"scheme"`
	MinIOS       string `yaml:"min_ios" json:"min_ios"`
	TeamID       string `yaml:"team_id" json:"team_id"`
	GitHubRepo   string `yaml:"github_repo" json:"github_repo"`
	MacOSRunner  string `yaml:"macos_runner" json:"macos_runner"`
	WorkflowFile string `yaml:"workflow_file" json:"workflow_file"`
}

var (
	bundleIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*(\.[A-Za-z0-9][A-Za-z0-9-]*)+$`)
	minIOSRe   = regexp.MustCompile(`^\d+(\.\d+){0,2}$`)
	teamIDRe   = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	appNameRe  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	repoRe     = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
)

// ValidateAppName checks that name is a valid Swift type identifier base.
func ValidateAppName(name string) error {
	if !appNameRe.MatchString(name) {
		return fmt.Errorf("invalid app name %q: use letters, digits and underscores, starting with a letter (e.g. MyApp)", name)
	}
	return nil
}

// ValidateBundleID checks reverse-DNS bundle identifier syntax.
func ValidateBundleID(id string) error {
	if len(id) > 155 || !bundleIDRe.MatchString(id) {
		return fmt.Errorf("invalid bundle id %q: expected reverse-DNS form like com.example.app", id)
	}
	return nil
}

// ValidateMinIOS checks an iOS deployment target like "17" or "17.0".
func ValidateMinIOS(v string) error {
	if !minIOSRe.MatchString(v) {
		return fmt.Errorf("invalid min-ios %q: expected a version like 17.0", v)
	}
	return nil
}

// ValidateTeamID checks a 10-character Apple Team ID (empty allowed).
func ValidateTeamID(v string) error {
	if v == "" {
		return nil
	}
	if !teamIDRe.MatchString(v) {
		return fmt.Errorf("invalid team id %q: expected 10 uppercase letters/digits", v)
	}
	return nil
}

// ValidateRepo checks "owner/repo" syntax (empty allowed).
func ValidateRepo(v string) error {
	if v == "" {
		return nil
	}
	if !repoRe.MatchString(v) {
		return fmt.Errorf("invalid repo %q: expected owner/repo", v)
	}
	return nil
}

// Load reads and validates <dir>/zeromac.yml, applying defaults.
func Load(dir string) (*Config, error) {
	p := filepath.Join(dir, FileName)
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s not found in %s (run \"zeromac init <AppName>\" first)", FileName, dir)
		}
		return nil, err
	}
	var c Config
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", FileName, err)
	}
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	return &c, nil
}

func (c *Config) applyDefaults() {
	if c.Scheme == "" {
		c.Scheme = c.AppName
	}
	if c.MinIOS == "" {
		c.MinIOS = "17.0"
	}
	if c.MacOSRunner == "" {
		c.MacOSRunner = DefaultRunner
	}
	if c.WorkflowFile == "" {
		c.WorkflowFile = DefaultWorkflowFile
	}
}

// Validate checks required fields and syntax.
func (c *Config) Validate() error {
	if c.AppName == "" {
		return errors.New("app_name is required")
	}
	if err := ValidateAppName(c.AppName); err != nil {
		return err
	}
	if c.BundleID == "" {
		return errors.New("bundle_id is required")
	}
	if err := ValidateBundleID(c.BundleID); err != nil {
		return err
	}
	if err := ValidateMinIOS(c.MinIOS); err != nil {
		return err
	}
	if err := ValidateTeamID(c.TeamID); err != nil {
		return err
	}
	return ValidateRepo(c.GitHubRepo)
}

// Save writes the config as YAML.
func (c *Config) Save(dir string) error {
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	header := "# zeromac project configuration. Safe to commit (contains no secrets).\n"
	return os.WriteFile(filepath.Join(dir, FileName), append([]byte(header), data...), 0o644)
}
