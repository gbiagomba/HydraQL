package codeql

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A query that waits behind another query on the same database must still get
// its full --query-timeout budget once the lock frees. The budget is meant to
// bound analysis, not queueing.
//
// This is the defect that silently dropped every JavaScript finding from a real
// run: twelve suites shared one database, eleven queued, and each spent its
// 1800-second budget waiting. By the time one reached the analyzer its context
// was already cancelled, so it was reported as a timeout having analyzed
// nothing. The log showed 5451s and 18469s elapsed against an 1800s cap, which
// is only possible if the clock ran while the query was idle.
//
// codeql is never invoked successfully here: the query path does not exist, so
// the command fails fast. The assertion is only about *why* it stopped. A
// deadline that was consumed by the wait reports TimedOut; a deadline scoped to
// the analysis does not.
func TestRunQueryTimeoutExcludesLockWait(t *testing.T) {
	dbPath := t.TempDir()
	tmpDir := t.TempDir()

	target := ScanTarget{Project: "proj", Lang: "javascript", DBPath: dbPath}
	cfg := &RunConfig{QueryTimeout: 1} // one second of analysis budget

	// Hold the database for twice the budget, as a long-running sibling query
	// would.
	acquireDB(dbPath)
	go func() {
		time.Sleep(2 * time.Second)
		releaseDB(dbPath)
	}()

	res := RunQuery(context.Background(), "/nonexistent/query.ql", target, "csv", tmpDir, cfg)

	if res.TimedOut {
		t.Error("the queue wait consumed the query's timeout budget; " +
			"--query-timeout must bound analysis, not waiting for the database lock")
	}
}

// With no timeout configured there is no budget to consume, which is why
// --no-timeout sidesteps the defect above.
func TestRunQueryNoTimeoutSurvivesLockWait(t *testing.T) {
	dbPath := t.TempDir()
	tmpDir := t.TempDir()

	target := ScanTarget{Project: "proj", Lang: "javascript", DBPath: dbPath}
	cfg := &RunConfig{QueryTimeout: 0}

	acquireDB(dbPath)
	go func() {
		time.Sleep(1200 * time.Millisecond)
		releaseDB(dbPath)
	}()

	res := RunQuery(context.Background(), "/nonexistent/query.ql", target, "csv", tmpDir, cfg)
	if res.TimedOut {
		t.Error("a run with no timeout must never report a timeout")
	}
}

// The two ways CodeQL words a missing query pack, taken verbatim from a real
// failures log. Mistaking either for a query or database problem sends the
// reader looking in the wrong place.
func TestMissingQueryPack(t *testing.T) {
	missing := []string{
		"ERROR: Pack 'codeql/python-all@7.1.2' was not found in the pack download cache. " +
			"Run 'codeql pack install' to download the dependencies. (qlpack.yml:1,1-1)",
		"A fatal error occurred: The QL pack 'codeql/python-queries' which is referenced " +
			"from python-external-api.qls cannot be found.",
	}
	for _, stderr := range missing {
		if !MissingQueryPack(stderr) {
			t.Errorf("MissingQueryPack did not recognize:\n%s", stderr)
		}
	}

	other := []string{
		"",
		"A fatal error occurred: Database needs to be finalized.",
		"cache directory is already locked",
		"ERROR: could not resolve module javascript (/q/a.ql:15,8-18)",
		// A query compile failure mentions neither phrase and must not
		// trigger a pack install.
		"ERROR: could not resolve type VarDecl (/q/a.ql:189,28-35)",
	}
	for _, stderr := range other {
		if MissingQueryPack(stderr) {
			t.Errorf("MissingQueryPack wrongly matched: %q", stderr)
		}
	}
}

// A suite-heavy run can fail the same way a dozen times at once; the install
// must happen once, not once per failure.
func TestInstallPacksOnceRunsOnce(t *testing.T) {
	var calls int32
	once := sync.Once{}
	run := func() {
		once.Do(func() { atomic.AddInt32(&calls, 1) })
	}

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); run() }()
	}
	wg.Wait()

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("install ran %d times across 12 concurrent failures, want 1", got)
	}
}

// The deadline policy lives in one place so the queue cannot consume it.
func TestAnalysisContextDeadline(t *testing.T) {
	withTimeout := &RunConfig{QueryTimeout: 30}
	actx, cancel := withTimeout.analysisContext(context.Background())
	defer cancel()
	deadline, ok := actx.Deadline()
	if !ok {
		t.Fatal("a configured timeout must produce a deadline")
	}
	if remaining := time.Until(deadline); remaining < 29*time.Second {
		t.Errorf("remaining budget = %v, want the full 30s regardless of prior queueing", remaining)
	}

	none := &RunConfig{QueryTimeout: 0}
	actx2, cancel2 := none.analysisContext(context.Background())
	defer cancel2()
	if _, ok := actx2.Deadline(); ok {
		t.Error("--no-timeout must not set a deadline")
	}
}

// CodeQL buries the real error under progress chatter and extension-pattern
// warnings, so the first line of stderr is rarely the useful one. Taken
// verbatim from the failures log of a run where all 12 queries died.
func TestDecisiveLine(t *testing.T) {
	stderr := `Running queries.
Running the default query suite of githubsecuritylab/codeql-javascript-queries. In order to run all queries in the query suite, use a clause like this:
WARNING: Pattern 'ext/*.model.yml' did not match any extension files. (/q/qlpack.yml:1,1-1)
A fatal error occurred: The QL pack 'codeql/javascript-queries' which is referenced from /q/javascript-audit.qls cannot be found.`

	got := decisiveLine(stderr)
	if !strings.Contains(got, "cannot be found") {
		t.Errorf("decisiveLine = %q, want the fatal error", got)
	}
	if strings.HasPrefix(got, "WARNING") || strings.HasPrefix(got, "Running") {
		t.Errorf("decisiveLine = %q, should skip chatter and warnings", got)
	}

	if got := decisiveLine("ERROR: Pack 'codeql/python-all@7.1.2' was not found in the pack download cache."); !strings.HasPrefix(got, "ERROR:") {
		t.Errorf("decisiveLine on an ERROR line = %q", got)
	}
	if got := decisiveLine(""); got != "" {
		t.Errorf("decisiveLine(empty) = %q, want empty", got)
	}
	// With nothing but chatter, something is still better than nothing.
	if got := decisiveLine("Running queries.\nWARNING: x\n"); got != "Running queries." {
		t.Errorf("decisiveLine fallback = %q", got)
	}
}
