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
	AppName      string        `yaml:"app_name" json:"app_name"`
	BundleID     string        `yaml:"bundle_id" json:"bundle_id"`
	Scheme       string        `yaml:"scheme" json:"scheme"`
	MinIOS       string        `yaml:"min_ios" json:"min_ios"`
	TeamID       string        `yaml:"team_id" json:"team_id"`
	GitHubRepo   string        `yaml:"github_repo" json:"github_repo"`
	MacOSRunner  string        `yaml:"macos_runner" json:"macos_runner"`
	WorkflowFile string        `yaml:"workflow_file" json:"workflow_file"`
	Capabilities *Capabilities `yaml:"capabilities,omitempty" json:"capabilities,omitempty"`
}

// Capabilities is the optional capabilities block in zeromac.yml.
// A nil pointer or a block with every field unset is treated as "no capabilities".
type Capabilities struct {
	PushNotifications bool     `yaml:"push_notifications,omitempty" json:"push_notifications,omitempty"`
	SignInWithApple   bool     `yaml:"sign_in_with_apple,omitempty" json:"sign_in_with_apple,omitempty"`
	AppGroups         []string `yaml:"app_groups,omitempty" json:"app_groups,omitempty"`
	ICloudContainers  []string `yaml:"icloud_containers,omitempty" json:"icloud_containers,omitempty"`
	AssociatedDomains []string `yaml:"associated_domains,omitempty" json:"associated_domains,omitempty"`
}

// App Store Connect CapabilityType values enabled by the capabilities block.
const (
	CapabilityPushNotifications = "PUSH_NOTIFICATIONS"
	CapabilitySignInWithApple   = "APPLE_ID_AUTH"
	CapabilityAppGroups         = "APP_GROUPS"
	CapabilityICloud            = "ICLOUD"
	CapabilityAssociatedDomains = "ASSOCIATED_DOMAINS"
)

var (
	bundleIDRe         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*(\.[A-Za-z0-9][A-Za-z0-9-]*)+$`)
	minIOSRe           = regexp.MustCompile(`^\d+(\.\d+){0,2}$`)
	teamIDRe           = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	appNameRe          = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	repoRe             = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	appGroupRe         = regexp.MustCompile(`^group\.[A-Za-z0-9][A-Za-z0-9-]*(\.[A-Za-z0-9][A-Za-z0-9-]*)+$`)
	iCloudContainerRe  = regexp.MustCompile(`^iCloud\.[A-Za-z0-9][A-Za-z0-9-]*(\.[A-Za-z0-9][A-Za-z0-9-]*)+$`)
	associatedDomainRe = regexp.MustCompile(`^[a-z][a-z0-9-]*:(\*\.)?[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$`)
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
	if err := ValidateRepo(c.GitHubRepo); err != nil {
		return err
	}
	return c.Capabilities.Validate()
}

// Enabled reports whether any capability is configured.
func (c *Capabilities) Enabled() bool {
	if c == nil {
		return false
	}
	return c.PushNotifications || c.SignInWithApple || len(c.AppGroups) > 0 || len(c.ICloudContainers) > 0 || len(c.AssociatedDomains) > 0
}

// Types returns the App Store Connect CapabilityType values that must be enabled,
// in a stable order.
func (c *Capabilities) Types() []string {
	if !c.Enabled() {
		return nil
	}
	var out []string
	if c.PushNotifications {
		out = append(out, CapabilityPushNotifications)
	}
	if c.SignInWithApple {
		out = append(out, CapabilitySignInWithApple)
	}
	if len(c.AppGroups) > 0 {
		out = append(out, CapabilityAppGroups)
	}
	if len(c.ICloudContainers) > 0 {
		out = append(out, CapabilityICloud)
	}
	if len(c.AssociatedDomains) > 0 {
		out = append(out, CapabilityAssociatedDomains)
	}
	return out
}

// EntitlementsRelPath is the project-relative entitlements file for appName.
func EntitlementsRelPath(appName string) string {
	return appName + "/" + appName + ".entitlements"
}

// Validate checks capability identifiers. A nil receiver is valid.
func (c *Capabilities) Validate() error {
	if c == nil {
		return nil
	}
	if err := validateIDList("app_groups", c.AppGroups, appGroupRe, `expected an identifier starting with "group." in reverse-DNS form like group.com.example.app`); err != nil {
		return err
	}
	if err := validateIDList("icloud_containers", c.ICloudContainers, iCloudContainerRe, `expected an identifier starting with "iCloud." in reverse-DNS form like iCloud.com.example.app`); err != nil {
		return err
	}
	return validateIDList("associated_domains", c.AssociatedDomains, associatedDomainRe, `expected service:domain form like applinks:example.com`)
}

func validateIDList(field string, values []string, re *regexp.Regexp, hint string) error {
	seen := map[string]bool{}
	for _, v := range values {
		if v == "" {
			return fmt.Errorf("invalid %s entry: empty value; %s", field, hint)
		}
		if !re.MatchString(v) {
			return fmt.Errorf("invalid %s entry %q: %s", field, v, hint)
		}
		if seen[v] {
			return fmt.Errorf("invalid %s entry %q: duplicate", field, v)
		}
		seen[v] = true
	}
	return nil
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
