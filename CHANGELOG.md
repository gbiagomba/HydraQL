# Changelog

All notable changes to **HydraQL** will be documented in this file.

## [2.12.1] - 2026-12-04
### Documentation
- **Added a Troubleshooting section to the README**, led by the failure that prompted it: a query checkout newer than the installed CodeQL CLI. Queries and the CLI ship together, so a checkout well ahead of the CLI uses library versions and data-extension schemas it cannot parse. One real instance had CLI 2.25.6 against a checkout 4,992 commits ahead whose newest tag was 2.27.6, and all 12 suites in the run failed, in two different ways:
  ```
  ERROR: Invalid data extension file: Cannot deserialize value of type ArrayNode from String value
  A fatal error occurred: The QL pack 'codeql/javascript-queries' ... cannot be found.
  ```
  The section gives the commands to measure the gap and both ways to close it, and covers missing pack dependencies, a single `.qls` whose language cannot be inferred from its path, and how to tell a slow rule from a stuck one.
- Clarified that `codeql pack install` installs a pack's **own** dependencies, so it cannot fetch a different pack that a suite merely references. That case is version alignment, not a missing dependency, and is worth distinguishing because the error text looks the same.

## [2.12.0] - 2026-12-04

Investigating a scan that appeared to hang on one rule for 11 hours. It was not
hung: `DecompressionBombs.ql`, from the 126-rule
`javascript-security-experimental.qls`, was pinned at 100% CPU in state R
against a 10,052,360-line database. It recurred on restart because it is
deterministic work on a deterministic database. Three defects found alongside it
were making it far worse, and two of them corrupt results.

### Fixed
- **Killing HydraQL orphaned its CodeQL processes.** v2.11.0 made a *cancelled query* kill its process group, but nothing covered HydraQL itself being signalled: SIGINT and SIGTERM ended the parent and left the `codeql` shell wrapper and its JVM reparented to init. One such orphan was found still consuming a full core **12.5 hours** after the run that spawned it had been killed, and every kill-and-retry cycle added another.

  Running commands are now registered, and a SIGINT or SIGTERM handler stops every process group before exiting. A second signal exits immediately so a slow cleanup cannot trap the user. Verified on a real scan: both signals report `↳ stopped 1 codeql process group(s)` and leave nothing behind. `kill -9` cannot be trapped and still orphans.
- **Two runs wrote the same temp files.** `tmpDir` was the fixed path `tmp_hydraql_output`, and per-query filenames derive only from query, project and language. A leftover process from a killed run therefore wrote the identical file as the live run, so whichever finished last silently won, and the merge step could read a file mid-write. Both the orphan above and the live run were observed targeting `tmp_hydraql_output/javascript-security-experimental_cqlDB_rca_javascript.sarif`.

  Each run now works in `tmp_hydraql_output/run-<pid>-<timestamp>/`, and leftover `run-*` directories are reported on startup as the visible trace of a killed run.

### Fixed
- **Every run ended in a panic.** `Progress.Stop` closed its channel unguarded while `main` called it twice, once through a defer covering early exits and once explicitly before the summary prints:
  ```
  panic: close of closed channel
    internal/codeql/progress.go:225 (*Progress).Stop
    cmd/hydraql/main.go:613         main.main
  ```
  The reports are written before the panic, so nothing was lost, but the process exited non-zero and a completed run looked like a crash. `Stop` is now guarded by a `sync.Once`, so any number of calls from any goroutine is safe.
- **`codeql pack install` never worked, in either place it was used.** Both the `--pack-install` flag and the missing-pack recovery added earlier in this release ran the command bare, from the scan's working directory:
  ```
  $ cd ~/Projects/.../tools/codeql && codeql pack install
  ERROR: The directory is not a qlpack.
  ```
  `codeql pack install [OPTIONS] -- [<dir>]` installs the dependencies of *a pack*, so it needs the directory holding that pack's `qlpack.yml`. Observed on a real run where all 12 queries failed on `The QL pack 'codeql/javascript-queries' ... cannot be found`: the recovery fired ten times and reported `codeql pack install failed` every time.

  A new `PackRoot` walks up from a query or suite to its nearest `qlpack.yml`, and installs run per distinct pack root, at most once each. A query with no `qlpack.yml` above it is reported rather than silently skipped. The `--pack-install` flag now resolves and installs the pack of every gathered query, which is what it always claimed to do; the defect was inherited from the original Python port.
- **A run where every query failed printed like a clean scan.** `QueryResult.Failed` was set per query and never read, and `report.Summary` had no field for it, so 12 of 12 failures produced `Total findings: 0`, a "No results" notice, three near-empty files, and exit status 0. The summary now carries a failure count, and a run with no successes names the first cause and exits non-zero:
  ```
  Total queries run:       12
  Failed queries:          12 (see hydraql_failures.log)
  Total findings:          0
  ✖ Every query failed; the reports are empty.
     First cause: A fatal error occurred: The QL pack 'codeql/javascript-queries' ... cannot be found
  ```
  A partially successful run still exits zero, so existing use is unaffected.

