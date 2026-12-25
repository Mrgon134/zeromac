// Package cli implements the zeromac command-line interface.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// Version is the zeromac release version. Tagged release builds override it at
// link time:
//
//	-ldflags "-X github.com/Mrgon134/zeromac/internal/cli.Version=0.1.0"
var Version = "0.1.0"

// Exit codes.
const (
	ExitOK    = 0
	ExitFail  = 1
	ExitUsage = 2
)

// globals holds flags accepted by every command.
type globals struct {
	JSON    bool
	Dir     string
	Help    bool
	Version bool
}

type app struct {
	g      globals
	stdout io.Writer
	stderr io.Writer
	stdin  io.Reader
}

// usageError marks bad command-line usage (exit code 2).
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return &usageError{fmt.Sprintf(format, a...)} }

// Run executes the CLI and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	a := &app{stdout: stdout, stderr: stderr, stdin: stdin, g: globals{Dir: "."}}
	rest, err := a.extractGlobals(args)
	if err != nil {
		return a.fail("", err)
	}
	if a.g.Version {
		a.printVersion()
		return ExitOK
	}
	if len(rest) == 0 {
		if a.g.Help {
			a.printHelp("")
			return ExitOK
		}
		a.printHelp("")
		return ExitUsage
	}
	cmd := rest[0]
	cmdArgs := rest[1:]
	if cmd == "help" {
		topic := ""
		if len(cmdArgs) > 0 {
			topic = cmdArgs[0]
			if topic == "signing" && len(cmdArgs) > 1 {
				topic = "signing setup"
			}
		}
		a.printHelp(topic)
		return ExitOK
	}
	if cmd == "version" {
		a.printVersion()
		return ExitOK
	}
	if a.g.Help {
		topic := cmd
		if cmd == "signing" && len(cmdArgs) > 0 && cmdArgs[0] == "setup" {
			topic = "signing setup"
		}
		a.printHelp(topic)
		return ExitOK
	}

	switch cmd {
	case "init":
		err = a.cmdInit(cmdArgs)
	case "doctor":
		err = a.cmdDoctor(cmdArgs)
	case "signing":
		if len(cmdArgs) == 0 || cmdArgs[0] != "setup" {
			err = usagef("usage: zeromac signing setup [flags]")
		} else {
			err = a.cmdSigningSetup(cmdArgs[1:])
		}
	case "build":
		err = a.cmdRun(cmdArgs, "build")
	case "ship":
		err = a.cmdRun(cmdArgs, "ship")
	case "parse-log":
		err = a.cmdParseLog(cmdArgs)
	default:
		err = usagef("unknown command %q (run 'zeromac --help')", cmd)
	}
	if err != nil {
		return a.fail(cmd, err)
	}
	return ExitOK
}

// extractGlobals pulls global flags from anywhere in args, leaving the rest.
func (a *app) extractGlobals(args []string) ([]string, error) {
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		name, val, hasVal := arg, "", false
		if strings.HasPrefix(arg, "-") {
			if k, v, ok := strings.Cut(arg, "="); ok {
				name, val, hasVal = k, v, true
			}
		}
		switch name {
		case "--json":
			a.g.JSON = true
		case "--dir":
			if !hasVal {
				if i+1 >= len(args) {
					return nil, usagef("--dir requires a path")
				}
				i++
				val = args[i]
			}
			if val == "" {
				return nil, usagef("--dir requires a path")
			}
			a.g.Dir = val
		case "-h", "--help":
			a.g.Help = true
		case "-v", "--version":
			a.g.Version = true
		default:
			rest = append(rest, arg)
		}
	}
	abs, err := filepath.Abs(a.g.Dir)
	if err == nil {
		a.g.Dir = abs
	}
	return rest, nil
}

func (a *app) printVersion() {
	if a.g.JSON {
		a.emit(map[string]any{"ok": true, "name": "zeromac", "version": Version})
		return
	}
	fmt.Fprintf(a.stdout, "zeromac %s\n", Version)
}

func (a *app) emit(v any) {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func (a *app) fail(cmd string, err error) int {
	code := ExitFail
	var ue *usageError
	if errors.As(err, &ue) {
		code = ExitUsage
	}
	if a.g.JSON {
		out := map[string]any{"ok": false, "error": err.Error()}
		if cmd != "" {
			out["command"] = cmd
		}
		var de *detailsError
		if errors.As(err, &de) {
			for k, v := range de.details {
				out[k] = v
			}
		}
		a.emit(out)
	} else {
		fmt.Fprintf(a.stderr, "error: %s\n", err.Error())
	}
	return code
}

// detailsError attaches structured fields to a JSON error.
type detailsError struct {
	err     error
	details map[string]any
}

func (e *detailsError) Error() string { return e.err.Error() }
func (e *detailsError) Unwrap() error { return e.err }
