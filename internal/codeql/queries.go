package codeql

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/gbiagomba/hydraql/v2/internal/report"
)

var importLangRe = regexp.MustCompile(`(?im)^\s*import\s+(java|javascript|python|cpp|swift|ruby|kotlin|typescript)\b`)

// kindRe reads the @kind metadata that decides which CodeQL writers a query
// can feed: graph queries work with --format=dot/dgml/graphtext, while
// problem and path-problem queries produce the alerts that csv and sarif show.
var kindRe = regexp.MustCompile(`(?im)^\s*\*?\s*@kind\s+([a-z-]+)`)

type QueryPair struct {
	Query string
	Lang  string
	Kind  string // @kind metadata: problem, path-problem, graph, or empty
}

// IsGraph reports whether the query feeds CodeQL's graph writers.
func (q QueryPair) IsGraph() bool { return q.Kind == "graph" }

// inferQueryMetadata reads a query's header once for both the language it
// imports and its @kind.
func inferQueryMetadata(queryPath string) (lang, kind string) {
	f, err := os.Open(queryPath)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	buf := make([]byte, 8000)
	n, _ := f.Read(buf)
	head := buf[:n]

	if m := importLangRe.FindSubmatch(head); m != nil {
		lang = LangAlias(string(m[1]))
	}
	if m := kindRe.FindSubmatch(head); m != nil {
		kind = strings.ToLower(string(m[1]))
	}
	return lang, kind
}

// CountRules asks CodeQL how many individual rules each query path expands to,
// so a run can report progress against rules rather than whole suites. A suite
// can hold a hundred queries, which makes suite-level progress nearly useless
// on a large database.
//
// The lookups run concurrently because each costs about a second, and a path
// that cannot be resolved simply counts as one rule rather than failing a run
// that would otherwise work.
func CountRules(paths []string, verbose bool) map[string]int {
	counts := map[string]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)

	for _, path := range paths {
		wg.Add(1)
		go func(path string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			out, err := exec.Command("codeql", "resolve", "queries", path).Output()
			n := 0
			if err == nil {
				for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
					if strings.TrimSpace(line) != "" {
						n++
					}
				}
			}
			if n == 0 {
				n = 1 // an unresolvable path still runs something
				if verbose && err != nil {
					fmt.Printf("%s⚠️  Could not count rules in %s: %v%s\n",
						report.Yellow, path, err, report.Reset)
				}
			}
			mu.Lock()
			counts[path] = n
			mu.Unlock()
		}(path)
	}
	wg.Wait()
	return counts
}

// CountGraphQueries reports how many gathered queries are @kind graph.
func CountGraphQueries(pairs []QueryPair) int {
	n := 0
	for _, p := range pairs {
		if p.IsGraph() {
			n++
		}
	}
	return n
}

// GatherQueries discovers all .ql/.qls files under queryDirs that match langs.
func GatherQueries(queryDirs, langs []string, suiteOnly, verbose bool) []QueryPair {
	langSet := map[string]bool{}
	for _, l := range langs {
		langSet[LangAlias(l)] = true
	}

	seen := map[string]bool{}
	var collected []string

	for _, qdir := range queryDirs {
		info, err := os.Stat(qdir)

		// A single .ql or .qls path is accepted as well as a directory.
		// Narrowing a run to one suite is the usual way to test a change
		// without waiting for a full sweep, and silently ignoring the path
		// made that impossible.
		if err == nil && !info.IsDir() {
			ext := strings.ToLower(filepath.Ext(qdir))
			if ext == ".ql" || ext == ".qls" {
				if !seen[qdir] {
					seen[qdir] = true
					collected = append(collected, qdir)
				}
				continue
			}
			fmt.Printf("%s⚠️  Not a query, suite or directory:%s %s\n", report.Yellow, report.Reset, qdir)
			continue
		}

		if err != nil || !info.IsDir() {
			if verbose {
				fmt.Printf("%s⚠️  Query dir does not exist:%s %s\n", report.Yellow, report.Reset, qdir)
			}
			continue
		}

		var suites []string
		_ = filepath.WalkDir(qdir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.HasSuffix(path, ".qls") {
				suites = append(suites, path)
			}
			return nil
		})

		if suiteOnly || len(suites) > 0 {
			if verbose && len(suites) > 0 {
				fmt.Printf("  • Preferring suites in %s (%d found)\n", qdir, len(suites))
			}
			for _, s := range suites {
				if !seen[s] {
					seen[s] = true
					collected = append(collected, s)
				}
			}
		} else {
			_ = filepath.WalkDir(qdir, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				if strings.HasSuffix(path, ".ql") || strings.HasSuffix(path, ".qls") {
					if !seen[path] {
						seen[path] = true
						collected = append(collected, path)
					}
				}
				return nil
			})
		}
	}

	sort.Strings(collected)

	var pairs []QueryPair
	for _, q := range collected {
		detected, kind := inferQueryMetadata(q)
		if detected != "" && langSet[detected] {
			pairs = append(pairs, QueryPair{Query: q, Lang: detected, Kind: kind})
			continue
		}
		// path-hint fallback: check if any lang appears in the path segments
		parts := strings.Split(filepath.ToSlash(q), "/")
		hinted := ""
		for _, part := range parts {
			p := strings.ToLower(part)
			if langSet[p] {
				hinted = p
				break
			}
		}
		if hinted != "" {
			pairs = append(pairs, QueryPair{Query: q, Lang: hinted, Kind: kind})
		} else if verbose {
			fmt.Printf("%s⚠️  Could not infer language for query:%s %s\n", report.Yellow, report.Reset, q)
		}
	}
	return pairs
}