### Added
- **`--codeql-threads` and `--codeql-ram`**, passed to CodeQL as `-j` and `-M` on both `database analyze` and `database create`. Nothing previously passed them, so CodeQL used its default of a single evaluation thread: on a 16-core machine running two databases, 2 cores were busy and 14 idle.

  Threads default to cores divided by concurrent databases. Measured on a 16,369-line database with the 203-rule `javascript-security-and-quality` suite, running 8 threads with a cold compile cache against 1 thread with a warm one, so the comparison favours the single-threaded case: **48s versus 92s**, with identical findings. The real gain is larger than the 1.9x that measurement shows.
- **`--exclude-query`**, a repeatable glob matched against each query's path and base name. CodeQL has no per-query timeout (its only resource options are `--threads`, `--ram` and `--max-disk-cache`), so one pathological rule cannot be abandoned while its suite-mates continue: the whole invocation is killed and every rule's results are lost. Excluding the offender is the only lever available.
  ```bash
  --exclude-query '*-experimental.qls'
  --exclude-query 'DecompressionBombs.ql'
  ```
  A glob that matches nothing says so, rather than silently changing nothing.
- **`make install` and `make uninstall`.** Installs the binary built from the working tree into `$GOBIN` (falling back to `$GOPATH/bin`), so it lands where `go install` would have put it and is already on `PATH`. `INSTALL_DIR=` overrides the destination, an unwritable destination prints the `sudo` form rather than a raw error, and the target checks what `hydraql` resolves to afterwards and warns when another copy shadows the one just installed. This avoids `go install ...@latest` quietly serving the previous release for a few minutes after a tag is pushed, which happened twice during this session's releases.
- **Timeouts name a rule and a position, not just the suite.** Diagnosing the run above required reading the process table and CodeQL's own logs, because the message named only the suite. The progress parser already reads CodeQL's stderr, so the last completed rule is now recorded and reported: `reached rule 37/126, last completed DecompressionBombs`, with a pointer to `--exclude-query`.

## [2.11.0] - 2026-11-02
### Fixed
- **`--query-timeout` was consumed by queueing, which silently dropped every finding for a language.** A run over a 10,052,360-line JavaScript database and a Python one returned 28,452 findings, all Python and not one JavaScript or TypeScript, with no error at the top level. `hydraql_failures.log` held 12 TIMEOUT entries, exactly the 12 JavaScript suites, reporting 5451s and 18469s elapsed against the `--query-timeout 1800` that was set.

  Overrunning a cap by 10x is not possible by running too long, only by waiting. The deadline was created before `acquireDB`, which serializes queries per database because CodeQL's IMB cache locking admits one analyzer at a time. One suite analyzed while eleven queued, each spending its budget idle, and each was cancelled the moment it reached the analyzer, having examined nothing. The reported elapsed measured the wait rather than the work.

  The deadline is now created after the database lock is held, so it bounds analysis only. Each retry after a finalize or a lock sweep gets a fresh budget, since that is new work. Timeout messages report analysis time and queue time separately, so the log says which actually ran long.

  The defect predates the Go rewrite: the per-database lock arrived in 1.7.2 and the per-query timeout in 1.8.0, and the interaction has been latent since. It only turns fatal when one database has many queries, which is what a suite-heavy run against a large codebase looks like.

  Verified on the database that exposed it: one JavaScript suite now returns **776 findings** where the previous run returned none.
- **A timeout never actually stopped CodeQL.** Fixing the deadline revealed this: a 120-second budget was observed returning after 240 and 499 seconds of "analysis". The `codeql` launcher is a shell script that *forks* a JVM rather than exec'ing it, so cancelling the context killed only the shell. The JVM kept running, kept the inherited stderr pipe open, and `Wait` blocked until it finished of its own accord, which is also why the machine stayed busy after a query was declared timed out.

  Analyze and build commands now run in their own process group, which is signalled as a whole on cancellation, with a `WaitDelay` bounding the wait if anything still holds a pipe. Process groups are POSIX-only, so the Windows build keeps a direct kill plus the same `WaitDelay` (`internal/codeql/proc_unix.go`, `internal/codeql/proc_windows.go`).
- **`--query-dir` silently ignored a single query or suite file.** Only directories were accepted, so narrowing a run to one `.qls` to test something reported "No queries found" rather than explaining itself. A `.ql` or `.qls` path is now accepted directly, and any other file type is reported instead of skipped.

### Changed
- **Work is scheduled per database rather than as a flat fan-out.** A worker slot used to be taken before the database lock, so a blocked job held a thread while waiting. Real parallelism was capped at the database count regardless of `--threads`, and the surplus workers did nothing but burn deadlines. Each database now has one worker running its own queue in order, and `--threads` bounds how many databases run at once, which is the only parallelism the lock permits. When `--threads` exceeds the database count, the run says so rather than implying the extra threads help.
- The progress line shows how many queries are running versus queued, so a queueing backlog is visible rather than silent.

