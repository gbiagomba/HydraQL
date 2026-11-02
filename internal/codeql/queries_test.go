package codeql

import (
	"os"
	"path/filepath"
	"testing"
)

// writeQuery creates a .ql file with the given metadata header.
func writeQuery(t *testing.T, dir, name, kind string) {
	t.Helper()
	body := "/**\n * @name Example\n"
	if kind != "" {
		body += " * @kind " + kind + "\n"
	}
	body += " */\n\nimport javascript\n\nselect 1\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGatherQueriesReadsKind(t *testing.T) {
	dir := t.TempDir()
	writeQuery(t, dir, "problem.ql", "problem")
	writeQuery(t, dir, "path.ql", "path-problem")
	writeQuery(t, dir, "graph.ql", "graph")
	writeQuery(t, dir, "nokind.ql", "")

	pairs := GatherQueries([]string{dir}, []string{"javascript"}, false, false)
	if len(pairs) != 4 {
		t.Fatalf("gathered %d queries, want 4", len(pairs))
	}

	byBase := map[string]QueryPair{}
	for _, p := range pairs {
		byBase[filepath.Base(p.Query)] = p
	}
	for name, want := range map[string]string{
		"problem.ql": "problem",
		"path.ql":    "path-problem",
		"graph.ql":   "graph",
		"nokind.ql":  "",
	} {
		if got := byBase[name].Kind; got != want {
			t.Errorf("%s Kind = %q, want %q", name, got, want)
		}
	}

	if !byBase["graph.ql"].IsGraph() {
		t.Error("graph.ql should report IsGraph")
	}
	if byBase["problem.ql"].IsGraph() {
		t.Error("problem.ql should not report IsGraph")
	}
	if got := CountGraphQueries(pairs); got != 1 {
		t.Errorf("CountGraphQueries = %d, want 1", got)
	}
}

// Narrowing a run to one suite is how a change gets tested without a full
// sweep, so --query-dir must accept a single .ql or .qls path and not only a
// directory. It used to skip files silently, reporting "No queries found".
func TestGatherQueriesAcceptsSingleFile(t *testing.T) {
	dir := t.TempDir()
	writeQuery(t, dir, "one.ql", "problem")
	writeQuery(t, dir, "two.ql", "problem")
	suite := filepath.Join(dir, "pack.qls")
	if err := os.WriteFile(suite, []byte("- queries: .\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A single .ql file.
	pairs := GatherQueries([]string{filepath.Join(dir, "one.ql")}, []string{"javascript"}, false, false)
	if len(pairs) != 1 || filepath.Base(pairs[0].Query) != "one.ql" {
		t.Fatalf("a single .ql path gathered %+v, want just one.ql", pairs)
	}

	// A single .qls suite. Language cannot be read from a suite's text, so the
	// path hint carries it; this only has to reach CodeQL, which expands it.
	suitePairs := GatherQueries([]string{suite}, []string{"javascript"}, false, false)
	if len(suitePairs) > 1 {
		t.Errorf("a single suite path gathered %d entries, want at most 1", len(suitePairs))
	}

	// A path that is neither is still rejected.
	notQuery := filepath.Join(dir, "README.md")
	if err := os.WriteFile(notQuery, []byte("docs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := GatherQueries([]string{notQuery}, []string{"javascript"}, false, false); len(got) != 0 {
		t.Errorf("a non-query file gathered %+v, want nothing", got)
	}
}
