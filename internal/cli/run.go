package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/Mrgon134/zeromac/internal/asc"
	"github.com/Mrgon134/zeromac/internal/config"
	"github.com/Mrgon134/zeromac/internal/gh"
	"github.com/Mrgon134/zeromac/internal/logparse"
	"github.com/Mrgon134/zeromac/internal/project"
)

// buildNumberRe matches CFBundleVersion: one to three period-separated integers.
var buildNumberRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,2}$`)

func pollInterval() time.Duration {
	if v := os.Getenv("ZEROMAC_POLL_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 10 * time.Second
}

func (a *app) cmdRun(args []string, mode string) error {
	fs := newFlagSet(mode)
	defTimeout := 15 * time.Minute
	if mode == "ship" {
		defTimeout = 25 * time.Minute
	}
	refFlag := fs.String("ref", "", "")
	repoFlag := fs.String("repo", "", "")
	noWait := fs.Bool("no-wait", false, "")
	timeout := fs.Duration("timeout", defTimeout, "")
	buildNumber := fs.String("build-number", "", "")
	waitProc := fs.Duration("wait-processing", 0, "")
	if err := fs.Parse(args); err != nil {
		return flagErr(fs, err)
	}
	if fs.NArg() > 0 {
		return usagef("%s: unexpected argument %q", mode, fs.Arg(0))
	}
	if *timeout <= 0 {
		return usagef("--timeout must be positive")
	}

	cfg, err := config.Load(a.g.Dir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(a.g.Dir, filepath.FromSlash(cfg.WorkflowFile))); err != nil {
		return fmt.Errorf("workflow %s not found (run zeromac init)", cfg.WorkflowFile)
	}
	repo, _, err := a.resolveRepo(*repoFlag, cfg)
	if err != nil {
		return err
	}
	tok := gh.FindToken()
	if tok.Token == "" {
		return gh.ErrNoToken
	}
	ghc := gh.NewClient("", tok.Token)
	ref := a.resolveRef(*refFlag)

	var warnings []string
	if project.IsDirty(a.g.Dir) {
		warnings = append(warnings, "working tree has uncommitted changes; the runner builds what is pushed to "+ref)
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout+2*time.Minute)
	defer cancel()

	progress := func(format string, v ...any) {
		if !a.g.JSON {
			fmt.Fprintf(a.stderr, format+"\n", v...)
		}
	}

	inputs := map[string]string{"mode": mode}
	if *buildNumber != "" {
		if mode != "ship" {
			return usagef("--build-number is only valid for ship")
		}
		if !buildNumberRe.MatchString(*buildNumber) {
			return usagef("invalid --build-number %q: use one to three period-separated integers, e.g. 42 or 1.0.3", *buildNumber)
		}
		inputs["build_number"] = *buildNumber
	}

	dispatchedAt := time.Now()
	dr, err := ghc.DispatchWorkflow(ctx, repo, cfg.WorkflowFile, ref, inputs)
	if err != nil {
		return err
	}
	progress("Dispatched %s (mode=%s, ref=%s) on %s", cfg.WorkflowFile, mode, ref, repo)

	var run *gh.Run
	if dr.RunID != 0 {
		run, err = ghc.GetRun(ctx, repo, dr.RunID)
		if err != nil {
			return err
		}
	} else {
		deadline := time.Now().Add(90 * time.Second)
		for run == nil {
			run, err = ghc.FindDispatchedRun(ctx, repo, cfg.WorkflowFile, ref, dispatchedAt)
			if err != nil {
				return err
			}
			if run != nil || time.Now().After(deadline) {
				break
			}
			time.Sleep(pollInterval())
		}
	}

	result := map[string]any{
		"ok": true, "command": mode, "mode": mode, "repo": repo, "ref": ref,
		"workflow": cfg.WorkflowFile,
	}
	if len(warnings) > 0 {
		result["warnings"] = warnings
	}

	if run == nil {
		result["status"] = "dispatched"
		result["note"] = "workflow dispatched, but the run could not be located yet; check https://github.com/" + repo + "/actions"
		if *noWait {
			a.printRunResult(result, mode)
			return nil
		}
		return errors.New("workflow dispatched, but its run did not appear within 90s")
	}
	result["run_id"] = run.ID
	result["run_url"] = run.HTMLURL

	if *noWait {
		result["status"] = run.Status
		a.printRunResult(result, mode)
		return nil
	}

	deadline := time.Now().Add(*timeout)
	last := ""
	for run.Status != "completed" {
		if time.Now().After(deadline) {
			result["status"] = run.Status
			return &detailsError{err: fmt.Errorf("timed out after %s waiting for run %d (%s)", *timeout, run.ID, run.HTMLURL), details: result}
		}
		if run.Status != last {
			progress("Run %d: %s", run.ID, run.Status)
			last = run.Status
		}
		time.Sleep(pollInterval())
		run, err = ghc.GetRun(ctx, repo, run.ID)
		if err != nil {
			return err
		}
	}
	result["status"] = run.Status
	result["conclusion"] = run.Conclusion
	progress("Run %d completed: %s", run.ID, run.Conclusion)

	if run.Conclusion != "success" {
		diags := []logparse.Diagnostic{}
		logs, lerr := ghc.DownloadRunLogs(ctx, repo, run.ID)
		if lerr != nil {
			warnings = append(warnings, "could not download logs: "+lerr.Error())
		} else {
			parsed := logparse.Parse(logs)
			diags = parsed.Diagnostics
			result["errors"] = parsed.Errors
			result["warning_count"] = parsed.Warnings
		}
		result["ok"] = false
		result["diagnostics"] = diags
		if len(warnings) > 0 {
			result["warnings"] = warnings
		}
		if !a.g.JSON {
			for _, d := range diags {
				fmt.Fprintln(a.stdout, d.String())
			}
			fmt.Fprintf(a.stderr, "%s failed (%s): %s\n", mode, run.Conclusion, run.HTMLURL)
		}
		return &detailsError{err: fmt.Errorf("%s workflow concluded with %q", mode, run.Conclusion), details: result}
	}

	if mode == "ship" {
		a.reportTestFlight(ctx, cfg, result, *buildNumber, *waitProc, progress)
	}
	a.printRunResult(result, mode)
	return nil
}

func (a *app) printRunResult(result map[string]any, mode string) {
	if a.g.JSON {
		a.emit(result)
		return
	}
	if u, ok := result["run_url"].(string); ok && u != "" {
		fmt.Fprintf(a.stdout, "Run: %s\n", u)
	}
	if c, ok := result["conclusion"].(string); ok {
		fmt.Fprintf(a.stdout, "%s: %s\n", mode, c)
	} else if s, ok := result["status"].(string); ok {
		fmt.Fprintf(a.stdout, "%s: %s\n", mode, s)
	}
	if n, ok := result["note"].(string); ok {
		fmt.Fprintln(a.stdout, n)
	}
	if ws, ok := result["warnings"].([]string); ok {
		for _, w := range ws {
			fmt.Fprintf(a.stderr, "warning: %s\n", w)
		}
	}
	if tf, ok := result["testflight"].(map[string]any); ok {
		if st, ok := tf["processing_state"].(string); ok && st != "" {
			fmt.Fprintf(a.stdout, "TestFlight build %v: %s\n", tf["version"], st)
		}
		if l, ok := tf["url"].(string); ok && l != "" {
			fmt.Fprintf(a.stdout, "App Store Connect: %s\n", l)
		}
		if n, ok := tf["note"].(string); ok {
			fmt.Fprintln(a.stdout, n)
		}
	}
}

// reportTestFlight queries App Store Connect for recent builds of the app.
func (a *app) reportTestFlight(ctx context.Context, cfg *config.Config, result map[string]any, buildNumber string, wait time.Duration, progress func(string, ...any)) {
	tf := map[string]any{}
	result["testflight"] = tf
	creds, err := a.loadASC("", "", "")
	if err != nil || !creds.complete() {
		tf["note"] = "App Store Connect credentials not set locally (ASC_KEY_ID, ASC_ISSUER_ID, ASC_KEY_P8_PATH); skipping TestFlight processing status"
		return
	}
	key, err := asc.ParseP8(creds.KeyPEM)
	if err != nil {
		tf["note"] = "invalid App Store Connect key: " + err.Error()
		return
	}
	client := asc.NewClient("", creds.KeyID, creds.IssuerID, key)
	appRec, err := client.FindApp(ctx, cfg.BundleID)
	if err != nil {
		tf["note"] = "could not look up app: " + err.Error()
		return
	}
	if appRec == nil {
		tf["note"] = "no App Store Connect app record found for " + cfg.BundleID + "; create the app in App Store Connect (Apps > + > New App) before uploading"
		tf["url"] = "https://appstoreconnect.apple.com/apps"
		return
	}
	tf["app_id"] = appRec.ID
	tf["url"] = "https://appstoreconnect.apple.com/apps/" + appRec.ID + "/testflight/ios"

	deadline := time.Now().Add(wait)
	for {
		builds, err := client.ListBuilds(ctx, appRec.ID, 10)
		if err != nil {
			tf["note"] = "could not list builds: " + err.Error()
			return
		}
		var chosen *asc.Build
		for i := range builds {
			if buildNumber == "" || builds[i].Version == buildNumber {
				chosen = &builds[i]
				break
			}
		}
		if chosen != nil {
			tf["build_id"] = chosen.ID
			tf["version"] = chosen.Version
			tf["uploaded_date"] = chosen.UploadedDate
			tf["processing_state"] = chosen.ProcessingState
			if chosen.ProcessingState != "PROCESSING" || time.Now().After(deadline) {
				return
			}
		} else if time.Now().After(deadline) {
			tf["note"] = "upload finished, but the build is not visible in App Store Connect yet (processing can take several minutes)"
			return
		}
		progress("Waiting for App Store Connect processing...")
		select {
		case <-ctx.Done():
			return
		case <-time.After(pollInterval()):
		}
	}
}