### Added
- **Missing query packs are installed and the query retried.** Six Python suites in the same run failed with `Pack 'codeql/python-all@7.1.2' was not found in the pack download cache` and `The QL pack 'codeql/python-queries' ... cannot be found`. Both phrasings are now recognized, `codeql pack install` runs once per process (guarded, so a dozen concurrent failures do not trigger a dozen installs), and the query is retried. This joins the existing recoveries for an unfinalized database and for IMB cache locks; `--pack-install` keeps its meaning as the up-front opt-in.

## [2.10.0] - 2026-10-30
### Added
- **Rule-level progress.** A long run previously showed only a per-query elapsed ticker, which says little when one `.qls` suite can hold a hundred rules and take half an hour. Progress is now reported against individual rules:

  ```
  [*] 2062 rules across 26 query runs
  [███████░░░░░░░░░░░░░░░░]  31% 639/2062 rules · eta 48m12s · 8/26 queries · 21m30s elapsed
  ```

  The total comes from `codeql resolve queries` per distinct query path, run concurrently so resolving 26 suites takes about seven seconds. Completion is read from the `[N/M eval ...]` lines CodeQL writes to stderr as each rule finishes.

  Those two sources have to agree, because CodeQL prints no evaluation line for a query whose results are already cached; counting lines alone drifts low on a re-run, and a fully cached job would report nothing at all. Each job therefore reconciles to its full rule count when it finishes, so the tally stays honest either way.

  On a terminal the line redraws in place every two seconds; under `--verbose`, or when output is redirected, it prints a plain line every thirty seconds instead of fighting the log. `--no-progress` turns it off, and `--dry-run` reports the rule total without running anything.

## [2.9.1] - 2026-10-30
### Fixed
- **`--dry-run` ran the entire scan.** The flag is documented as "List actions without running CodeQL" and the build phase honored it, but the scan phase never did: `DryRun` was read in exactly one place, to gate a finalize retry, so every query executed for real. Previewing a run was therefore as expensive as performing it, and on a large database that is an expensive surprise rather than a preview. The defect predates the Go rewrite and is present in the legacy Python implementation too.

  `RunQuery` now prints the `codeql database analyze` invocation and returns without analyzing, and a dry run reports the plan and exits before merging rather than writing empty report files into the working directory.

  Measured against a 10,052,360-line JavaScript database plus a Python one and 113 query suites: previewing now takes 2 seconds and reports 26 analyze calls across 2 databases.

