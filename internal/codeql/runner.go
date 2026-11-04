package codeql

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gbiagomba/hydraql/v2/internal/merge"
	"github.com/gbiagomba/hydraql/v2/internal/report"
)

// Per-DB serialization to prevent IMB cache lock races.
var (
	dbLocksMu sync.Mutex
	dbLocks   = map[string]chan struct{}{}
)

func getDBLock(dbPath string) chan struct{} {
	dbLocksMu.Lock()
	defer dbLocksMu.Unlock()
	if ch, ok := dbLocks[dbPath]; ok {
		return ch
	}
	ch := make(chan struct{}, 1)
	ch <- struct{}{} // one token = one concurrent user allowed
	dbLocks[dbPath] = ch
	return ch
}

func acquireDB(dbPath string) { <-getDBLock(dbPath) }
func releaseDB(dbPath string) { getDBLock(dbPath) <- struct{}{} }

// startProgress begins a progress line and returns a function that stops it,
// blocking until the line has been cleared. Without that handshake the clear
// sequence races the caller's next Printf and garbles the output.
func startProgress(label string) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		progressTicker(label, stop)
	}()
	return func() {
		close(stop)
		<-done
	}
}

func progressTicker(label string, stop <-chan struct{}) {
	start := time.Now()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			fmt.Fprintf(os.Stderr, "\r%s\r", strings.Repeat(" ", 72))
			return
		case <-ticker.C:
			elapsed := int(time.Since(start).Seconds())
			fmt.Fprintf(os.Stderr, "\r  ⏳ %s … %ds elapsed", label, elapsed)
		}
	}
}

// RunConfig holds per-query execution options.
type RunConfig struct {
	Verbose          bool
	Fancy            bool
	DryRun           bool
	QueryTimeout     int // seconds; 0 = no timeout
	AutoFinalizeDB   bool
	UnlockCache      bool
	CheckLockProcess bool
	KillLockProcess  bool
	SeverityFilter   string
	StrictSeverity   bool
	Progress         *Progress

	// Externals are already-validated "pred=file.csv" pairs, forwarded to
	// `database analyze --external`. Queries that declare an `external`
	// predicate cannot evaluate without them.
	Externals []string

	// CodeQLThreads and CodeQLRAM are CodeQL's own evaluation limits, passed
	// as -j and -M. CodeQL defaults to a single evaluation thread, so without
	// these one analysis uses one core no matter how many the machine has.
	// Zero means "let CodeQL decide".
	CodeQLThreads int
	CodeQLRAM     int
}

// Running CodeQL commands, so they can be stopped when HydraQL is signalled.
//
// v2.11.0 made a cancelled *query* kill its process group, but nothing covered
// HydraQL itself being killed: SIGINT or SIGTERM ended the parent and left the
// codeql shell wrapper and its JVM reparented to init, running forever. One
// such orphan was found still burning a core 12.5 hours after the run that
// spawned it had been killed, and every retry added another.
var (
	childMu  sync.Mutex
	children = map[int]*exec.Cmd{}
	childSeq int
)

func registerChild(cmd *exec.Cmd) int {
	childMu.Lock()
	defer childMu.Unlock()
	childSeq++
	children[childSeq] = cmd
	return childSeq
}

func unregisterChild(id int) {
	childMu.Lock()
	defer childMu.Unlock()
	delete(children, id)
}

// KillAllChildren stops every running CodeQL process group and reports how
// many it signalled. SIGKILL on HydraQL cannot be trapped, so that case still
// orphans; everything catchable is covered.
func KillAllChildren() int {
	childMu.Lock()
	running := make([]*exec.Cmd, 0, len(children))
	for _, cmd := range children {
		running = append(running, cmd)
	}
	children = map[int]*exec.Cmd{}
	childMu.Unlock()

	killed := 0
	for _, cmd := range running {
		if err := killProcessTree(cmd); err == nil {
			killed++
		}
	}
	return killed
}

// packInstalled records which pack roots have already had an install
// attempted, so a dozen concurrent failures in one pack trigger one install.
var (
	packInstallMu sync.Mutex
	packInstalled = map[string]bool{}
)

