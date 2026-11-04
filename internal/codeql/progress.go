package codeql

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gbiagomba/hydraql/v2/internal/report"
)

// evalLineRe matches CodeQL's per-query progress, which it writes to stderr as
// "[12/25 eval 124ms] Evaluation done; ...". The denominator is how many rules
// the query path expands to.
var evalLineRe = regexp.MustCompile(`^\[(\d+)/(\d+) eval `)

// bqrsNameRe pulls the rule name out of an eval line, which ends with the
// results file it just wrote:
//
//	[1/25 eval 124ms] Evaluation done; writing results to
//	codeql/javascript-queries/Expressions/BitwiseSignCheck.bqrs.
//
// Only completions carry a name, so this identifies the rule *before* the one
// a run is currently stuck on. That is still far more useful than naming only
// the suite, which is all a timeout used to report.
var bqrsNameRe = regexp.MustCompile(`([^/\\ ]+)\.bqrs`)

// Progress tracks how many of a run's rules have been evaluated.
//
// The count comes from two sources that have to agree. CodeQL reports each
// rule as it finishes, but it skips that line for a query whose results are
// already cached, so counting lines alone drifts low on a re-run. Each job
// therefore reconciles to its full rule count when it finishes, which keeps the
// total honest even when nothing was evaluated at all.
type Progress struct {
	enabled bool
	redraw  bool // overwrite one line, rather than appending
	fancy   bool

	totalRules int
	totalJobs  int
	start      time.Time

	mu       sync.Mutex
	done     int
	doneJobs int
	running  int
	jobSeen  map[string]int    // job -> rules counted so far
	jobTotal map[string]int    // job -> rules it expands to
	jobRule  map[string]string // job -> last completed rule name

	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// NewProgress builds a tracker. totalRules may be zero when the rule counts
// could not be resolved, in which case the display falls back to queries.
func NewProgress(totalJobs, totalRules int, enabled, verbose bool) *Progress {
	return &Progress{
		enabled:    enabled,
		redraw:     !verbose && isTerminal(os.Stderr),
		fancy:      isTerminal(os.Stderr),
		totalRules: totalRules,
		totalJobs:  totalJobs,
		start:      time.Now(),
		jobSeen:    map[string]int{},
		jobTotal:   map[string]int{},
		jobRule:    map[string]string{},
		stop:       make(chan struct{}),
	}
}

// isTerminal reports whether a file is attached to a character device, which
// is a good enough proxy for a terminal without taking a dependency.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// StartJob marks a job as actively analyzing, as opposed to queued behind the
// per-database lock. Without this the progress line cannot show that most of a
// run is waiting, which is how a queueing pathology stays invisible.
func (p *Progress) StartJob() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.running++
	p.mu.Unlock()
}

// SetJobRules records how many rules a job is expected to run.
func (p *Progress) SetJobRules(job string, rules int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.jobTotal[job] = rules
}

// observe records that a job has reached rule n of total, and which rule it
// just finished.
func (p *Progress) observe(job string, n, total int, rule string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if total > 0 {
		p.jobTotal[job] = total
	}
	if rule != "" {
		p.jobRule[job] = rule
	}
	if n > p.jobSeen[job] {
		p.done += n - p.jobSeen[job]
		p.jobSeen[job] = n
	}
}

// LastRule reports how far a job got and the last rule it finished, for a
// timeout message that names something actionable.
func (p *Progress) LastRule(job string) (rule string, position, total int) {
	if p == nil {
		return "", 0, 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.jobRule[job], p.jobSeen[job], p.jobTotal[job]
}

// FinishJob reconciles a job to its full rule count, covering the rules CodeQL
// skipped reporting because their results were cached.
func (p *Progress) FinishJob(job string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.doneJobs++
	if p.running > 0 {
		p.running--
	}
	if total, ok := p.jobTotal[job]; ok && total > p.jobSeen[job] {
		p.done += total - p.jobSeen[job]
		p.jobSeen[job] = total
	}
}

// Writer returns an io.Writer that watches one job's CodeQL stderr for rule
// progress. Everything written passes through untouched.
func (p *Progress) Writer(job string) *ProgressWriter {
	return &ProgressWriter{progress: p, job: job}
}

// ProgressWriter scans CodeQL's stderr for per-rule progress. It is an
// io.Writer so it can sit in an io.MultiWriter beside the error buffer.
type ProgressWriter struct {
	progress *Progress
	job      string
	partial  []byte
}

func (w *ProgressWriter) Write(b []byte) (int, error) {
	if w.progress == nil {
		return len(b), nil
	}
	w.partial = append(w.partial, b...)
	for {
		idx := strings.IndexByte(string(w.partial), '\n')
		if idx < 0 {
			break
		}
		line := string(w.partial[:idx])
		w.partial = w.partial[idx+1:]
		if m := evalLineRe.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			total, _ := strconv.Atoi(m[2])
			rule := ""
			if nm := bqrsNameRe.FindStringSubmatch(line); nm != nil {
				rule = nm[1]
			}
			w.progress.observe(w.job, n, total, rule)
		}
	}
	// Do not let a pathological line grow without bound.
	if len(w.partial) > 64*1024 {
		w.partial = w.partial[:0]
	}
	return len(b), nil
}

