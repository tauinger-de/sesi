# sesi

A terminal picker for your Claude Code sessions. `sesi` lists every session under `~/.claude/projects`, most recently active first. Each entry shows the session name in its Claude Code color and the session's working directory. Pick one and `sesi` resumes it with `claude --resume`, started in that directory, or attaches to it if it is running in the background.

## Install

Requires a current Claude Code (`claude`, with `claude agents`) on your `PATH`. Building with Go needs Go 1.27.4+; Homebrew takes care of that itself. Runs on macOS and Linux; Windows is not supported (resuming replaces the process via `exec`). Tested on macOS only.

```sh
brew install tauinger-de/tap/sesi

# or with Go
go install github.com/tauinger-de/sesi@latest

# or from a clone
make install     # installs to $GOBIN (default ~/go/bin)
make uninstall
```

## Usage

```sh
sesi             # open the picker
sesi -l          # print sessions as id<TAB>cwd<TAB>title<TAB>live, newest first
sesi -s "query"  # open the picker in full-text mode with this search
sesi -l -s "q"   # print the matches, with a fifth column: the matching text
sesi -no-cache   # rescan everything; neither read nor write the cache
sesi -version    # print the version
```

Type to filter: every space-separated keyword must appear in the session name or directory (case-insensitive). Matches stay most-recent-first.

Press `ctrl+f` for full-text search: every keyword must then appear in the conversation itself (or in the name or directory). Each match shows the text around it. The search starts when you pause typing.

| Key            | Action                                                     |
| -------------- | ---------------------------------------------------------- |
| `↑`, `↓`       | move                                                       |
| `pgup`, `pgdn` | page                                                       |
| `enter`        | resume (or attach to) the selected session                 |
| `ctrl+f`       | switch between name filter and full-text search            |
| `tab`          | mark or unmark the selected session for deletion           |
| `ctrl+d`       | delete the marked sessions, or the selected one; asks y/N  |
| `esc`          | clear the filter; with no filter, quit                     |
| `ctrl+c`       | quit                                                       |

## How it works

- **Name**: the name set with `/rename`. If there is none, the auto-generated title, then the last prompt, then the short session ID.
- **Color**: the color set with `/color`. The name and the selection bar use it; sessions without one use the terminal's default color.
- **Order**: by the timestamp of the newest user or assistant message, not file modification time. Claude Code touches many session files at once, so mtime is unreliable.
- **Hidden sessions**: sessions with no user or assistant message, and sessions that were continued in another session.
- **Cache**: `~/Library/Caches/sesi/index.json` (the OS user cache dir elsewhere). Transcripts are append-only, so a changed file is read only from where the last run stopped. Delete the file or use `-no-cache` to force a full rescan.
- **Running sessions**: `sesi` asks `claude agents --json` which sessions are running and marks them:
  - `● bg · <state>`: a background session. Enter runs `claude attach <id>` instead of resuming, which would start a second copy.
  - `● open · <status>`: open in another terminal. Enter asks first (`y` resumes a second copy; any other key cancels).
  - In `-l` output the last column is `bg:<id>:<state>`, `open:<status>` or `-`.
  - If `claude agents` fails, the picker says so and nothing is marked.
- **Full-text search** reads your prompts and Claude's replies. Tool calls, tool output (file contents, command output), thinking and injected system text are not searched. The text of a session that was continued in another one counts for the newer one. A search reads every transcript, which takes a fraction of a second.
- **Delete** removes everything Claude Code keeps for the session in `~/.claude`: the transcript, its `<id>/` folder (subagents, tool results), `file-history/<id>`, `session-env/<id>` and `tasks/<id>`, and the same for older sessions that were continued in it. On macOS it all goes to the Trash, into one folder `sesi <name> <short id>` that keeps the paths below `~/.claude`, so you can move it back. Elsewhere it is deleted for good. Running sessions can't be deleted; close or stop them first. Your prompt history (`~/.claude/history.jsonl`) is left alone. To delete a whole project's data use `claude purge <path>`.
- **Resume**: `sesi` changes to the session's working directory and replaces itself with `claude --resume <id>`. If that directory no longer exists, it exits with an error instead.

`sesi` writes to `~/.claude` only when you delete a session. It reads session transcripts, whose format is undocumented and may change with Claude Code updates. It is not affiliated with Anthropic.

## License

MIT. See [LICENSE](LICENSE).