// decisiveLine picks the line of a CodeQL failure worth showing. CodeQL
// prefaces real errors with progress chatter and extension-pattern warnings,
// so the first line is rarely the useful one.
func decisiveLine(stderr string) string {
	var fallback string
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "WARNING") {
			continue
		}
		if strings.HasPrefix(line, "A fatal error occurred:") || strings.HasPrefix(line, "ERROR:") {
			return line
		}
		if fallback == "" {
			fallback = line
		}
	}
	return fallback
}

// MissingQueryPack reports whether a failure was a missing query pack rather
// than a problem with the query or the database. CodeQL words this two ways
// depending on where resolution failed.
func MissingQueryPack(stderr string) bool {
	return strings.Contains(stderr, "was not found in the pack download cache") ||
		(strings.Contains(stderr, "QL pack") && strings.Contains(stderr, "cannot be found"))
}

// InstallPack installs one query pack's dependencies, at most once per root
// per process. It reports whether the pack is now believed usable.
//
// The directory matters: `codeql pack install` installs the dependencies of a
// pack, so it has to run against the directory holding that pack's
// qlpack.yml. Running it bare from the scan's working directory, as this used
// to, always failed with "The directory is not a qlpack", which meant the
// recovery path could never actually recover anything.
func InstallPack(root string, verbose bool) bool {
	if root == "" {
		return false
	}

	packInstallMu.Lock()
	already := packInstalled[root]
	packInstalled[root] = true
	packInstallMu.Unlock()
	if already {
		return true // a sibling query already triggered this one
	}

	fmt.Printf("   installing query pack %s …\n", root)
	cmd := exec.Command("codeql", "pack", "install", root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Printf("%s⚠️  codeql pack install %s failed%s\n", report.Yellow, root, report.Reset)
		text := string(out)
		fmt.Printf("%s", text[:min(len(text), 600)])
		return false
	}
	fmt.Printf("   ✅ installed %s\n", root)
	return true
}

// analysisContext returns the context one analysis attempt runs under.
// --query-timeout bounds analysis only, so the deadline starts here rather than
// when the query was queued.
func (c *RunConfig) analysisContext(parent context.Context) (context.Context, context.CancelFunc) {
	if c.QueryTimeout > 0 {
		return context.WithTimeout(parent, time.Duration(c.QueryTimeout)*time.Second)
	}
	return context.WithCancel(parent)
}

// QueryResult is the output of a single RunQuery call.
type QueryResult struct {
	Project      string
	CodeQLFormat string
	OutFile      string
	Findings     int
	TimedOut     bool
	Failed       bool

	// Error is the first decisive line of a failure, so a run can report the
	// cause on screen instead of only in hydraql_failures.log.
	Error string
}

