package logparse

import (
	"strings"
	"testing"
)

func TestParseSwiftDiagnostics(t *testing.T) {
	log := `
2026-12-25T06:00:01.1234567Z [1mSwiftCompile normal arm64[0m
2026-12-25T06:00:02.000Z [31m/Users/runner/work/App/App/Sources/ContentView.swift:12:9: error: cannot find 'foo' in scope[0m
/Users/runner/work/App/App/Sources/ContentView.swift:12:9: error: cannot find 'foo' in scope
/Users/runner/work/App/App/Sources/ContentView.swift:14:5: warning: initialization of immutable value 'x' was never used
/Users/runner/work/App/App/Sources/ContentView.swift:12:9: note: did you mean 'for'?
/Users/runner/work/App/App/Sources/Old.swift:3: error: something without column
/Users/runner/work/App/App/Sources/Crash.swift:1:1: fatal error: failed to emit module
ld: warning: ignoring duplicate libraries: '-lc++'
ld: symbol(s) not found for architecture arm64
clang: error: linker command failed with exit code 1 (use -v to see invocation)
error: No signing certificate "iOS Distribution" found
##[error]/Users/runner/work/App/App/Sources/ContentView.swift:12:9: error: cannot find 'foo' in scope
##[error]Process completed with exit code 65.
** BUILD FAILED **
`
	res := Parse(log)
	want := []string{
		"/Users/runner/work/App/App/Sources/ContentView.swift:12:9: error: cannot find 'foo' in scope",
		"/Users/runner/work/App/App/Sources/ContentView.swift:14:5: warning: initialization of immutable value 'x' was never used",
		"/Users/runner/work/App/App/Sources/ContentView.swift:12:9: note: did you mean 'for'?",
		"/Users/runner/work/App/App/Sources/Old.swift:3: error: something without column",
		"/Users/runner/work/App/App/Sources/Crash.swift:1:1: error: failed to emit module",
		"warning: ignoring duplicate libraries: '-lc++'",
		"error: symbol(s) not found for architecture arm64",
		"error: linker command failed with exit code 1 (use -v to see invocation)",
		"error: No signing certificate \"iOS Distribution\" found",
		"error: Process completed with exit code 65.",
		"error: BUILD FAILED",
	}
	var got []string
	for _, d := range res.Diagnostics {
		got = append(got, d.String())
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("diagnostics mismatch\n got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if res.Errors != 8 || res.Warnings != 2 || res.Notes != 1 {
		t.Fatalf("counts errors=%d warnings=%d notes=%d", res.Errors, res.Warnings, res.Notes)
	}
}

func TestParseIgnoresNoise(t *testing.T) {
	res := Parse("Build description signature: abc\nnote\nhttps://example.com/error: nope\nCompileSwift normal\n")
	if len(res.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", res.Diagnostics)
	}
}

func TestParseCRLFAndBOM(t *testing.T) {
	res := Parse("\ufeffSources/A.swift:1:2: error: bad\r\n")
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].File != "Sources/A.swift" || res.Diagnostics[0].Column != 2 {
		t.Fatalf("got %+v", res.Diagnostics)
	}
}

func TestStripANSI(t *testing.T) {
	if got := StripANSI("\x1b[31mred\x1b[0m"); got != "red" {
		t.Fatalf("got %q", got)
	}
}
