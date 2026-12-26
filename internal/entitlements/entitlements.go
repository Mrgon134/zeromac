// Package entitlements generates Apple .entitlements plists from zeromac.yml capabilities.
package entitlements

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Mrgon134/zeromac/internal/config"
)

const (
	plistHeader = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
`
	plistFooter = "</plist>\n"
)

// RelPath is the project-relative entitlements path for appName.
func RelPath(appName string) string {
	return config.EntitlementsRelPath(appName)
}

// Generate returns a deterministic Apple XML entitlements plist for caps.
// The second return is false when no capability is enabled.
func Generate(caps *config.Capabilities) ([]byte, bool) {
	if !caps.Enabled() {
		return nil, false
	}
	var b bytes.Buffer
	b.WriteString(plistHeader)
	b.WriteString("<dict>\n")
	if caps.PushNotifications {
		writeKeyString(&b, "aps-environment", "production")
	}
	if caps.SignInWithApple {
		writeKeyArray(&b, "com.apple.developer.applesignin", []string{"Default"})
	}
	if len(caps.AppGroups) > 0 {
		writeKeyArray(&b, "com.apple.security.application-groups", caps.AppGroups)
	}
	if len(caps.ICloudContainers) > 0 {
		writeKeyArray(&b, "com.apple.developer.icloud-container-identifiers", caps.ICloudContainers)
		writeKeyArray(&b, "com.apple.developer.icloud-services", []string{"CloudKit"})
	}
	if len(caps.AssociatedDomains) > 0 {
		writeKeyArray(&b, "com.apple.developer.associated-domains", caps.AssociatedDomains)
	}
	b.WriteString("</dict>\n")
	b.WriteString(plistFooter)
	return b.Bytes(), true
}

func writeKeyString(b *bytes.Buffer, key, value string) {
	fmt.Fprintf(b, "\t<key>%s</key>\n\t<string>%s</string>\n", xmlEscape(key), xmlEscape(value))
}

func writeKeyArray(b *bytes.Buffer, key string, values []string) {
	fmt.Fprintf(b, "\t<key>%s</key>\n\t<array>\n", xmlEscape(key))
	for _, v := range values {
		fmt.Fprintf(b, "\t\t<string>%s</string>\n", xmlEscape(v))
	}
	b.WriteString("\t</array>\n")
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

// Write generates and writes <dir>/<AppName>/<AppName>.entitlements.
// It is a no-op when capabilities are not enabled.
func Write(dir string, cfg *config.Config) (string, error) {
	data, ok := Generate(cfg.Capabilities)
	if !ok {
		return "", nil
	}
	rel := RelPath(cfg.AppName)
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return rel, nil
}

var (
	codeSignEntitlementsRe = regexp.MustCompile(`(?m)^(\s*)CODE_SIGN_ENTITLEMENTS:\s*.*$`)
	productBundleIDRe      = regexp.MustCompile(`(?m)^(\s*)PRODUCT_BUNDLE_IDENTIFIER:\s*.*$`)
)

// EnsureProjectYML inserts or updates CODE_SIGN_ENTITLEMENTS in project.yml.
// project.yml is left unchanged when capabilities are not enabled.
func EnsureProjectYML(dir string, cfg *config.Config) error {
	if !cfg.Capabilities.Enabled() {
		return nil
	}
	path := filepath.Join(dir, "project.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	updated, err := patchProjectYML(string(data), RelPath(cfg.AppName))
	if err != nil {
		return err
	}
	if updated == string(data) {
		return nil
	}
	return os.WriteFile(path, []byte(updated), 0o644)
}

func patchProjectYML(src, relPath string) (string, error) {
	line := "CODE_SIGN_ENTITLEMENTS: " + relPath
	if codeSignEntitlementsRe.MatchString(src) {
		return codeSignEntitlementsRe.ReplaceAllString(src, "${1}"+line), nil
	}
	if !productBundleIDRe.MatchString(src) {
		return "", fmt.Errorf("project.yml: cannot find PRODUCT_BUNDLE_IDENTIFIER to set CODE_SIGN_ENTITLEMENTS")
	}
	return productBundleIDRe.ReplaceAllString(src, "${0}\n${1}"+line), nil
}

// Sync writes the entitlements file and wires CODE_SIGN_ENTITLEMENTS into project.yml.
func Sync(dir string, cfg *config.Config) (string, error) {
	rel, err := Write(dir, cfg)
	if err != nil {
		return "", err
	}
	if rel == "" {
		return "", nil
	}
	if err := EnsureProjectYML(dir, cfg); err != nil {
		return rel, err
	}
	return rel, nil
}