// RunQuery executes one CodeQL query with timeout, progress ticker, and retry.
func RunQuery(ctx context.Context, query string, target ScanTarget, codeqlFormat, tmpDir string, cfg *RunConfig) QueryResult {
	lang, dbPath := target.Lang, target.DBPath

	// The project belongs in the temp filename: without it, two projects'
	// results for the same query would overwrite each other in tmpDir.
	stem := strings.TrimSuffix(filepath.Base(query), filepath.Ext(query))
	parts := []string{stem}
	if target.Project != "" {
		parts = append(parts, sanitizeName(target.Project))
	}
	parts = append(parts, lang)
	base := strings.Join(parts, "_")
	outFile := filepath.Join(tmpDir, base)
	if ext := TempExt(codeqlFormat); ext != "" {
		outFile += "." + ext
	}
	label := fmt.Sprintf("[%s] %s", target.Label(), filepath.Base(query))

	if cfg.Fancy {
		fmt.Printf("%s🌐 %s%s\n", report.Cyan, label, report.Reset)
	}

	// --dry-run must not analyze. Only the build phase honored it before, so a
	// dry run still executed every query, which on a large database is an
	// expensive surprise rather than a preview.
	if cfg.DryRun {
		fmt.Printf("  [dry-run] codeql database analyze %s --format %s --output %s %s\n",
			dbPath, codeqlFormat, outFile, query)
		return QueryResult{Project: target.Project, CodeQLFormat: codeqlFormat}
	}

	jobKey := outFile // unique per query, target and pass
	defer cfg.Progress.FinishJob(jobKey)

	var stopProgress func()
	if cfg.Progress != nil && cfg.Progress.enabled {
		stopProgress = func() {} // the shared progress line replaces the per-query ticker
	} else {
		stopProgress = startProgress(label)
	}
	tStart := time.Now()

	result := func() QueryResult {
		// Queries on one database are serialized, because CodeQL's own IMB
		// cache locking does not permit two analyzers at once. That wait must
		// happen before the deadline is set: --query-timeout is a budget for
		// analysis, and a query that spends it queueing is killed on arrival
		// having analyzed nothing. Twelve suites sharing one database once lost
		// every finding to exactly that.
		acquireDB(dbPath)
		defer releaseDB(dbPath)
		queued := time.Since(tStart)
		cfg.Progress.StartJob()

		// Pre-query lock sweep
		HandleCacheLocks(dbPath, cfg.UnlockCache, cfg.CheckLockProcess, cfg.KillLockProcess, cfg.Verbose)

		// Each attempt gets its own deadline. A retry after a finalize or a
		// lock sweep is fresh work, so it should not inherit a partly spent
		// budget.
		analysis := time.Duration(0)
		attempt := func() (bool, string, bool) {
			actx, cancel := cfg.analysisContext(ctx)
			defer cancel()
			start := time.Now()
			ok, stderr, timedOut := analyzeOnce(actx, query, dbPath, codeqlFormat, outFile, cfg)
			analysis = time.Since(start)
			return ok, stderr, timedOut
		}

		reportTimeout := func() QueryResult {
			// Naming the suite alone is not actionable when it holds a hundred
			// rules; say how far it got and what it had just finished, so the
			// offending rule can be excluded.
			detail := ""
			if rule, pos, total := cfg.Progress.LastRule(jobKey); total > 0 {
				detail = fmt.Sprintf(" reached rule %d/%d", pos, total)
				if rule != "" {
					detail += fmt.Sprintf(", last completed %s", rule)
				}
			}
			appendLog("hydraql_failures.log", fmt.Sprintf(
				"TIMEOUT after %ds of analysis (%ds queued):%s: %s on %s\n",
				int(analysis.Seconds()), int(queued.Seconds()), detail, query, lang))
			if cfg.Fancy {
				fmt.Printf("\n%s⏱  Timed out after %ds of analysis:%s %s\n",
					report.Yellow, int(analysis.Seconds()), report.Reset, filepath.Base(query))
			} else {
				fmt.Printf("TIMEOUT after %ds of analysis: %s\n", int(analysis.Seconds()), label)
			}
			if detail != "" {
				fmt.Printf("   %s; exclude a slow rule with --exclude-query\n", strings.TrimSpace(detail))
			}
			return QueryResult{TimedOut: true}
		}

		ok, stderr, timedOut := attempt()

		if timedOut {
			return reportTimeout()
		}

		if !ok {
			retried := false
			if strings.Contains(stderr, "needs to be finalized") && cfg.AutoFinalizeDB && !cfg.DryRun {
				fmt.Printf("  ↻ Finalizing %s DB (auto) due to analyze error, then retry…\n", lang)
				FinalizeDB(dbPath, cfg.Verbose)
				HandleCacheLocks(dbPath, cfg.UnlockCache, cfg.CheckLockProcess, cfg.KillLockProcess, cfg.Verbose)
				retried = true
			}
			if strings.Contains(stderr, "cache directory is already locked") ||
				strings.Contains(stderr, "OverlappingFileLockException") {
				fmt.Printf("  ↻ Clearing IMB locks for %s DB, then retry…\n", lang)
				DeleteLocks(dbPath, cfg.Verbose)
				retried = true
			}
			if MissingQueryPack(stderr) {
				root := PackRoot(query)
				if root == "" {
					fmt.Printf("%s⚠️  %s needs a query pack, but no qlpack.yml was found above it%s\n",
						report.Yellow, filepath.Base(query), report.Reset)
				} else {
					fmt.Printf("  ↻ Query pack missing for %s\n", filepath.Base(query))
					if InstallPack(root, cfg.Verbose) {
						retried = true
					}
				}
			}
			if retried {
				time.Sleep(250 * time.Millisecond)
				ok, stderr, timedOut = attempt()
				if timedOut {
					return reportTimeout()
				}
			}
		}

		if !ok {
			appendLog("hydraql_failures.log", fmt.Sprintf("FAIL %s on %s:\n%s\n", query, lang, stderr))
			if cfg.Verbose {
				fmt.Printf("%s❌ Query failed:%s %s\n", report.Red, report.Reset, query)
				tail := stderr
				if len(tail) > 600 {
					tail = tail[:600] + "..."
				}
				fmt.Println(tail)
			}
			return QueryResult{Failed: true, Error: decisiveLine(stderr)}
		}

		if _, err := os.Stat(outFile); os.IsNotExist(err) {
			return QueryResult{Failed: true}
		}

		findings := countFindings(outFile, codeqlFormat, cfg.SeverityFilter, cfg.StrictSeverity)
		return QueryResult{OutFile: outFile, Findings: findings}
	}()

	stopProgress()
	result.Project = target.Project
	result.CodeQLFormat = codeqlFormat
	return result
}

