// Package logparse extracts Swift compiler and xcodebuild diagnostics from
// build logs (plain or GitHub Actions logs, with or without ANSI colors).
package logparse

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Diagnostic is one parsed compiler/build message.
type Diagnostic struct {
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Tool     string `json:"tool,omitempty"`
}

// String formats the diagnostic as "file:line:col: severity: message".
func (d Diagnostic) String() string {
	var sb strings.Builder
	if d.File != "" {
		sb.WriteString(d.File)
		if d.Line > 0 {
			sb.WriteString(":" + strconv.Itoa(d.Line))
			if d.Column > 0 {
				sb.WriteString(":" + strconv.Itoa(d.Column))
			}
		}
		sb.WriteString(": ")
	}
	sb.WriteString(d.Severity + ": " + d.Message)
	return sb.String()
}

// Result is the output of Parse.
type Result struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
	Errors      int          `json:"errors"`
	Warnings    int          `json:"warnings"`
	Notes       int          `json:"notes"`
}

var (
	ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b[@-Z\\\\-_]")
	tsRe   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z `)

	// path:line:col: severity: message   (swift, clang)
	fileLineColRe = regexp.MustCompile(`^(.+?):(\d+):(\d+):\s+(fatal error|error|warning|note):\s+(.*)$`)
	// path:line: severity: message
	fileLineRe = regexp.MustCompile(`^(.+?):(\d+):\s+(fatal error|error|warning|note):\s+(.*)$`)
	// severity: message (no location)
	bareRe = regexp.MustCompile(`^(fatal error|error|warning|note):\s+(.*)$`)
	// ld: ... / ld: warning: ...
	ldRe = regexp.MustCompile(`^ld:\s+(warning:\s+)?(.*)$`)
	// clang: error: linker command failed ...
	clangRe = regexp.MustCompile(`^(clang|swiftc?|swift-frontend|libtool|ibtool|actool|codesign|xcodebuild):\s+(fatal error|error|warning):\s+(.*)$`)
	// GitHub Actions annotations: ##[error]message
	ghAnnoRe = regexp.MustCompile(`^##\[(error|warning|notice)\](.*)$`)
	// xcodebuild failure summary lines: "    error: ..." already covered by bareRe.
	failedRe = regexp.MustCompile(`^\*\* (BUILD|ARCHIVE|EXPORT|TEST) FAILED \*\*$`)
	// altool / App Store Connect upload errors
	altoolRe = regexp.MustCompile(`(?i)^(?:\d{4}-\d{2}-\d{2} .*?)?(?:ERROR:|\[altool\].*error)\s*(.*)$`)
)

// StripANSI removes ANSI escape sequences.
func StripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

func normSeverity(s string) string {
	if s == "fatal error" {
		return "error"
	}
	if s == "notice" {
		return "warning"
	}
	return s
}

// Parse scans log text and returns deduplicated diagnostics in order of appearance.
func Parse(log string) Result {
	res := Result{Diagnostics: []Diagnostic{}}
	seen := map[string]bool{}
	add := func(d Diagnostic) {
		d.Message = strings.TrimSpace(d.Message)
		if d.Message == "" {
			return
		}
		key := d.File + "|" + strconv.Itoa(d.Line) + "|" + strconv.Itoa(d.Column) + "|" + d.Severity + "|" + d.Message
		if seen[key] {
			return
		}
		seen[key] = true
		res.Diagnostics = append(res.Diagnostics, d)
	}

	log = strings.ReplaceAll(log, "\r\n", "\n")
	log = strings.TrimPrefix(log, "\ufeff")
	for _, raw := range strings.Split(log, "\n") {
		line := StripANSI(raw)
		line = strings.TrimPrefix(line, "\ufeff")
		line = tsRe.ReplaceAllString(line, "")
		line = strings.TrimRight(line, " \t\r")
		if line == "" {
			continue
		}
		trimmed := strings.TrimLeft(line, " \t")

		if m := ghAnnoRe.FindStringSubmatch(trimmed); m != nil {
			msg := m[2]
			// Annotations often repeat a diagnostic already printed; try to parse inner content.
			if d, ok := parseCompilerLine(strings.TrimSpace(msg)); ok {
				add(d)
				continue
			}
			add(Diagnostic{Severity: normSeverity(m[1]), Message: msg, Tool: "github-actions"})
			continue
		}
		if d, ok := parseCompilerLine(trimmed); ok {
			add(d)
			continue
		}
		if m := clangRe.FindStringSubmatch(trimmed); m != nil {
			add(Diagnostic{Severity: normSeverity(m[2]), Message: m[3], Tool: m[1]})
			continue
		}
		if m := ldRe.FindStringSubmatch(trimmed); m != nil {
			sev := "error"
			if m[1] != "" {
				sev = "warning"
			}
			msg := m[2]
			// "ld: warning: ..." is captured by group; "ld: symbol(s) not found" is an error.
			add(Diagnostic{Severity: sev, Message: msg, Tool: "ld"})
			continue
		}
		if failedRe.MatchString(trimmed) {
			add(Diagnostic{Severity: "error", Message: strings.Trim(trimmed, "* "), Tool: "xcodebuild"})
			continue
		}
		if strings.Contains(trimmed, "altool") || strings.HasPrefix(trimmed, "ERROR:") {
			if m := altoolRe.FindStringSubmatch(trimmed); m != nil && strings.TrimSpace(m[1]) != "" {
				add(Diagnostic{Severity: "error", Message: m[1], Tool: "altool"})
				continue
			}
		}
	}

	for _, d := range res.Diagnostics {
		switch d.Severity {
		case "error":
			res.Errors++
		case "warning":
			res.Warnings++
		case "note":
			res.Notes++
		}
	}
	return res
}

func parseCompilerLine(s string) (Diagnostic, bool) {
	if m := fileLineColRe.FindStringSubmatch(s); m != nil {
		if looksLikePath(m[1]) {
			ln, _ := strconv.Atoi(m[2])
			col, _ := strconv.Atoi(m[3])
			return Diagnostic{File: m[1], Line: ln, Column: col, Severity: normSeverity(m[4]), Message: m[5], Tool: "compiler"}, true
		}
	}
	if m := fileLineRe.FindStringSubmatch(s); m != nil {
		if looksLikePath(m[1]) {
			ln, _ := strconv.Atoi(m[2])
			return Diagnostic{File: m[1], Line: ln, Severity: normSeverity(m[3]), Message: m[4], Tool: "compiler"}, true
		}
	}
	if m := bareRe.FindStringSubmatch(s); m != nil {
		return Diagnostic{Severity: normSeverity(m[1]), Message: m[2], Tool: "xcodebuild"}, true
	}
	return Diagnostic{}, false
}

// looksLikePath rejects prefixes that are clearly not file paths, such as
// "https" in URLs.
func looksLikePath(p string) bool {
	if strings.Contains(p, "://") || strings.HasSuffix(p, ":") {
		return false
	}
	return true
}

// Format renders diagnostics one per line.
func Format(ds []Diagnostic) string {
	var sb strings.Builder
	for _, d := range ds {
		fmt.Fprintln(&sb, d.String())
	}
	return sb.String()
}
