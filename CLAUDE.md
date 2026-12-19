# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project

`sesi` is a Go CLI that lists all Claude Code sessions found under the user's home directory, most recently used first. Each entry shows the session name in its configured color plus the session's working directory. Selecting an entry launches `claude` resuming that session, with the process started in that session's working directory.

## Commands

Toolchain: Go 1.27. Module path is `github.com/tauinger-de/sesi`.

```sh
make install                                         # go install into $GOBIN (~/go/bin, on PATH)
make uninstall
go build -o sesi .                                   # build (binary is gitignored)
go test ./...                                        # all tests
go test ./internal/sessions -run TestLoad            # single test
go vet ./...                                         # lint
./sesi                                               # picker
./sesi -l                                            # non-interactive: id<TAB>cwd<TAB>title<TAB>live, newest first
./sesi -l -s "query"                                 # full-text search, non-interactive; 5th column is the snippet
./sesi -no-cache                                     # ignore and do not write the index cache
./sesi -version                                      # version: -X main.version ldflag, else Go build info
```

`./sesi -l` is the quickest way to check discovery changes against real data, `./sesi -l -s` for search; the picker needs a TTY. Never test deleting against `~/.claude`: use the unit tests (temp dirs).

## Architecture

- `internal/sessions`: discovery. `Load` globs `<projects>/*/*.jsonl`, refreshes each file through a worker pool, and returns sessions sorted by last activity.
  - `parse.go` folds transcript lines into a `meta` struct. Metadata lines are matched by byte prefix (`{"type":"custom-title"`, ...) and only those are unmarshalled. Conversation lines are unmarshalled into a 3-field struct for `type`/`timestamp`/`cwd`.
  - `Load` also links hidden predecessors: `Session.Continued` holds the transcripts of sessions whose `continued-in` points (transitively) at it. Search reads them, delete removes them.
  - `search.go`: `Search` runs a worker pool over sessions. Each line is ASCII/Unicode-lowercased and matched raw against the JSON-escaped terms; only candidate lines are decoded, and only `text` blocks / string content of non-`isMeta` user/assistant records count. A session stops scanning once every term is found and a snippet exists. Terms found in title or cwd count too.
  - `delete.go`: `Files` lists a session's data (transcript, `<id>/`, `~/.claude/{file-history,session-env,tasks}/<id>`, also for `Continued`); `Remove` moves them into one `~/.Trash/sesi <title> <id>` folder (paths relative to `~/.claude`) or, with no Trash, deletes them. The transcript goes first so a failure leaves the rest untouched.
  - Index cache at `os.UserCacheDir()/sesi/index.json` (`~/Library/Caches/sesi/index.json`), keyed by transcript path, storing size, mtime and `meta` including the byte `Offset` of the last complete line. Transcripts are append-only, so a changed file is scanned only from `Offset`; a file smaller than `Offset` is rescanned from 0. An incomplete trailing line is never consumed. Bump `cacheVersion` whenever `meta` or its semantics change.
- `internal/ui`: Bubble Tea v2 picker (`charm.land/bubbletea/v2`, `charm.land/bubbles/v2/list`, `charm.land/lipgloss/v2`; note the v2 `charm.land` import paths). The `list.Model` only renders, via a custom 2-line delegate (colored title, then `cwd · age`); its title, filter bar, status bar and help are hidden. The model owns an always-focused `textinput`: every key except arrows, pgup/pgdn, enter, esc and ctrl+c goes to the input, and each change calls `list.SetFilterText` (synchronous) with `keywordFilter`. That filter is an AND of case-insensitive substrings and keeps the LRU order, unlike the default fuzzy filter, which ranks by score. Do not bind letter keys to actions: they must reach the input. Actions use `tab` (mark), `ctrl+d` (delete, overriding textinput's delete-forward) and `ctrl+f` (full-text mode, overriding char-forward).
  - The model owns `all []item`; `rebuild` derives the list items from it for the mode (name filter via `SetFilterText`, or full-text hits via `SetItems`). Marks live in a map shared with the delegate.
  - Full-text: input changes bump `seq` and schedule a `searchTickMsg` after `searchDelay`; only the latest `seq` starts a search (cancelling the previous context) and only its `searchDoneMsg` is applied. In this mode the delegate is 3 lines (snippet).
  - Delete is injected via `Options.Delete` (UI has no file access). Running sessions are refused; `confirmDelete` asks y/N like `confirm`.
- `internal/agents`: runs `claude agents --json` (Claude Code's official list of running sessions, ~0.2s) and keys the result by `sessionId`. `main.go` runs it in a goroutine concurrently with `sessions.Load`. Failure is non-fatal: sessions are just unmarked, and the picker shows the error.
- `main.go`: flags, then `syscall.Exec` so `sesi` is replaced by `claude`:
  - a background session (`kind: "background"`) → `claude attach <short id>`. `--resume` would start a second copy.
  - anything else → `chdir` to the session cwd, then `claude --resume <id>`.
- Sessions open in another terminal (`kind: "interactive"`) can't be attached. The picker's `confirm` state asks y/N before resuming them; while it's pending, keys don't reach the input.

Selection rules (in `sessions.go`):
- Title fallback: custom title, then AI title, then last prompt (whitespace collapsed), then short ID.
- Sessions with no cwd (no conversation record) are hidden, as are sessions with a `continued-in` record (superseded by another session).

## Claude Code session storage (observed on this machine)

The tool's data source is undocumented; this is what is on disk under `~/.claude/projects/`:

- One directory per project. The name is the cwd with every char outside `[a-zA-Z0-9]` replaced by `-` (per UTF-16 unit; see `EncodeProjectDir`) (e.g. `/Users/alice/code/sesi` → `-Users-alice-code-sesi`). This is lossy: do not decode the cwd from the directory name. Read the `cwd` field from the JSONL records instead.
- `<project>/<sessionId>.jsonl` is the session transcript, one JSON object per line. Only top-level `*.jsonl` files are sessions. Ignore subdirectories: `<sessionId>/subagents/*.jsonl` (subagent transcripts), `<sessionId>/tool-results/`, `memory/`.
- Metadata records relevant to this tool (each carries `sessionId`, and may repeat; the last occurrence wins):
  - `{"type":"custom-title","customTitle":"..."}`: user-set session name (`/rename`).
  - `{"type":"agent-name","agentName":"..."}`: usually mirrors the custom title.
  - `{"type":"ai-title","aiTitle":"..."}`: auto-generated title. Use it as the fallback when no custom title exists.
  - `{"type":"agent-color","agentColor":"green"}`: session color (observed: `green`, `yellow`). Map these names to terminal colors.
  - `{"type":"continued-in","continuedInSessionId":"..."}`: the session was continued under another ID.
- Conversation records (`"type":"user"`/`"assistant"`, the line starts with `{"parentUuid"`) carry top-level `cwd` and `timestamp`. `message` comes before them and may contain nested `cwd`/`timestamp` keys, so do not grep raw bytes for them.
- File mtime is NOT last use. Claude Code appends bookkeeping records (`session-owner`, `atis-latch`, `api-request-route`) to many sessions at once. Order by the newest user/assistant `timestamp`.
- Total size is ~800 MB here, single lines up to ~2 MB. Read with `bufio.Reader.ReadBytes`, not a default `bufio.Scanner` (64 KB line limit).

## Resuming a session

`claude --resume <sessionId>` must run with the session's `cwd` as working directory. Claude Code looks the session up via the project dir derived from the cwd. If the cwd is gone, error out rather than launching elsewhere.