func analyzeOnce(ctx context.Context, query, dbPath, format, outFile string, cfg *RunConfig) (ok bool, stderr string, timedOut bool) {
	jobKey := outFile
	args := []string{"database", "analyze", dbPath, "--format", format, "--output", outFile}
	if cfg.CodeQLThreads > 0 {
		args = append(args, fmt.Sprintf("--threads=%d", cfg.CodeQLThreads))
	}
	if cfg.CodeQLRAM > 0 {
		args = append(args, fmt.Sprintf("--ram=%d", cfg.CodeQLRAM))
	}
	for _, ext := range cfg.Externals {
		args = append(args, "--external="+ext)
	}
	args = append(args, query)

	cmd := exec.CommandContext(ctx, "codeql", args...)

	// A timeout has to actually stop the work. The codeql launcher forks a JVM
	// instead of exec'ing it, so cancelling the context killed only the shell:
	// the JVM kept running and kept the stderr pipe open, so Wait blocked until
	// it finished anyway. A 120-second budget was observed returning after 240
	// and 499 seconds for that reason. Killing the process group stops the JVM
	// too, and WaitDelay bounds the wait if anything still holds a pipe.
	setProcessGroup(cmd)
	cmd.Cancel = func() error { return killProcessTree(cmd) }
	cmd.WaitDelay = 15 * time.Second

	if verbose := cfg.Verbose; verbose {
		fmt.Printf("   cmd: %s\n", strings.Join(cmd.Args, " "))
	}
	var stderrBuf bytes.Buffer
	if cfg.Progress != nil {
		cmd.Stderr = io.MultiWriter(&stderrBuf, cfg.Progress.Writer(jobKey))
	} else {
		cmd.Stderr = &stderrBuf
	}

	// Start and Wait rather than Run, so the process is registered for cleanup
	// while it is alive.
	if err := cmd.Start(); err != nil {
		return false, err.Error(), false
	}
	id := registerChild(cmd)
	err := cmd.Wait()
	unregisterChild(id)

	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return false, "", true
		}
		return false, stderrBuf.String(), false
	}
	return true, "", false
}

func countFindings(path, codeqlFormat, severityFilter string, strict bool) int {
	switch {
	case IsGraphFormat(codeqlFormat):
		// Graph output describes a query's structure, not alerts, so there is
		// nothing to count.
		return 0
	case codeqlFormat == "csv":
		return merge.CountCSV(path, severityFilter, strict)
	default:
		return merge.CountSARIF(path, severityFilter, strict)
	}
}

func appendLog(logFile, msg string) {
	f, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(msg)
}
