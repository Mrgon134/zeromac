package cli

import (
	"flag"
	"fmt"
	"io"

	"github.com/Mrgon134/zeromac/internal/scaffold"
)

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func flagErr(fs *flag.FlagSet, err error) error {
	return usagef("%s: %v", fs.Name(), err)
}

func (a *app) cmdInit(args []string) error {
	fs := newFlagSet("init")
	bundleID := fs.String("bundle-id", "", "bundle identifier")
	teamID := fs.String("team-id", "", "Apple team id")
	minIOS := fs.String("min-ios", "17.0", "minimum iOS version")
	force := fs.Bool("force", false, "overwrite")

	// Allow flags before or after the app name.
	var name string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if len(arg) > 1 && arg[0] == '-' {
			flagArgs = append(flagArgs, arg)
			key := arg
			if k, _, ok := cutEq(arg); ok {
				key = k
			}
			switch key {
			case "--bundle-id", "-bundle-id", "--team-id", "-team-id", "--min-ios", "-min-ios":
				if key == arg && i+1 < len(args) {
					i++
					flagArgs = append(flagArgs, args[i])
				}
			}
			continue
		}
		if name != "" {
			return usagef("init: unexpected argument %q", arg)
		}
		name = arg
	}
	if err := fs.Parse(flagArgs); err != nil {
		return flagErr(fs, err)
	}
	if name == "" {
		return usagef("usage: zeromac init <AppName> [--bundle-id id] [--team-id id] [--min-ios 17.0] [--force]")
	}
	res, err := scaffold.Generate(scaffold.Options{
		Dir: a.g.Dir, AppName: name, BundleID: *bundleID, TeamID: *teamID, MinIOS: *minIOS, Force: *force,
	})
	if err != nil {
		return err
	}
	if a.g.JSON {
		a.emit(map[string]any{
			"ok": true, "command": "init", "dir": res.Dir, "app_name": res.AppName,
			"bundle_id": res.BundleID, "files": res.Files, "config": res.Config,
			"next_steps": []string{"git init && git add . && git commit -m \"Initial commit\"", "create a GitHub repository and push", "zeromac doctor", "zeromac signing setup", "zeromac build"},
		})
		return nil
	}
	fmt.Fprintf(a.stdout, "Created %s (%s) in %s\n\n", res.AppName, res.BundleID, res.Dir)
	for _, f := range res.Files {
		fmt.Fprintf(a.stdout, "  + %s\n", f)
	}
	fmt.Fprint(a.stdout, "\nNext steps:\n  1. git init && git add . && git commit -m \"Initial commit\"\n  2. Create a GitHub repository and push (the workflow must be on GitHub)\n  3. zeromac doctor\n  4. zeromac signing setup --key-id <id> --issuer-id <uuid> --key-path AuthKey.p8\n  5. zeromac build   then   zeromac ship\n")
	return nil
}

func cutEq(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '=' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}
