![alt tag](img/hydraql-logo.png)

# HydraQL

[![CI and Release](https://github.com/gbiagomba/hydraql/actions/workflows/ci-release.yml/badge.svg)](https://github.com/gbiagomba/hydraql/actions/workflows/ci-release.yml)

## Background / Lore
**HydraQL** is a parallel CodeQL scanning engine — many-headed like the Hydra 🐍.  
It runs CodeQL queries against multiple databases, in parallel, across multiple languages, and merges results into CSV, JSON, or SARIF outputs.

Born from the need to scale CodeQL analysis across large, multi-language codebases, HydraQL aims to be fast, flexible, and mythic.

---

## Table of Contents
- [Features](#features)
- [Installation](#installation)
  - [go install](#go-install-recommended)
  - [Pre-built Binary](#pre-built-binary)
  - [Build from Source](#build-from-source)
  - [Makefile Run Targets](#makefile-run-targets)
  - [Docker](#docker)
  - [Python Legacy](#python-legacy)
- [Troubleshooting](#troubleshooting)
- [Usage](#usage)
  - [Database Layouts](#database-layouts)
  - [Flag Reference](#flag-reference)
  - [Output](#output)
  - [Examples](#examples)
- [CI / Release](#ci--release)
- [Contributing](#contributing)
- [License](#license)

---

## Features
- 🦫 **Single Go binary** — no runtime dependencies; one file per platform
- 🔥 Parallel query execution (`-t 8` / `--threads 8`)
- 📦 Optional `codeql pack install` (`-P` / `--pack-install`)
- 🧩 Multiple query directories (comma-separated or repeated `-q`)
- 🐍 Language aliasing (TypeScript→JavaScript, Kotlin→Java, Go→Go)
- 🏗️ **One-stop build and scan** (`-b` / `--build-root`): creates a database cluster per project source dir, finalizes it, then scans it. No separate `codeql database create` / `finalize` loops
- 🔨 **Build commands for compiled languages** (`--build-command`, `--build-mode`): passthrough to CodeQL's `--command`, bindable per language (`java=...`), so a tree that builds Android and iOS differently works in one run
- 🩹 **Partly built clusters are salvaged**: one language failing its build no longer discards the languages that extracted fine
- 🔗 **Symlink resolution** (on by default): a symlinked source root is resolved to its real target before CodeQL sees it, so extraction stays scoped to the linked subtree instead of widening to the link targets' common ancestor. Symlinks *nested inside* a source root, which CodeQL silently skips, are reported rather than left to be discovered later
- 🗂️ **Multi-database scanning**: one run fans out across every project under `--db-root`, and findings carry the project they came from
- 🛡️ Database preflight: presence, finalization, structure, and emptiness checks
- 🔒 IMB cache lock detection and auto-removal (`-u` / `--unlock-cache`)
- 🔧 DB automation: auto-finalize (`-F`) and auto-init (`-i`) with `--source-root`
- 🎨 Fancy colored output and ASCII summary chart (`-f` / `--fancy`)
- 🔍 Severity filtering with strict or loose matching (`-s HIGH`)
- 📊 CSV, JSON, and SARIF in a single CodeQL pass (`-o all`), plus raw passthrough of any CodeQL format
- ⏱️ Per-query timeout (`-T 600`) with real-time progress ticker — never hang on slow suites
- 🚀 GitHub Actions CI: cross-compile, release, and Docker publish on tag

---

## Installation

### `go install` (recommended)

**Prerequisites:** Go 1.26+, CodeQL CLI in `$PATH`

```bash
go install github.com/gbiagomba/hydraql/v2/cmd/hydraql@latest
```

The binary lands in `$GOPATH/bin` (usually `$HOME/go/bin`). Make sure that directory is in your `$PATH`:

```bash
# Add to ~/.zshrc or ~/.bashrc if not already present
export PATH="$HOME/go/bin:$PATH"

# Verify
hydraql --version
```

### Pre-built Binary

Download the binary for your platform from [Releases](https://github.com/gbiagomba/hydraql/releases):

| Platform       | Binary                         |
|----------------|--------------------------------|
| macOS (Apple)  | `hydraql-darwin-arm64`         |
| macOS (Intel)  | `hydraql-darwin-amd64`         |
| Linux x86-64   | `hydraql-linux-amd64`          |
| Linux ARM64    | `hydraql-linux-arm64`          |
| Windows x86-64 | `hydraql-windows-amd64.exe`    |
| Windows ARM64  | `hydraql-windows-arm64.exe`    |

```bash
# macOS / Linux — download, make executable, move to PATH
curl -L https://github.com/gbiagomba/HydraQL/releases/latest/download/hydraql-darwin-arm64 \
  -o /usr/local/bin/hydraql && chmod +x /usr/local/bin/hydraql

# Verify
hydraql --version
```

### Build from Source

```bash
git clone https://github.com/gbiagomba/hydraql.git
cd hydraql

make build          # native binary → ./hydraql
make install        # build, then install to $GOBIN (or $GOPATH/bin)
make build-all      # all 6 platform binaries → dist/
make go-test        # run tests
make go-vet         # run go vet
make go-fmt         # fail if anything is unformatted
```

`make install` installs the binary built from the working tree, which is the
reliable way to get the version you just built:

```bash
$ make install
Installed /Users/you/go/bin/hydraql (2.12.0)
hydraql on PATH -> /Users/you/go/bin/hydraql (HydraQL 2.12.0 (Go edition))
```

It defaults to `$GOBIN`, falling back to `$GOPATH/bin`, so it lands where
`go install` would have put it and is already on `PATH` for most people. It also
checks what `hydraql` actually resolves to afterwards and warns if another copy
shadows it, which is the usual reason a fresh install looks like it did nothing.

Override the destination, and remove it again, with:

```bash
sudo make install INSTALL_DIR=/usr/local/bin
make uninstall
```

Prefer this over `go install ...@latest` straight after tagging a release: the
module proxy can serve the previous version for a few minutes, so `@latest` will
quietly give you an older binary. Pin the version (`...@v2.12.0`) if you do want
the published build.

### Makefile Run Targets

`make help` lists everything. The run targets wrap the binary so the common
flags become variables:

```bash
# Scan databases that already exist under DB_ROOT
make scan DB_ROOT=./cqlDB LANGS=javascript,typescript QUERY_DIRS=~/Git/codeql

# Build a database per project, then scan them all
make all BUILD_ROOT=~/Projects/App/src DB_ROOT=./cqlDB \
  LANGS=javascript,typescript FORMAT=sarif

# Build only, so the scan can run separately later
make build-db BUILD_ROOT=~/Projects/App/src DB_ROOT=./cqlDB LANGS=javascript

# Shorthands
make scan-sarif          # FORMAT=sarif
make scan-json           # FORMAT=json
make scan-high           # SEVERITY=HIGH
```

Build-phase variables: `BUILD_ROOT`, `SOURCE_DIRS`, `DB_PREFIX`, `EXCLUDE`,
`REBUILD_DB=1`, `RESOLVE_SYMLINKS=0`, `BUILD_COMMAND`, `BUILD_MODE`,
`BUILD_TIMEOUT`, `BUILD_THREADS`.
Scan variables: `DB_ROOT`, `LANGS`, `QUERY_DIRS`, `FORMAT`, `THREADS`,
`SEVERITY`, `STRICT`, `FANCY`, `VERBOSE`, `DRY_RUN`, `ALLOW_MISSING`,
`SUITE_ONLY`, `PACK_INSTALL`, `UNLOCK_CACHE`, `CHECK_LOCK_PROC`,
`KILL_LOCK_PROC`, `AUTO_FINALIZE_DB`, `AUTO_INIT_DB`, `SOURCE_ROOT`,
`FORCE_UNREADY`, `QUERY_TIMEOUT`, `NO_TIMEOUT`.

`make run` and its variants still drive the legacy Python script.

### Docker

```bash
# Build image (compiles Go binary inside Docker)
docker build -t hydraql:latest .

# With a specific CodeQL CLI version
docker build --build-arg CODEQL_VERSION=2.25.6 -t hydraql:latest .

# Run
docker run --rm \
  -v "$PWD/cqlDB:/app/cqlDB" \
  -v "$HOME/Git/codeql:/app/queries:ro" \
  hydraql:latest \
  --db-root /app/cqlDB \
  --langs "javascript,typescript,python,java" \
  --query-dir /app/queries \
  --output-format sarif \
  --fancy
```

### Python (legacy)

The original Python implementation lives in `legacy/` and remains functional at the v1.8.0 feature level.
It has none of the v2.2.0 build, symlink, or multi-database features, and it still carries the
`--format sarif` / `--format json` defect fixed in the Go edition, so only `--output-format csv`
produces results there.

```bash
# Prerequisites: Python 3.7+, CodeQL CLI in PATH
python3 legacy/hydraql.py --help

# Or via Makefile
make run
```

---

## Usage

### Database Layouts

HydraQL recognizes three layouts under `--db-root` and picks whichever one it finds:

| Layout | Shape | Project column |
|--------|-------|----------------|
| Flat | `<db-root>/<lang>/` | empty |
| Single database | `<db-root>/codeql-database.yml` | the db-root's own name |
| Per project | `<db-root>/<project>/<lang>/` | the project directory name |

The per-project layout is what `--build-root` produces, and it is also CodeQL's
own `--db-cluster` shape, so a cluster built by hand drops straight in:

```
cqlDB/
├── accessibility-checker/
│   └── javascript/
└── pdf-export-core/
    └── javascript/
```

Projects may differ in language. A project with no database for one of the
requested languages is skipped quietly rather than failing the run.

#### Build phase

`--build-root <dir>` treats every child directory of `<dir>` as a project and,
for each one, runs `codeql database create --db-cluster` followed by a finalize
pass, then scans the result. `--source-dir` names project directories
explicitly instead and can be combined with `--build-root`.

Three things the equivalent shell loop gets wrong and this does not:

1. **Symlinks are resolved first.** Pointing CodeQL at a directory of symlinks
   makes it follow them and extract their common ancestor. A tree of four
   symlinks into a monorepo produced one 10M-LOC database; resolving each link
   first produced four databases of 3k to 16k LOC. Disable with
   `--no-resolve-symlinks`.
2. **Languages are deduplicated.** CodeQL has no separate `typescript`
   extractor, so `--langs javascript,typescript` is collapsed to
   `--language=javascript` rather than extracting the same files twice.
3. **Existing databases are not rebuilt.** A directory that is already a usable
   database is finalized and reused; pass `--rebuild-db` to force
   `codeql database create --overwrite`. Previously built database directories
   under `--build-root` are never mistaken for source projects.

Directories that are never source projects (`node_modules`, `dist`, `build`,
`reports`, and similar) are skipped by default. Pass `--exclude` to replace that
list, or `--exclude ""` to disable it.

#### Narrowing a run

`--query-dir` takes a single `.ql` or `.qls` path as well as a directory, which
is the quick way to test one suite instead of waiting for a full sweep:

```bash
hydraql -d ./cqlDB -l javascript \
  -q ~/Git/codeql/javascript/ql/src/codeql-suites/javascript-security-extended.qls \
  --no-timeout -o all -f
```

#### Compiled languages

JavaScript/TypeScript, Python, and Ruby extract without being built. Java and
Kotlin, C/C++, C#, Swift, and Go generally need the compiler to run, which is
what `--build-command` is for; it maps straight onto CodeQL's `--command`:

```bash
hydraql --source-dir . -d . --db-prefix cqlDB_ \
  -l "javascript,typescript,python,kotlin,cpp,swift" \
  --build-command "./build.sh" --rebuild-db --build-only
```

That produces exactly one cluster, `./cqlDB_<dirname>/<lang>/`, and runs:

```
codeql database create cqlDB_<dirname> --db-cluster \
  --language=javascript,python,java,cpp,swift \
  --source-root=<resolved dir> --command=./build.sh --overwrite
```

Note what HydraQL normalized: `typescript` folded into `javascript` and
`kotlin` into `java`, matching CodeQL's actual extractor set. In a mixed
cluster the command runs once under tracing for the compiled languages, while
the interpreted ones extract from source regardless.

Repeat `--build-command` for a multi-step build; the commands are forwarded in
order. `--build-mode` (`none`, `autobuild`, `manual`) is also available, though
supplying a command already implies `manual`, so the two are rarely combined.
`--build-mode none` together with `--build-command` is rejected outright, since
that mode never builds the source root.

**The command must actually invoke a compiler.** CodeQL only sees a real build,
so a verification or lint script produces an empty database for every compiled
language. A language with no build action at all can only ever be empty; drop it
from `--langs` rather than paying for the extraction attempt.

#### Different builds per language

`codeql database create --db-cluster` runs **one** build command for all
compiled languages, so a tree that builds Android and iOS separately cannot be
expressed in a single cluster. Bind commands to languages instead:

```bash
hydraql --source-dir . -d . --db-prefix cqlDB_ \
  -l javascript,typescript,python,kotlin,swift \
  --build-command java="./build.sh build-android" \
  --build-command swift="./build.sh build-ios"
```

A value is treated as per-language only when the text before the first `=` is a
known language with no whitespace, so `make CC=gcc` stays a global command.
`kotlin=` resolves to `java`, matching CodeQL's extractor set.

Languages sharing a command list build together in one `--db-cluster`, sharing
a single source scan. Only command-bound languages are created individually, and
the cluster always runs first: a cluster `--overwrite` destroys the sibling
language directories under its root, while a per-language `--overwrite` leaves
them intact. A four-language build with two bound commands therefore costs three
source scans, and the run header says how many it will be.

#### A partly built cluster is kept

CodeQL finalizes a cluster as one step at the end, so one language failing
there leaves every language unfinalized, including ones that extracted fine.
HydraQL finalizes each language regardless, keeps what works, and fails a
project only when nothing is usable:

```
⚠️  proj: codeql database create reported failures; salvaging what extracted
   ✅ proj: javascript ready
   ⚠️  proj: cpp extracted no code
      Check that the build command actually compiles those languages
   Built 1 of 2 requested language(s) for proj
```

The scan then runs against the languages that worked.

**The command's working directory is the resolved source root.** Because
symlinks are resolved first, a `build.sh` sitting next to a *symlink* is not
next to the directory CodeQL ends up in. Reference the script by a path that
exists inside the real tree, or pass `--no-resolve-symlinks`.

#### Symlinks nested inside a source root

HydraQL resolves the source root it hands to CodeQL, but **CodeQL does not
follow symlinks found inside that root**, and it reports no error for them. A
tree like this analyzes none of the linked code:

```
src/
├── hz/
│   ├── nimbus-editor      -> /elsewhere/monorepo/mxp-modules/nimbus-editor
│   └── native-mobile-utils -> /elsewhere/monorepo/platform/common/utils/...
└── theo-android/
```

Pointing `--source-dir .` at `src` builds a database holding only
`theo-android`, silently missing everything under `hz`. Neither `du` nor `find`
reveals it, since neither follows symlinks by default.

HydraQL follows them instead, making each its own project:

```
↳ hz-nimbus-editor: following hz/nimbus-editor into /elsewhere/monorepo/mxp-modules/nimbus-editor
```

so a single `--source-dir .` reaches every one. The project is named after the
link's path within the root, and `--no-follow-nested-symlinks` turns this off,
leaving only a warning:

```
⚠️  src contains 4 symlinked directories that CodeQL will not follow:
       hz/nimbus-editor -> /elsewhere/monorepo/mxp-modules/nimbus-editor
       ...
     That code will NOT be analyzed. To include it, point --build-root at the
     directory holding the links so each becomes its own project, or pass each
     resolved target as its own --source-dir.
```

#### Only the languages a project has

Each source root is walked once to record which requested languages actually
have source, so a language a tree has none of is skipped rather than costing a
full extraction attempt (and, for a compiled language, a build command run
somewhere that cannot satisfy it):

```
⏭  hz-nimbus-editor: skipping python, java, swift (no source in this tree)
```

`.ts` and `.tsx` count toward `javascript`, matching CodeQL's extractor. The
walk skips excluded and dot-directories and existing databases, never follows
symlinks, and stops after two million entries; if it stops early every language
is kept, since absence was never proven. `--all-langs` requests everything
regardless.

Taken together, one invocation covers a heterogeneous workspace:

```bash
hydraql --source-dir . -d . --db-prefix cqlDB_ \
  -l javascript,typescript,python,kotlin,swift \
  --build-command java="./build.sh build-android" \
  --build-command swift="./build.sh build-ios" \
  -q ~/Git/codeql -o all --allow-missing-db -f
```

The top-level tree builds javascript and python together plus java and swift
with their own commands, and each symlinked package builds only javascript.

### Flag Reference

All flags support both a short form (`-X`) and the traditional long form (`--flag-name`).

| Short | Long                    | Default   | Description                                            |
|-------|-------------------------|-----------|--------------------------------------------------------|
| `-d`  | `--db-root`             | `cqlDB`   | Root of CodeQL databases (see [Database Layouts](#database-layouts)) |
| `-l`  | `--langs`               | `java,javascript,typescript,python` | Comma-separated languages to scan |
| `-q`  | `--query-dir`           | `~/Git/codeql` | Query directory, or a single `.ql` / `.qls` path (repeat or comma-separate) |
| `-t`  | `--threads`             | `6`       | Concurrent databases (capped at the database count)    |
| `-o`  | `--output-format`       | `csv`     | Output formats, comma-separated: `all`, `csv`, `json`, `sarif`, or a CodeQL format passed straight through |
| `-s`  | `--severity`            | _(none)_  | Filter findings by severity (e.g. `HIGH`, `CRITICAL`)  |
| `-S`  | `--strict-severity`     | `false`   | Exact severity match (no loose mapping)                |
| `-f`  | `--fancy`               | `false`   | Colored output + ASCII chart                           |
|       | `--no-progress`         | `false`   | Disable the rule-level progress line                   |
| `-v`  | `--verbose`             | `false`   | Verbose command logging and error details              |
| `-n`  | `--dry-run`             | `false`   | Print every build and analyze command without running any of them |
| `-P`  | `--pack-install`        | `false`   | Install each query's pack dependencies before scanning |
| `-m`  | `--allow-missing-db`    | `false`   | Continue if some DBs are missing or unfinalized        |
| `-x`  | `--suite-only`          | `false`   | Run only `.qls` suites; skip individual `.ql` files    |
| `-u`  | `--unlock-cache`        | `false`   | Delete stale IMB cache `.lock` files                   |
| `-c`  | `--check-lock-process`  | `false`   | Inspect PID inside any cache `.lock` file              |
| `-k`  | `--kill-lock-process`   | `false`   | **DANGER:** `kill -9` the PID found in the cache lock  |
| `-F`  | `--auto-finalize-db`    | `false`   | Automatically finalize unfinalized DBs (idempotent)    |
| `-i`  | `--auto-init-db`        | `false`   | Create missing DBs (requires `--source-root`)          |
| `-r`  | `--source-root`         | _(none)_  | Source root path for `--auto-init-db`                  |
| `-R`  | `--force-scan-unready`  | `false`   | Scan DBs that appear empty or unusable                 |
| `-b`  | `--build-root`          | _(none)_  | Parent directory of project source dirs; build a DB per child, then scan |
|       | `--source-dir`          | _(none)_  | Explicit project source dir (repeat or comma-separate) |
|       | `--db-prefix`           | `""`      | Prefix for each project's DB directory name (e.g. `cqlDB_eac-`) |
|       | `--exclude`             | see above | Glob of `--build-root` child names to skip; `""` disables |
|       | `--build-only`          | `false`   | Build and finalize databases, then exit without analyzing |
|       | `--rebuild-db`          | `false`   | Force rebuild of existing DBs (`database create --overwrite`) |
|       | `--no-resolve-symlinks` | `false`   | Do not resolve symlinked source roots before CodeQL sees them |
|       | `--build-command`       | _(none)_  | Build command, as codeql `--command`. Prefix with a language (`java=...`) to bind it (repeat for several) |
|       | `--build-mode`          | _(none)_  | CodeQL build mode: `none`, `autobuild`, or `manual`    |
|       | `--build-timeout`       | `0`       | Per-database creation timeout in seconds (`0` = none)  |
|       | `--no-follow-nested-symlinks` | `false` | Only warn about symlinked dirs inside a source root, do not analyze them |
|       | `--all-langs`           | `false`   | Request every `--langs` language per project, even with no source for it |
|       | `--external`            | _(none)_  | External predicate data as `predicate=file.csv` (repeat for several) |
|       | `--exclude-query`       | _(none)_  | Glob of queries or suites to skip, matched on path and base name (repeat) |
|       | `--codeql-threads`      | _(derived)_ | Threads CodeQL uses per analysis (`0` = cores / concurrent databases) |
|       | `--codeql-ram`          | _(none)_  | Memory budget in MB for CodeQL's evaluator (`0` = CodeQL decides) |
| `-B`  | `--build-threads`       | `1`       | Concurrent database builds                             |
| `-T`  | `--query-timeout`       | `600`     | Per-query **analysis** timeout in seconds (`0` = none); excludes time spent queued |
| `-N`  | `--no-timeout`          | `false`   | Disable per-query timeout entirely                     |
| `-V`  | `--version`             | —         | Print version and exit                                 |

### Scheduling and timeouts

CodeQL's IMB cache locking admits one analyzer per database at a time, so
HydraQL gives each database a worker that runs its queries in order.
`--threads` bounds how many **databases** run at once, and is capped at the
database count:

```
[*] 2 database(s), so --threads 6 will use 2; a database admits one query at a time
```

`--query-timeout` bounds **analysis**, not the time a query spends queued behind
its database. That distinction matters: with twelve suites sharing one database
and a 1800-second cap, a deadline that started at enqueue time left eleven of
them cancelled on arrival having analyzed nothing, and the run reported no error
beyond a line in `hydraql_failures.log`. Timeout messages report the two
separately:

```
TIMEOUT after 1800s of analysis (4210s queued): .../javascript-lgtm-full.qls
```

Sizing it still needs judgement. A 200-rule suite against ten million lines can
run for hours, so `--no-timeout` is often the right answer for a first sweep,
with a measured value applied afterwards.

A timeout names the rule it reached, because naming only the suite is not
actionable when the suite holds a hundred rules:

```
TIMEOUT after 1800s of analysis: javascript-security-experimental.qls
   reached rule 37/126, last completed DecompressionBombs; exclude a slow rule with --exclude-query
```

#### Give CodeQL the cores

CodeQL defaults to **one** evaluation thread, so without `--codeql-threads` a
single analysis uses a single core however many the machine has. HydraQL's own
`--threads` governs how many databases run at once, which is a different axis.
Threads now default to cores divided by concurrent databases, and the run says
what it derived.

Measured on a 16,369-line database with the 203-rule
`javascript-security-and-quality` suite, 8 threads with a cold compile cache
against 1 thread with a warm one, so the comparison favours the single-threaded
case:

| Threads | Compile cache | Elapsed | Findings |
|---------|---------------|--------:|---------:|
| 8 | cold | 48s | 14 |
| 1 | warm | 92s | 14 |

#### Missing query packs

A query pack whose dependencies are not in the CodeQL pack cache fails every
query that references it:

```
A fatal error occurred: The QL pack 'codeql/javascript-queries' which is
referenced from .../javascript-audit.qls cannot be found.
```

This happens routinely after updating a query checkout, because the new
`qlpack.yml` names versions the cache does not hold. HydraQL detects it, finds
the pack by walking up from the query to its nearest `qlpack.yml`, installs that
pack, and retries:

```
↻ Query pack missing for javascript-audit.qls
   installing /Users/you/Git/codeql/javascript/ql/src …
   ✅ installed /Users/you/Git/codeql/javascript/ql/src
```

`--pack-install` does the same up front for every gathered query. Both run
`codeql pack install <pack-root>`, because the command installs the
dependencies of a pack and reports `The directory is not a qlpack` anywhere
else. You can do it by hand too:

```bash
codeql pack install ~/Git/codeql/javascript/ql/src
codeql pack install ~/Git/CodeQL-Community-Packs/javascript/src
```

#### When everything fails

Empty reports are not a clean scan, so a run with no successes says so and exits
non-zero rather than printing `Total findings: 0` and stopping there:

```
Failed queries:          12 (see hydraql_failures.log)
✖ Every query failed; the reports are empty.
   First cause: A fatal error occurred: The QL pack 'codeql/javascript-queries' ... cannot be found
```

A partially successful run still exits zero.

#### One slow rule blocks its whole suite

CodeQL has no per-query timeout; its only resource options are `--threads`,
`--ram` and `--max-disk-cache`. A pathological rule therefore cannot be
abandoned while its suite-mates continue, and a `--query-timeout` kills the
whole invocation, discarding every rule's results. Excluding the offender is the
only lever:

```bash
--exclude-query '*-experimental.qls'      # the usual home of expensive queries
--exclude-query 'DecompressionBombs.ql'   # or one specific rule
```

Experimental suites are unvetted by design and are where this class of query
lives, so they are worth excluding from a long sweep unless you specifically
want them.

#### Interrupting a run

SIGINT and SIGTERM stop every CodeQL process group before exiting:

```
interrupt received
  ↳ stopped 2 codeql process group(s)
```

This matters because the `codeql` launcher forks a JVM: before this, killing
HydraQL left that JVM reparented to init and running indefinitely, and one such
orphan was found still consuming a core 12.5 hours later. `kill -9` cannot be
trapped and still orphans, so prefer Ctrl-C. Each run also works in its own
`tmp_hydraql_output/run-<pid>-<timestamp>/` directory, so a leftover process
from an earlier attempt cannot overwrite a live run's output. Leftover `run-*`
directories are reported on startup; check for stray processes with
`pgrep -fl 'codeql database analyze'`.

### Progress

A suite can hold a hundred rules and run for half an hour, so progress is
reported against individual rules rather than whole queries:

```
[*] 2062 rules across 26 query runs
[███████░░░░░░░░░░░░░░░░]  31% 639/2062 rules · eta 48m12s · 8/26 queries · 21m30s elapsed
```

The total comes from `codeql resolve queries` on each distinct query path,
resolved concurrently. Completion is read from the `[N/M eval ...]` lines
CodeQL writes to stderr as each rule finishes, and each query reconciles to its
full count when it ends, which covers the rules CodeQL skips reporting because
their results were cached.

On a terminal the line redraws in place; under `--verbose` or when redirected
it prints periodically instead. `--no-progress` turns it off, and `--dry-run`
reports the rule total without running anything.

### Output

Results land in `HydraQL_output-<timestamp>.<csv|json|sarif>`, and every finding
is tagged with the project whose database produced it:

| Format | Project attribution |
|--------|---------------------|
| `csv`  | leading `Project` column |
| `json` | `project` key per record, alongside flattened `ruleId`, `severity`, `messageText`, `path`, and `startLine` |
| `sarif` | one run per query per project, with `automationDetails.id` and `properties.hydraql.project` set to the project name |

CodeQL accepts neither `sarif` nor `json` as a `--format` value, so HydraQL
requests `sarif-latest` for both and derives the JSON records from it.

#### Several formats at once

`-o all` runs CodeQL **once**, with `--format=sarif-latest`, and reshapes that
SARIF into the CSV and JSON reports:

```bash
hydraql -d ./cqlDB -l javascript -q ~/Git/codeql -o all -f
```
```
[*] Output: sarif, json (from sarif), csv (from sarif); 1 CodeQL analyze pass (sarif-latest)
✅ 63 finding(s) saved to HydraQL_output-20261023154332.sarif
✅ 63 finding(s) saved to HydraQL_output-20261023154332.json
✅ 63 finding(s) saved to HydraQL_output-20261023154332.csv
```

The reshaped CSV is byte-for-byte identical to CodeQL's own. It was checked by
running the same 95 queries over the same database both ways and diffing the
results: 63 findings, no differences. Getting there meant reproducing five
conventions of CodeQL's CSV writer, each found by diffing rather than from
documentation:

| Convention | Why it matters |
|------------|----------------|
| `fullDescription` over `properties.description` | CodeQL normalizes whitespace in the former; the latter keeps raw multi-line `@description` text |
| Paths root-anchored with `/` | SARIF uris are relative |
| `endColumn` exclusive to inclusive | off by one otherwise |
| `startColumn` and `endLine` defaults | SARIF omits them at 1 and `=startLine` |
| `[text](id)` to `[["text"\|"relative:///path:l:c:l:c"]]` | resolved through `relatedLocations` |

#### Passthrough to CodeQL

Naming a CodeQL format sends that exact value to
`codeql database analyze --format`:

| Format | Behavior |
|--------|----------|
| `csv` | CodeQL's own CSV writer, in its own pass. `-o csv` is never the reshaped output |
| `sarif-latest`, `sarifv2.1.0` | forwarded as given and still merged, since both are SARIF 2.1.0. CodeQL records the spelling in `semmle.formatSpecifier` |
| `dot`, `dgml`, `graphtext` | cannot be merged, so the per-query files are collected into `HydraQL_output-<timestamp>-<format>/` as CodeQL wrote them |

So `-o csv,sarif` costs two passes and gives native CSV, while `-o all` costs
one and gives reshaped CSV. The run header always states which.

Query `@kind` decides what each pass runs: graph formats get `@kind graph`
queries, csv/json/sarif get `problem` and `path-problem` queries.

Graph writers treat their output as a directory, so each query's files are kept
under their own subdirectory with CodeQL's rule namespacing intact:

```bash
hydraql -d ./cqlDB -l javascript -q ~/Git/codeql/javascript/ql/lib -o dot \
  --external "selectedSourceFile=./selected.csv"
```
```
Raw CodeQL output in HydraQL_output-20261023162604-dot (1 file(s))
  printAst_proj_javascript/js/print-ast.dot
```

#### External predicates

A query that declares an extensional predicate cannot evaluate without data for
it. `printAst.ql` declares `external string selectedSourceFile()` and fails with
`The query depends on an extensional predicate selectedSourceFile which has not
been defined`. Supply it with `--external`, which maps onto CodeQL's own
`--external`:

```bash
hydraql ... --external "selectedSourceFile=./selected.csv"
```

Repeat the flag for several predicates. The pair is validated before any
analysis runs, so a malformed value, a missing file, or a directory given in
place of a CSV is reported immediately rather than once per query.

Three values CodeQL's `--help` still advertises are refused before any work
starts, because the CLI itself rejects them at run time:

```
$ hydraql -o lgtm ...
output format "lgtm" is not usable: the LGTM results format was removed in CodeQL CLI 2.23.5.
```

`sarifv1` and `sarifv2` went the same way in CLI 2.8.2. A graph format
requested with no `@kind graph` queries available is also refused up front
rather than failing on every query.

### Examples

```bash
# One-stop shop: build a database per project, then scan them all.
# Each source dir is resolved through its symlinks before CodeQL sees it.
./hydraql \
  --build-root ~/Projects/MyMonorepoLinks/src \
  -d ./cqlDB \
  -l "javascript,typescript" \
  -q ~/Git/codeql \
  -o sarif -F -u -f

# Build the databases and stop, so the scan can run separately later
./hydraql --build-root ~/Projects/MyMonorepoLinks/src -d ./cqlDB -l javascript --build-only -f

# Two named projects, naming the DB dirs cqlDB_eac-<project>
./hydraql \
  --source-dir ~/Projects/App/src/feature-a,~/Projects/App/src/feature-b \
  -d ./cqlDB --db-prefix cqlDB_eac- -l javascript -q ~/Git/codeql -f

# Rebuild from scratch after the source trees moved
./hydraql --build-root ~/Projects/App/src -d ./cqlDB -l javascript --rebuild-db -f

# See the build plan, including every resolved source root, without running CodeQL
./hydraql --build-root ~/Projects/App/src -d ./cqlDB -l javascript,typescript -n -v

# Full scan — real-world AEM codebase (long flags)
./hydraql \
  --db-root ./cqlDB_AEM \
  --langs "java,javascript,typescript,python,cpp,go,kotlin,csharp" \
  --query-dir "~/Git/codeql,~/Git/exiv2,~/Git/CodeQL-Community-Packs" \
  --auto-finalize-db --allow-missing-db \
  --unlock-cache --check-lock-process \
  --fancy --verbose

# Same command with short flags
./hydraql \
  -d ./cqlDB_AEM \
  -l "java,javascript,typescript,python,cpp,go,kotlin,csharp" \
  -q "~/Git/codeql,~/Git/exiv2,~/Git/CodeQL-Community-Packs" \
  -F -m -u -c -f -v

# SARIF output, 8 parallel workers
./hydraql -d ./cqlDB -l "java,javascript" -q ~/Git/codeql -o sarif -t 8 -f

# Filter to HIGH and CRITICAL findings only
./hydraql -d ./cqlDB -l "java" -q ~/Git/codeql -s HIGH -f

# Strict severity match (no loose mapping)
./hydraql -d ./cqlDB -l "java" -q ~/Git/codeql -s CRITICAL -S

# Large suite — extend timeout to 30 minutes
./hydraql -d ./cqlDB -l "javascript" -q ~/Git/codeql -T 1800 -f

# Disable timeout for known-slow suites
./hydraql -d ./cqlDB -l "javascript" -q ~/Git/codeql -N -f

# Dry run — see what would execute without running CodeQL
./hydraql -d ./cqlDB -l "java" -q ~/Git/codeql -n -v

# Docker run
docker run --rm \
  -v "$PWD/cqlDB:/app/cqlDB" \
  -v "$HOME/Git/codeql:/app/queries:ro" \
  hydraql:latest \
  -d /app/cqlDB -l "javascript,java" -q /app/queries -o sarif -f
```

---

## Troubleshooting

### Every query fails, and the reports are empty

HydraQL says so plainly and exits non-zero:

```
Failed queries:          12 (see hydraql_failures.log)
✖ Every query failed; the reports are empty.
   First cause: ERROR: Invalid data extension file: Cannot deserialize value of type ArrayNode ...
```

The first cause is the thing to read. In practice it is almost always one of the
three below.

### Your query checkout is newer than your CodeQL CLI

This is the most common cause, and it appears after a routine `git pull` of a
query repository. Two different errors come from it:

```
ERROR: Invalid data extension file: Cannot deserialize value of type ArrayNode from String value
  (~/Git/codeql/javascript/ql/lib/ext/default-threat-models-fixup.model.json:9,9-9)

A fatal error occurred: The QL pack 'codeql/javascript-queries' which is referenced from
  .../javascript-audit.qls cannot be found.
```

Queries and the CLI are released together, so a checkout well ahead of the
installed CLI uses library versions and data-extension schemas it cannot parse.
Check the gap:

```bash
codeql version --format=terse                       # e.g. 2.25.6
git -C ~/Git/codeql rev-list --count codeql-cli/v2.25.6..main
git -C ~/Git/codeql tag -l 'codeql-cli/v*' | sort -V | tail -3
```

A real instance: CLI 2.25.6 against a checkout 4,992 commits ahead, whose
newest tag was 2.27.6. Every one of 12 suites failed. Pick either side:

```bash
# pin the queries to the installed CLI, instant and reversible
git -C ~/Git/codeql checkout codeql-cli/v2.25.6

# or move the CLI up to the checkout
brew upgrade codeql
```

Keep them aligned whenever you update either.

### A query pack's dependencies are missing

```
A fatal error occurred: The QL pack 'codeql/javascript-all' ... cannot be found.
```

HydraQL installs the pack and retries by itself, and `--pack-install` does it up
front. By hand, install the pack that *owns* the query, which is the nearest
directory above it holding a `qlpack.yml`:

```bash
codeql pack install ~/Git/codeql/javascript/ql/src
codeql pack install ~/Git/CodeQL-Community-Packs/javascript/src
```

Note that this installs a pack's own dependencies. It does not fetch a
*different* pack that a suite happens to reference, so a suite in one repository
pointing at `codeql/javascript-queries` in another is a version-alignment
problem, not a missing-dependency one.

### A single suite passed to `-q` finds no queries

```
No queries found; exiting.
 Searched in:
  - /tmp/mysuite.qls
```

A `.qls` has no `import` line, so its language is inferred from its path. Keep
the suite under a directory naming its language (`.../javascript/mysuite.qls`),
or pass the directory instead.

### A run looks stuck on one rule

Usually it is working rather than stuck. Check before assuming:

```bash
ps -eo pid,ppid,stat,%cpu,etime,args | grep '[c]odeql database analyze'
```

State `R` at ~100% CPU means it is evaluating. A rule can legitimately run for
hours against a large database, and experimental suites are where the expensive
ones live, so `--exclude-query '*-experimental.qls'` is often the answer. A
process whose parent is `1` is an orphan from an earlier killed run and is
competing for CPU; see [Interrupting a run](#interrupting-a-run).

## CI / Release

On every push, GitHub Actions runs:
- `go vet`, `go build`, `go test` on 5 runners: linux/amd64, linux/arm64, darwin/arm64, windows/amd64, windows/arm64

On a `v*` tag push:
- Cross-compiles all 6 binaries via `make build-all`
- Generates SHA-256 checksums for each binary
- Publishes a GitHub Release with binaries and checksums
- Builds and pushes a Docker image (`linux/amd64`) to Docker Hub

To publish a release:
```bash
git tag -a v2.8.0 -m "Release v2.8.0"
git push origin v2.8.0
```

Docker Hub publishing requires `DOCKER_USERNAME` and `DOCKER_PASSWORD` secrets set in the repository settings.

---

## Contributing

PRs are welcome! Ideas include:
- Additional language support and aliases
- Plugin system for custom report exporters
- SARIF upload to GitHub Code Scanning via the existing CI workflow

---

## License

This project is licensed under the GPL-3.0 License.  
See the [LICENSE](LICENSE) file for details.