// Start begins rendering until Stop is called.
func (p *Progress) Start() {
	if p == nil || !p.enabled {
		return
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		interval := 2 * time.Second
		if !p.redraw {
			interval = 30 * time.Second // a scrolling log does not want chatter
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-p.stop:
				p.clear()
				return
			case <-ticker.C:
				p.render()
			}
		}
	}()
}

// Stop ends rendering.
//
// It is safe to call more than once and from several goroutines: main stops the
// tracker both through a defer, which covers early exits, and explicitly before
// the summary prints, and the signal handler can reach it as well. An unguarded
// close panicked with "close of closed channel" on the second call, after the
// reports had already been written, so a finished run exited as a crash.
func (p *Progress) Stop() {
	if p == nil || !p.enabled {
		return
	}
	p.stopOnce.Do(func() {
		close(p.stop)
		p.wg.Wait()
	})
}

func (p *Progress) clear() {
	if p.redraw {
		fmt.Fprintf(os.Stderr, "\r%s\r", strings.Repeat(" ", 100))
	}
}

func (p *Progress) render() {
	p.mu.Lock()
	done, doneJobs, running := p.done, p.doneJobs, p.running
	p.mu.Unlock()

	elapsed := time.Since(p.start)
	line := p.format(done, doneJobs, elapsed)
	if queued := p.totalJobs - doneJobs - running; queued > 0 || running > 0 {
		line += fmt.Sprintf(" · %d running, %d queued", running, queued)
	}
	if p.redraw {
		fmt.Fprintf(os.Stderr, "\r%-100s", line)
		return
	}
	fmt.Fprintf(os.Stderr, "%s\n", line)
}

func (p *Progress) format(done, doneJobs int, elapsed time.Duration) string {
	var b strings.Builder

	if p.totalRules > 0 {
		pct := float64(done) / float64(p.totalRules)
		if pct > 1 {
			pct = 1
		}
		if p.fancy {
			const width = 24
			filled := int(pct * width)
			b.WriteString(report.Cyan)
			b.WriteString("[")
			b.WriteString(strings.Repeat("█", filled))
			b.WriteString(strings.Repeat("░", width-filled))
			b.WriteString("]")
			b.WriteString(report.Reset)
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "%3.0f%% %d/%d rules", pct*100, done, p.totalRules)
		if eta := estimate(pct, elapsed); eta != "" {
			fmt.Fprintf(&b, " · eta %s", eta)
		}
	} else {
		fmt.Fprintf(&b, "%d rules", done)
	}

	fmt.Fprintf(&b, " · %d/%d queries · %s elapsed", doneJobs, p.totalJobs, short(elapsed))
	return b.String()
}

// estimate projects the remaining time from the rate so far. It stays quiet
// until enough has completed for the projection to mean anything.
func estimate(pct float64, elapsed time.Duration) string {
	if pct < 0.02 || pct >= 1 {
		return ""
	}
	remaining := time.Duration(float64(elapsed) / pct * (1 - pct))
	return short(remaining)
}

func short(d time.Duration) string {
	d = d.Round(time.Second)
	if h := int(d.Hours()); h > 0 {
		return fmt.Sprintf("%dh%02dm", h, int(d.Minutes())%60)
	}
	if m := int(d.Minutes()); m > 0 {
		return fmt.Sprintf("%dm%02ds", m, int(d.Seconds())%60)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}