## [2.9.0] - 2026-10-23
### Added
- **Nested symlinks are followed instead of only reported.** 2.8.0 warned that CodeQL cannot see symlinked directories inside a source root; a warning still left the user to split the run by hand. Each one now becomes a project of its own, named after its path within the root (`hz/nimbus-editor` becomes `hz-nimbus-editor`), so a single `--source-dir .` reaches everything. Links resolving inside the same root, and repeats of a target already covered, are skipped. `--no-follow-nested-symlinks` restores the warn-only behavior.
- **Only languages a project actually contains are requested.** Each source root is walked once, recording both its nested symlinks and which requested languages have source present, keyed off file extension (with `.ts` and `.tsx` counting toward `javascript`, matching CodeQL's extractor). Requesting a language a tree has none of costs a full extraction attempt, and for a compiled language it also runs the build command somewhere that cannot satisfy it. `--all-langs` requests everything regardless.

  The walk skips excluded directories, dot-directories and existing databases, never follows symlinks, and stops after two million entries; a truncated scan keeps every requested language, since absence was never established.

  Together these turn one real invocation over five languages from 18 create calls, most of which could only fail, into 7 that can all succeed: the top-level tree builds javascript and python as a cluster plus java and swift with their bound build commands, while four symlinked TypeScript packages each build javascript alone.

## [2.8.1] - 2026-10-23
### Fixed
- **The build summary contradicted itself.** A cluster create exits non-zero when any one of its languages fails, so a failed create does not mean nothing was produced. `AllCreatesFailed` was set from the exit codes alone, which printed `✅ javascript ready` directly above `✖ Every codeql database create call failed`. It now also requires that the salvage pass found nothing usable.
- **An absent language was blamed on the build command.** A package with no Python in it reported "python extracted no code" and advised supplying a build command that invokes a compiler, which is wrong twice over for an interpreted language. Empty languages are now split by whether they need a build: a compiled language gets the build-command advice, while an interpreted one reports "no python source found in this tree" and suggests dropping it from `--langs`.

## [2.8.0] - 2026-10-23
### Added
- **Nested symlinks are now reported.** HydraQL resolves the source root it hands to CodeQL, but CodeQL does not follow symlinks found *inside* that root and reports no error for them. A tree whose code sits behind nested links therefore produces a database that looks healthy and is missing most of the source.

  Found in a real run: a project whose `hz/` directory held four symlinks into a separate monorepo built a JavaScript database containing 110 files of CodeQL's own bundled externs, 66 from one real subtree, 7 from another, and **zero** from `hz`, leaving 185 TypeScript files unanalyzed with no warning anywhere. `du` reported `hz` as 0B and `find` reported no `.ts` files, because neither follows symlinks either, so nothing about the tree made the gap visible.

  Each source root is now scanned up to three directory levels for symlinks that resolve to directories, and every one is listed with its target, along with how to include it. Only directory entries are read, never file contents, so the check stays cheap on a large tree. Excluded directories, dot-directories, and symlinks to plain files are ignored.

### Changed
- **Languages that share a build command are clustered again.** 2.7.0 created every language separately as soon as any command was language-bound, which rescanned the source once per language. At most one group can use `--db-cluster` and it has to run first, because a cluster `--overwrite` destroys the sibling language directories under its root while a per-language `--overwrite` leaves them intact (both measured against CodeQL 2.25.6). The largest shareable group now takes the cluster and only command-bound languages are created individually, so a four-language build with two bound commands costs three source scans instead of four.
- The run header states how many create calls and source scans the request costs.

## [2.7.1] - 2026-10-23
### Fixed
- **Per-language builds failed for every language.** A cluster create targets the db-root and makes that directory itself, but a per-language create targets `<db-root>/<lang>` and requires the db-root to already exist. Only the db-root's *parent* was being created, so each language died on `A fatal error occurred: Cannot create database at .../cqlDB_src/javascript because .../cqlDB_src does not exist`. Every multi-group build was affected, which is every use of a language-bound `--build-command`. The directory that must exist is now chosen by the invocation shape.
- **A failed create was reported as a build-command problem.** With no database created at all, the summary still said "extracted no code" and advised checking that the build command compiles, which points at the wrong cause. A run where every create failed now says so and refers to the error and `hydraql_failures.log`. The "No language databases found" warning during salvage is also demoted to verbose, since it is redundant when nothing was created.

## [2.7.0] - 2026-10-23
### Fixed
- **A partially built cluster is no longer thrown away.** CodeQL finalizes a `--db-cluster` as one step at the end, so a single language failing there leaves *every* language unfinalized and without its `db-*` directory, even languages whose extraction completed. HydraQL returned on the non-zero exit without finalizing anything and exited with "No databases were built successfully".

  A real run over a 26G monorepo requested five languages; JavaScript (183 TRAP files, 41M) and Python (206 TRAP files, 35M) had extracted completely and were discarded. Finalizing per language now recovers them: a copy of that JavaScript database finalizes cleanly and scans to 9 findings, while the C/C++ one still fails, which is the behavior this change relies on.

  HydraQL now finalizes each language regardless of the create exit code, classifies each requested language with `DBStructureOK`, reports which are ready and which extracted nothing, and fails a project only when no language is usable. `--allow-missing-db` is finally honored by the build phase, not just by detection.

### Added
- **Per-language build commands.** `--build-command` accepts an optional language prefix, so a tree that builds differently per language can be expressed in one run:
  ```bash
  --build-command java="./build.sh build-android" \
  --build-command swift="./build.sh build-ios"
  ```
  A value counts as per-language only when the text before the first `=` is a known language name with no whitespace, so a global command like `make CC=gcc` keeps its meaning. `kotlin=` resolves to java through `LangAlias`.

  Languages sharing a command list are built together in one `--db-cluster` invocation, exactly as before. When commands differ, each language is created on its own instead, because `--overwrite` against a cluster root destroys its sibling language directories: tested directly, a single-language cluster create with `--overwrite` left the sibling as an empty 4K directory that CodeQL then called "not a recognized CodeQL database". The per-language path costs one source scan per language, and the run says so when it takes that route.

### Changed
- `BuildDatabases` returns `[]BuildOutcome` with the per-language result for each project, rather than the list of projects that fully succeeded.

## [2.6.0] - 2026-10-23
### Added
- **`--external predicate=file.csv`**, forwarded to `codeql database analyze --external`. Repeat it for several predicates. A query declaring an extensional predicate cannot evaluate without one: `printAst.ql` fails with `The query depends on an extensional predicate selectedSourceFile which has not been defined`. The value is validated before any analysis starts, so a malformed pair, a missing file, or a directory given in place of a CSV is reported in a second rather than once per query. A leading `~` is expanded.

### Fixed
- **Graph formats wrote nothing.** `codeql database analyze --format=dot` treats `--output` as a *directory* and fills it with one file per graph, namespaced by rule id (`js/print-ast.dot`). HydraQL named a `.dot` file instead, so collecting the output failed with `read tmp_hydraql_output/printAst_proj_javascript.dot: is a directory` and no graph output was ever produced. Graph passes now name a directory, and the collection step copies whole trees so the rule namespacing survives and separate queries cannot collide.

  Verified end to end: `-o dot --external selectedSourceFile=<file>` now produces `HydraQL_output-<timestamp>-dot/printAst_proj_javascript/js/print-ast.dot`, byte-for-byte identical to a direct `codeql database analyze` invocation with the same arguments.
- Graph passes no longer attempt to count findings, since graph output describes a query's structure rather than alerts.
- `cleanTmp` removes the temp directory recursively; a graph pass leaves directories behind, not just files.

## [2.5.0] - 2026-10-23
### Changed
- **`-o all` is now a single CodeQL pass.** CodeQL runs once with `--format=sarif-latest`, and the CSV and JSON reports are reshaped from that SARIF instead of costing their own analysis. In 2.4.0 this took two passes.

  The CSV reconstruction is byte-for-byte identical to CodeQL's own writer. It was validated by running the same 95 queries over the same database both ways and diffing: 63 findings, no differences. Five conventions had to be reproduced to get there, each found by diffing rather than from documentation: `fullDescription` is used in preference to `properties.description` because CodeQL normalizes whitespace in the former and leaves multi-line `@description` text raw in the latter; paths are root-anchored with a leading `/`; SARIF's exclusive `endColumn` becomes inclusive; `startColumn` and `endLine` are restored from the SARIF defaults (1, and equal to `startLine`) when omitted; and message links are rewritten from SARIF's `[text](id)` into `[["text"|"relative:///path:line:col:line:col"]]` resolved through `relatedLocations`.

### Added
- **Raw CodeQL format passthrough.** Naming a CodeQL format sends that exact value to `codeql database analyze --format`:
  - `csv` runs CodeQL's own CSV writer in its own pass, so `-o csv` is unchanged from 2.4.0 and is not the reshaped output.
  - `sarif-latest` and `sarifv2.1.0` are forwarded as given and still merge, because HydraQL understands the SARIF 2.1.0 they produce. CodeQL records the spelling in `semmle.formatSpecifier`.
  - `dot`, `dgml`, and `graphtext` cannot be merged, since each describes one query's graph with no schema for combining several. Their per-query files are collected into `HydraQL_output-<timestamp>-<format>/` exactly as CodeQL wrote them.
- **Query `@kind` is now read** alongside the imported language, from the same single header read. Each pass only runs the queries its writer accepts: graph formats get `@kind graph` queries, and csv/json/sarif get `problem` and `path-problem` queries. Previously a graph query under a SARIF pass would simply fail and be logged.
- **Formats CodeQL no longer supports are rejected before any work starts**, naming the CLI version that removed them: `sarifv1` and `sarifv2` (removed in 2.8.2) and `lgtm` (removed in 2.23.5). CodeQL's own `--help` still advertises all three, and the CLI only rejects them once per query. A graph format requested with no `@kind graph` queries available is likewise refused up front rather than failing on every query.

## [2.4.0] - 2026-10-23
### Added
- **`--output-format` accepts several formats**, comma-separated, with `all` as a shorthand for `csv,json,sarif`. Each writes its own `HydraQL_output-<timestamp>.<ext>`, sharing one timestamp, and the run header reports how many CodeQL passes the request costs.

  `codeql database analyze --format` takes a single value, so the formats are grouped by the CodeQL pass that feeds them. JSON is reshaped from SARIF, so `json,sarif` costs one pass; CSV needs its own, so `all` costs two. The summary counts the first requested format, since every pass finds the same results.

  CSV is deliberately **not** derived from SARIF. Testing the two against each other over 68 findings turned up five classes of divergence: CodeQL's CSV writer normalizes whitespace in multi-line `@description` blocks, anchors paths with a leading `/`, converts SARIF's exclusive `endColumn` to an inclusive one, restores the `startColumn`/`endLine` values SARIF omits at their defaults, and rewrites message links from SARIF's `[text](index)` into its own `[["text"|"relative:///path:line:col:line:col"]]` form against `relatedLocations`. Reproducing all of that would be reimplementing CodeQL's CSV writer against undocumented conventions, so the second pass is the honest cost.

### Changed
- `RunQuery` takes the CodeQL format for the pass it is running, and `QueryResult` records it, so each report merges only the files written in its own format. `RunConfig.OutputFormat` is gone.

## [2.3.0] - 2026-10-23
### Added
- **`--build-command`**: the passthrough for `codeql database create --command`, needed by compiled languages (Java/Kotlin, C/C++, C#, Swift, Go). Repeat the flag for several commands; they are forwarded in order. It is a string array rather than a comma-split list, so a command containing a comma survives intact.
- **`--build-mode`**: passthrough for `codeql database create --build-mode`, accepting `none`, `autobuild`, or `manual`. Specifying a build command already implies manual mode, so the two are rarely needed together. An unknown mode, and the contradictory `--build-mode none` with a `--build-command`, are both rejected before any work starts.
- `BUILD_COMMAND` and `BUILD_MODE` Makefile variables.
- Both options also apply to the single-language `--auto-init-db` path, not just the cluster build.

### Fixed
- **`--source-dir .` produced a project named `project`.** The name was taken from the basename of the literal argument, which is empty for `.`, so it fell through to the generic fallback. Names are now derived from the resolved absolute path, making `--source-dir .` name the database after the directory it points at.

## [2.2.0] - 2026-10-23
### Added
- **One-stop build and scan** (`-b` / `--build-root`, `--source-dir`): HydraQL now creates the CodeQL databases it scans. For each project source directory it runs `codeql database create --db-cluster`, finalizes every language database in the cluster, then scans the result. This replaces the manual `codeql database create` and `codeql database finalize` shell loops.
- **Symlink resolution for source roots**, on by default. Every component of a source root is resolved with `filepath.EvalSymlinks` before CodeQL sees it. Pointing CodeQL at a directory of symlinks otherwise makes it follow them and extract their common ancestor: a tree of four symlinks into a monorepo produced a single database of 10,052,360 lines rooted at the monorepo, where resolving each link first produces four databases of 3k to 16k lines. Disable with `--no-resolve-symlinks`.
- **Multi-database scanning.** A run now fans out across every database under `--db-root` instead of one database per language. Three layouts are recognized: flat `<db-root>/<lang>/`, a single database at `<db-root>/`, and per-project `<db-root>/<project>/<lang>/`.
- **Project attribution in every output format**: a leading `Project` column in CSV, a `project` key per JSON record, and `automationDetails.id` plus `properties.hydraql.project` on each SARIF run so GitHub Code Scanning can tell runs apart.
- Per-project findings breakdown and a database count in the run summary.
- New flags: `--db-prefix`, `--exclude`, `--build-only`, `--rebuild-db`, `--no-resolve-symlinks`, `--build-timeout`, and `-B` / `--build-threads`.

### Fixed
- **`-o sarif` and `-o json` never worked.** Both passed their own name to `codeql database analyze --format`, which accepts neither: `Invalid value for option '--format': expected one of [CSV, csv, SARIFLATEST, sarif-latest, ...] but was 'sarif'`. Every query failed and every run reported zero findings. HydraQL now requests `sarif-latest` for both and derives the JSON records from the SARIF, adding flattened `ruleId`, `severity`, `messageText`, `path`, and `startLine` fields. An unknown `--output-format` is now rejected up front instead of silently falling through to SARIF. The same defect is present in the legacy Python implementation.
- **CSV merge dropped the first finding of every query.** `codeql database analyze --format=csv` emits bare data rows with no header, which is why the column names are hardcoded in this repo, but the merge and count paths both skipped row index 0. A header row is now detected by content rather than position.
- **Languages are deduplicated before database creation.** CodeQL resolves `typescript` to the `javascript` extractor and has no separate `typescript` language, so `--language=javascript,typescript --db-cluster` risked extracting the same files twice into two sibling directories.
- **`-X main.version` had no effect.** The Makefile injects the version at link time, but `version` was a `const`, which `-X` cannot patch. It is now a `var`.
- **`make run NO_PACK=1` passed `--no-pack-install`, a flag that exists in neither implementation**, so the run died on an unrecognized argument. Replaced with `PACK_INSTALL=1`, matching the opt-in `--pack-install` the CLI actually has.
- **Makefile paths containing spaces were split into separate arguments.** Path variables are now quoted at the use site, and the `LANGS` / `QUERY_DIRS` defaults no longer carry embedded quotes. The default `QUERY_DIRS` also no longer points at a nonexistent `~/Git/CQL`.
- Progress ticker output no longer races the next log line; stopping the ticker waits for the line to be cleared.
- `FinalizeDB` also treats "already been finalized" as success, matching the other phrasing CodeQL uses.
- **A multi-language cluster no longer needs `--allow-missing-db`.** `database create --db-cluster --language=javascript,python` against a JavaScript-only tree warns ("CodeQL detected code written in JavaScript/TypeScript ... but not any written in Python"), exits 0, and leaves an empty `python/` directory. Detection counted that as a finalize failure and aborted the run. A cluster language directory with no `db-*` subdir is now skipped quietly.
- **A missing Docker Hub credential failed the whole tag run.** The login step ran unconditionally on tags, so without `DOCKER_USERNAME` / `DOCKER_PASSWORD` it died on "Username and password required" and marked the run red even though the GitHub Release had published correctly. Docker Hub publishing is now detected and skipped with a notice annotation, and the image is still built and verified either way.
- **GitHub Releases had no release notes.** The CI step read the changelog under its old filename, matched `## [v2.2.0]` against headings written as `## [2.2.0]`, and used an awk range whose start line also matched its end pattern, so extraction always produced nothing and fell back to the raw tag message. All three are fixed.

### Changed
- `codeql database create --db-cluster` refuses to create its parent directory, so `--db-root` is created before the first build.
- **Makefile now drives the Go binary.** Added `make scan`, `make scan-sarif`, `make scan-json`, `make scan-high`, `make all` (build then scan), `make build-db` (build only), and `make go-fmt`. Previously the only run targets were the legacy Python ones. Build-phase variables (`BUILD_ROOT`, `SOURCE_DIRS`, `DB_PREFIX`, `EXCLUDE`, `REBUILD_DB`, `RESOLVE_SYMLINKS`, `BUILD_TIMEOUT`, `BUILD_THREADS`) and `FORCE_UNREADY` are exposed.
- `.dockerignore` excludes `cqlDB*/` so a local database tree is not uploaded into the Docker build context, and the Dockerfile documents the mounts each mode needs.
- `CHANGELOD.MD` renamed to `CHANGELOG.md`.
- Internal API: `codeql.DetectDatabases` is replaced by `codeql.DetectTargets` returning `[]ScanTarget`, `codeql.RunQuery` takes a `ScanTarget`, the `merge.Merge*` functions take `[]merge.Input`, and `report.PrintSummary` takes a `report.Summary`.

## [2.1.6] - 2026-07-06
### Fixed
- **Panic in `readLockPID`**: `FindStringSubmatch` returns `nil` when no match; slicing `nil[1:]` panicked with "slice bounds out of range [1:0]". Triggered whenever a `.lock` file exists with empty or non-standard content. Guard added: only slice when `len(m) > 1`.

## [2.1.5] - 2026-07-06
### Fixed
- **`go install` now works**: Updated module path from `github.com/gbiagomba/hydraql` to `github.com/gbiagomba/hydraql/v2` per Go major-version convention. Without `/v2`, the Go toolchain ignored all v2.x.x tags and resolved `@latest` to v1.8.0 (Python, no `cmd/hydraql`).
  ```
  go install github.com/gbiagomba/hydraql/v2/cmd/hydraql@latest
  ```

## [2.1.4] - 2026-07-06
### Changed
- **Merged Docker CI jobs**: `Build Docker Image` + `Publish Docker Image` consolidated into a single `Docker` job. Branch pushes build only (no push); tag pushes build and push to Docker Hub.
- **Updated all GitHub Actions** to latest major versions: `actions/checkout` v4→v7, `actions/setup-go` v5→v6, `docker/setup-qemu-action` v3→v4, `docker/setup-buildx-action` v3→v4, `docker/login-action` v3→v4, `docker/build-push-action` v6→v7. Resolves Node.js 20 deprecation warnings.

## [2.1.3] - 2026-07-06
### Fixed
- **CI run backlog**: Added `concurrency` group to workflow — new branch pushes cancel any in-progress run for the same ref. Tag runs (`v*`) are never cancelled.
- **Stale tag runs**: `v2.1.1` and `v2.1.2` tags pointed to commits still containing `macos-13`; this tag is the first on a clean commit without it.

## [2.1.2] - 2026-07-06
### Fixed
- **Windows CI gofmt failure**: Windows git checks out files with CRLF by default; `gofmt` expects LF and flagged every `.go` file as unformatted. Added `.gitattributes` forcing `eol=lf` for `*.go`, `*.yml`, `*.sh`, and `Makefile`.

## [2.1.1] - 2026-07-06
### Fixed
- **Docker build 404**: `codeql-linux-arm64.zip` does not exist in any CodeQL CLI release. Removed the arch-aware switch; always download `codeql-linux64.zip`. Docker image is `linux/amd64` only (CodeQL has no Linux arm64 binary).
- **Docker arm64 platform removed** from `docker-build` and `publish-docker` CI jobs for the same reason.
### Changed
- **Go version**: `golang:1.21` → `golang:1.26-bookworm` in Dockerfile; `GO_VERSION` in workflow updated to `1.26`; `go.mod` updated to `go 1.26`.
- **CodeQL CLI version**: default `CODEQL_VERSION` updated `2.17.6` → `2.25.6` (latest).

## [2.1.0] - 2026-07-06
### Added
- **Short flags** via `pflag` (github.com/spf13/pflag): every flag now has a short single-character alias (`-d`/`--db-root`, `-l`/`--langs`, `-q`/`--query-dir`, `-F`/`--auto-finalize-db`, `-m`/`--allow-missing-db`, `-u`/`--unlock-cache`, `-c`/`--check-lock-process`, `-f`/`--fancy`, `-v`/`--verbose`, etc.). All existing long flags unchanged — fully backward compatible.
- **`--parallel` preserved** as a hidden alias for `--threads` to match existing command usage.
- **GitHub Actions CI/release workflow** (`.github/workflows/ci-release.yml`): build-test matrix (ubuntu/macos-13/macos-14/windows), cross-compile release job (`make build-all` → 6 binaries + sha256 checksums → GitHub Release), multi-arch Docker build/publish.
- **Go multi-stage Dockerfile**: `golang:1.21` builder + `debian:bookworm-slim` final; arch-aware CodeQL CLI install (amd64 `linux64`, arm64 `linux-arm64`); no Python runtime in image.
- **Updated `.dockerignore`**: excludes `dist/`, `legacy/`, build artifacts.

## [2.0.0] - 2026-07-06
### Added
- **Go rewrite**: HydraQL is now a single self-contained Go binary with no runtime dependencies.
  - `cmd/hydraql/main.go` — flag parsing, worker pool, orchestration
  - `internal/codeql/` — DB detection, query discovery, per-DB semaphore, per-query context timeout, progress ticker
  - `internal/merge/` — CSV/JSON/SARIF merging and severity filtering
  - `internal/report/` — ANSI color constants, ASCII chart
- **Cross-compiled binaries** via `make go-build-all` (6 targets: darwin/linux/windows × amd64/arm64)
- **`dist/` directory** — pre-built binaries land here; `make go-build` for native, `make go-build-all` for all platforms
- All v1.8.0 Python features are present: `--query-timeout`, `--no-timeout`, progress ticker, timed-out count in summary

### Changed
- Python implementation moved to `legacy/hydraql.py` (still functional, `make run` uses it)
- Install scripts (`install.sh`, `install.ps1`) moved to `legacy/`
- Makefile split into Go targets (`go-build`, `go-build-all`, `go-test`, `go-vet`, `go-clean`) and Python legacy targets

### Notes
- Go binary is the recommended production path going forward
- Python legacy version remains at v1.8.0 feature level

## [1.8.0] - 2026-07-06
### Added
- **Per-query timeout** (`--query-timeout <seconds>`, default 600s): CodeQL queries that exceed the limit are killed, logged to `hydraql_failures.log` as `TIMEOUT after Xs: <query> on <lang>`, and skipped — the scan continues without them.
- **`--no-timeout` flag**: Disables the per-query timeout entirely for cases where long runtimes are expected (e.g., large suites on massive codebases).
- **Real-time progress ticker**: A background thread prints elapsed time every 5 seconds (`⏳ [lang] query.ql … Xs elapsed`) to stderr during query execution, making it easy to distinguish a slow query from a hung one.
- **Timed-out query count in summary**: The final summary now reports how many queries timed out, with a hint to increase `--query-timeout` or use `--no-timeout`.

## [1.7.2] - 2025-09-04
### Added
- Per-DB concurrency control: HydraQL runs queries **sequentially per DB** to avoid IMB cache contention while still running different DBs in parallel.
- Finalize/lock smart retry: if a query fails with “needs to be finalized” or IMB lock contention, HydraQL will auto-fix (finalize/unlock) and **retry once**.

### Changed
- Lock handling now runs **right before each query** (in addition to discovery), ensuring stale locks created between discovery and analyze are removed.
- With `--auto-finalize-db`, HydraQL now runs `codeql database finalize <db>` **unconditionally** for each DB (idempotent), rather than relying on metadata heuristics.

### Fixed
- Some finalized-but-empty/“no source code seen” DBs caused analyze attempts. These are skipped by default unless `--force-scan-unready` is provided.

## [1.7.1] - 2025-09-04
### Added
- `--pack-install` (opt-in) to run `codeql pack install` before scanning.
- Aggressive, **recursive** `.lock` deletion with chmod/truncate/rename fallbacks.
- Re-check locks after `--auto-finalize-db`.

### Changed
- Pack install is **off by default** (previously on by default).

## [1.7.0] - 2025-08-30
### Added
- IMB cache lock handling flags:
  - `--unlock-cache` to delete stale `.lock` files.
  - `--check-lock-process` to read/inspect PID in lock file.
  - `--kill-lock-process` to `kill -9` the PID found in the lock (use with caution).
- DB readiness automation:
  - `--auto-finalize-db` to automatically finalize unfinalized DBs.
  - `--auto-init-db` + `--source-root <path>` to create missing DBs.
- Empty/unusable DB detection (finalized but “no source code seen” cases):
  - Skip such DBs **by default** with a new heuristic.
  - Override with `--force-scan-unready`.
- `--suite-only` to run only `.qls` suites.
- Auto **suite preference**: if `.qls` exists in a query directory, prefer suites there.
- `--verbose` for detailed command logs and error tails.

### Changed
- `codeql pack install` now runs **by default** (disable with `--no-pack-install`).
- Severity filtering supports **strict** (`--strict-severity`) vs **loose** (default mapping `error→CRITICAL`, `warning→HIGH`, `note→MEDIUM`, plus substring).
- Per-query finding counts for **CSV, JSON, SARIF**.
- CSV merge always writes the fixed header:  
  `Name,Description,Severity,Message,Path,Start line,Start column,End line,End column`.

### Fixed
- Parallel runs now surface failures in `hydraql_failures.log` and summarize them.
- Query discovery robust to repeated `--query-dir` and comma-separated inputs.
- Typescript/JavaScript DB aliasing honored (`typescript → javascript`).

## [1.6.0] - 2025-08-29
### Added
- ASCII summary chart and fancy colored output.
- Severity filtering across CSV/JSON/SARIF merges.

### Fixed
- Guaranteed CSV headers even when there are no findings.

## [1.5.0] - 2025-08-28
### Added
- Initial Python port “HydraQL” with parallel query execution.
- Multi query dirs, language aliasing, DB preflight checks (presence/finalized), pack install.
- Output formats: CSV, JSON, SARIF.

## [1.2.0] - 2025-08-28
### Added
- Added `--allow-missing-db` flag to continue processing even if some databases are missing or unfinalized
- Improved performance of database detection and query execution
- Updated documentation with new examples and usage instructions

## [1.1.1] - 2025-08-27
### Added
- Added support for additional languages: Ruby, Swift
- Improved error handling for database detection
- Enhanced output formatting options
