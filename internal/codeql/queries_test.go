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

// CodeQL has no per-query timeout, so a pathological rule cannot be abandoned
// while its suite-mates continue: the whole invocation dies and every rule's
// results go with it. Excluding the offender is the only lever, so the globs
// have to match the way someone would actually write them.
func TestExcludeQueries(t *testing.T) {
	pairs := []QueryPair{
		{Query: "/q/javascript/ql/src/codeql-suites/javascript-security-experimental.qls", Lang: "javascript"},
		{Query: "/q/javascript/ql/src/codeql-suites/javascript-security-extended.qls", Lang: "javascript"},
		{Query: "/q/javascript/ql/src/experimental/Security/DecompressionBombs.ql", Lang: "javascript"},
		{Query: "/q/python/ql/src/Variables/UnusedImport.ql", Lang: "python"},
	}

	cases := []struct {
		name    string
		globs   []string
		wantOut int
	}{
		{"exact base name", []string{"DecompressionBombs.ql"}, 1},
		{"suite glob", []string{"*-experimental.qls"}, 1},
		{"path substring", []string{"/experimental/"}, 1},
		{"several globs", []string{"*-experimental.qls", "DecompressionBombs.ql"}, 2},
		{"case insensitive", []string{"decompressionbombs.ql"}, 1},
		{"matches nothing", []string{"*.java"}, 0},
		{"no globs keeps everything", nil, 0},
	}

	for _, tc := range cases {
		kept, dropped := ExcludeQueries(pairs, tc.globs)
		if dropped != tc.wantOut {
			t.Errorf("%s: dropped %d, want %d", tc.name, dropped, tc.wantOut)
		}
		if len(kept) != len(pairs)-tc.wantOut {
			t.Errorf("%s: kept %d, want %d", tc.name, len(kept), len(pairs)-tc.wantOut)
		}
	}

	// A glob must not take the extended suite along with the experimental one.
	kept, _ := ExcludeQueries(pairs, []string{"*-experimental.qls"})
	for _, p := range kept {
		if filepath.Base(p.Query) == "javascript-security-experimental.qls" {
			t.Error("the experimental suite should have been dropped")
		}
	}
	found := false
	for _, p := range kept {
		if filepath.Base(p.Query) == "javascript-security-extended.qls" {
			found = true
		}
	}
	if !found {
		t.Error("*-experimental.qls must not drop javascript-security-extended.qls")
	}
}

// `codeql pack install` installs the dependencies of a pack, so it needs the
// directory holding that pack's qlpack.yml. Run anywhere else it reports "The
// directory is not a qlpack", which is why the bare call from the scan's
// working directory could never repair anything.
func TestPackRoot(t *testing.T) {
	root := t.TempDir()

	// The two real layouts: the CodeQL repo and the community packs.
	upstream := filepath.Join(root, "codeql", "javascript", "ql", "src")
	community := filepath.Join(root, "CodeQL-Community-Packs", "javascript", "src")
	for _, pack := range []string{upstream, community} {
		if err := os.MkdirAll(filepath.Join(pack, "suites"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pack, "qlpack.yml"), []byte("name: x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	upstreamSuite := filepath.Join(upstream, "suites", "javascript-audit.qls")
	communitySuite := filepath.Join(community, "suites", "javascript-audit.qls")
	for _, f := range []string{upstreamSuite, communitySuite} {
		if err := os.WriteFile(f, []byte("- queries: .\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if got := PackRoot(upstreamSuite); got != upstream {
		t.Errorf("PackRoot(upstream suite) = %q, want %q", got, upstream)
	}
	if got := PackRoot(communitySuite); got != community {
		t.Errorf("PackRoot(community suite) = %q, want %q", got, community)
	}
	// A directory resolves to itself when it is the pack.
	if got := PackRoot(upstream); got != upstream {
		t.Errorf("PackRoot(pack dir) = %q, want %q", got, upstream)
	}

	// A query with no qlpack.yml anywhere above it must say so rather than
	// hand back a directory that would fail the install.
	orphan := filepath.Join(root, "loose", "q.ql")
	if err := os.MkdirAll(filepath.Dir(orphan), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, []byte("select 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := PackRoot(orphan); got != "" {
		t.Errorf("PackRoot(orphan) = %q, want empty", got)
	}
}

func TestPackRootsDeduplicates(t *testing.T) {
	root := t.TempDir()
	pack := filepath.Join(root, "ql", "src")
	if err := os.MkdirAll(filepath.Join(pack, "suites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "qlpack.yml"), []byte("name: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var pairs []QueryPair
	for _, n := range []string{"a.qls", "b.qls", "c.qls"} {
		f := filepath.Join(pack, "suites", n)
		if err := os.WriteFile(f, []byte("- queries: .\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		pairs = append(pairs, QueryPair{Query: f, Lang: "javascript"})
	}
	pairs = append(pairs, QueryPair{Query: filepath.Join(root, "loose.ql"), Lang: "javascript"})

	roots, unresolved := PackRoots(pairs)
	if len(roots) != 1 || roots[0] != pack {
		t.Errorf("roots = %v, want one entry %q", roots, pack)
	}
	if len(unresolved) != 1 {
		t.Errorf("unresolved = %v, want the one loose query", unresolved)
	}
}
