package codeql

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestProgressCountsEvalLines(t *testing.T) {
	p := NewProgress(2, 50, true, true)
	w := p.Writer("job1")

	// CodeQL reports compilation and evaluation with the same shape; only
	// evaluation means a rule actually ran.
	_, _ = w.Write([]byte("[3/25 comp 10s] Compiled /q/a.ql.\n"))
	if p.done != 0 {
		t.Errorf("compilation lines must not count as rules, got %d", p.done)
	}

	_, _ = w.Write([]byte("[1/25 eval 124ms] Evaluation done; writing results.\n"))
	_, _ = w.Write([]byte("[4/25 eval 20ms] Evaluation done; writing results.\n"))
	if p.done != 4 {
		t.Errorf("done = %d, want 4 (the counter follows the reported index)", p.done)
	}
	if p.jobTotal["job1"] != 25 {
		t.Errorf("job total = %d, want 25 from the denominator", p.jobTotal["job1"])
	}
}

// A line split across two writes must still be parsed.
func TestProgressHandlesSplitLines(t *testing.T) {
	p := NewProgress(1, 10, true, true)
	w := p.Writer("job")
	_, _ = w.Write([]byte("[7/10 ev"))
	_, _ = w.Write([]byte("al 5ms] Evaluation done.\n"))
	if p.done != 7 {
		t.Errorf("done = %d, want 7 across a split write", p.done)
	}
}

// CodeQL prints no eval line for a query whose results are cached, so counting
// lines alone drifts low. Finishing a job reconciles it to its full count.
func TestProgressFinishJobCoversCachedQueries(t *testing.T) {
	p := NewProgress(1, 25, true, true)
	p.SetJobRules("job", 25)
	w := p.Writer("job")
	_, _ = w.Write([]byte("[3/25 eval 1ms] Evaluation done.\n"))
	if p.done != 3 {
		t.Fatalf("done = %d, want 3", p.done)
	}

	p.FinishJob("job")
	if p.done != 25 {
		t.Errorf("done = %d, want 25 after reconciling the cached remainder", p.done)
	}
	if p.doneJobs != 1 {
		t.Errorf("doneJobs = %d, want 1", p.doneJobs)
	}
}

// A job that reports nothing at all, every query cached, still completes.
func TestProgressFullyCachedJob(t *testing.T) {
	p := NewProgress(1, 40, true, true)
	p.SetJobRules("job", 40)
	p.FinishJob("job")
	if p.done != 40 {
		t.Errorf("done = %d, want 40", p.done)
	}
}

func TestProgressNeverExceedsTotal(t *testing.T) {
	p := NewProgress(1, 10, true, true)
	p.SetJobRules("job", 10)
	w := p.Writer("job")
	_, _ = w.Write([]byte("[10/10 eval 1ms] done.\n"))
	p.FinishJob("job")

	line := p.format(p.done, p.doneJobs, time.Minute)
	if !strings.Contains(line, "100%") {
		t.Errorf("format = %q, want it to reach 100%%", line)
	}
	if !strings.Contains(line, "10/10 rules") {
		t.Errorf("format = %q, want the rule tally", line)
	}
}

// Without resolvable rule counts the display must still say something useful.
func TestProgressFormatWithoutRuleTotal(t *testing.T) {
	p := NewProgress(3, 0, true, true)
	line := p.format(0, 1, 90*time.Second)
	if strings.Contains(line, "%") {
		t.Errorf("format = %q, should not claim a percentage without a total", line)
	}
	if !strings.Contains(line, "1/3 queries") {
		t.Errorf("format = %q, want the query tally", line)
	}
}

func TestShortDuration(t *testing.T) {
	for in, want := range map[time.Duration]string{
		45 * time.Second:             "45s",
		90 * time.Second:             "1m30s",
		3*time.Hour + 25*time.Minute: "3h25m",
	} {
		if got := short(in); got != want {
			t.Errorf("short(%v) = %q, want %q", in, got, want)
		}
	}
}

// The estimate stays quiet until it would mean something.
func TestEstimate(t *testing.T) {
	if got := estimate(0.01, time.Minute); got != "" {
		t.Errorf("estimate too early = %q, want empty", got)
	}
	if got := estimate(1.0, time.Minute); got != "" {
		t.Errorf("estimate at completion = %q, want empty", got)
	}
	// Half done in 10 minutes projects roughly 10 more.
	if got := estimate(0.5, 10*time.Minute); got != "10m00s" {
		t.Errorf("estimate(0.5, 10m) = %q, want 10m00s", got)
	}
}

// A timeout that names only the suite is not actionable when the suite holds a
// hundred rules. CodeQL's eval lines carry the finished rule's results file, so
// the last completion gives a name and a position to act on.
func TestProgressLastRule(t *testing.T) {
	p := NewProgress(1, 126, true, true)
	w := p.Writer("job")

	_, _ = w.Write([]byte("[36/126 eval 2.1s] Evaluation done; writing results to " +
		"codeql/javascript-queries/experimental/Security/DecompressionBombs.bqrs.\n"))

	rule, pos, total := p.LastRule("job")
	if rule != "DecompressionBombs" {
		t.Errorf("rule = %q, want DecompressionBombs", rule)
	}
	if pos != 36 || total != 126 {
		t.Errorf("position = %d/%d, want 36/126", pos, total)
	}
}

// Compilation lines carry a .ql path rather than a .bqrs one and must not be
// mistaken for a completed rule.
func TestProgressLastRuleIgnoresCompileLines(t *testing.T) {
	p := NewProgress(1, 25, true, true)
	w := p.Writer("job")
	_, _ = w.Write([]byte("[7/25 comp 13.4s] Compiled /q/src/Expressions/BitwiseSignCheck.ql.\n"))

	rule, pos, _ := p.LastRule("job")
	if rule != "" || pos != 0 {
		t.Errorf("compile line produced rule=%q pos=%d, want empty", rule, pos)
	}
}

func TestProgressLastRuleNilSafe(t *testing.T) {
	var p *Progress
	if rule, pos, total := p.LastRule("job"); rule != "" || pos != 0 || total != 0 {
		t.Error("LastRule on a nil Progress must return zero values")
	}
}

// Stop must tolerate being called more than once. main has both a deferred
// Stop, covering early exits, and an explicit one before the summary prints, so
// a normal run calls it twice and the second close panicked:
//
//	panic: close of closed channel
//	  internal/codeql/progress.go:225 (*Progress).Stop
//	  cmd/hydraql/main.go:613         main.main
//
// The reports were already written by then, so nothing was lost, but the
// process exited non-zero and a finished run looked like a crash.
func TestProgressStopIsIdempotent(t *testing.T) {
	p := NewProgress(1, 10, true, true)
	p.Start()
	p.Stop()
	p.Stop() // this is the call that panicked
	p.Stop()
}

// Several goroutines racing to stop must be safe too, since a signal handler
// and the main path can both reach it.
func TestProgressStopConcurrent(t *testing.T) {
	p := NewProgress(1, 10, true, true)
	p.Start()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); p.Stop() }()
	}
	wg.Wait()
}

// A tracker that was never started must also be safe to stop.
func TestProgressStopWithoutStart(t *testing.T) {
	NewProgress(1, 10, true, true).Stop()
	NewProgress(1, 10, false, true).Stop() // disabled
	var nilProgress *Progress
	nilProgress.Stop()
}
