package codeql

import (
	"strings"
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
