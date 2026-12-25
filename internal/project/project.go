// Package project contains git/repository helpers.
package project

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

func git(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// GitInstalled reports whether the git binary is on PATH.
func GitInstalled() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// IsRepo reports whether dir is inside a git work tree.
func IsRepo(dir string) bool {
	out, err := git(dir, "rev-parse", "--is-inside-work-tree")
	return err == nil && out == "true"
}

// RemoteURL returns the origin remote URL, or "".
func RemoteURL(dir string) string {
	out, err := git(dir, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	return out
}

// CurrentBranch returns the checked-out branch name, or "".
func CurrentBranch(dir string) string {
	out, err := git(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

// IsDirty reports whether the work tree has uncommitted changes.
func IsDirty(dir string) bool {
	out, err := git(dir, "status", "--porcelain")
	return err == nil && out != ""
}

var remoteRes = []*regexp.Regexp{
	regexp.MustCompile(`^git@github\.com:([^/]+)/(.+?)(?:\.git)?/?$`),
	regexp.MustCompile(`^ssh://git@github\.com/([^/]+)/(.+?)(?:\.git)?/?$`),
	regexp.MustCompile(`^https?://(?:[^@/]+@)?github\.com/([^/]+)/(.+?)(?:\.git)?/?$`),
	regexp.MustCompile(`^git://github\.com/([^/]+)/(.+?)(?:\.git)?/?$`),
}

// ParseGitHubRemote extracts "owner/repo" from a GitHub remote URL.
func ParseGitHubRemote(remote string) string {
	remote = strings.TrimSpace(remote)
	for _, re := range remoteRes {
		if m := re.FindStringSubmatch(remote); m != nil {
			return m[1] + "/" + m[2]
		}
	}
	return ""
}
