# sesi

A terminal picker for your Claude Code sessions. `sesi` lists every session under `~/.claude/projects`, most recently active first. Each entry shows the session name in its Claude Code color and the session's working directory. Pick one and `sesi` resumes it with `claude --resume`, started in that directory.

## Install

Requires Go 1.27+ and `claude` on your `PATH`.

```sh
go install github.com/tauinger-de/sesi@latest

# or from a clone
make install     # installs to $GOBIN (default ~/go/bin)
make uninstall
```

## Usage

```sh
sesi             # open the picker
sesi -l          # print sessions as id<TAB>cwd<TAB>title<TAB>live, newest first
sesi -no-cache   # rescan everything; neither read nor write the cache
```

Type to filter: every space-separated keyword must appear in the session name or directory (case-insensitive). Matches stay most-recent-first.

| Key              | Action                                 |
| ---------------- | -------------------------------------- |
| `↑`, `↓`         | move                                   |
| `pgup`, `pgdn`   | page                                   |
| `enter`          | resume (or attach to) the selected session |
| `esc`            | clear the filter; with no filter, quit |
| `ctrl+c`         | quit                                   |

## How it works

- **Name**: the name set with `/rename`. If there is none, the auto-generated title, then the last prompt, then the short session ID.
- **Order**: by the timestamp of the newest user or assistant message, not file modification time. Claude Code touches many session files at once, so mtime is unreliable.
- **Hidden sessions**: sessions with no messages, and sessions that were continued in another session.
- **Cache**: `~/Library/Caches/sesi/index.json` (the OS user cache dir elsewhere). Transcripts are append-only, so a changed file is read only from where the last run stopped. Delete the file or use `-no-cache` to force a full rescan.
- **Running sessions**: `sesi` asks `claude agents --json` which sessions are running and marks them:
  - `● bg · <state>`: a background session. Enter runs `claude attach <id>` instead of resuming, which would start a second copy.
  - `● open · <status>`: open in another terminal. Enter asks first (`y` resumes a second copy; any other key cancels).
  - In `-l` output the last column is `bg:<id>:<state>`, `open:<status>` or `-`.
  - If `claude agents` fails, the picker says so and nothing is marked.
- **Resume**: `sesi` changes to the session's working directory and replaces itself with `claude --resume <id>`. If that directory no longer exists, it exits with an error instead.

`sesi` only reads `~/.claude/projects`; it never modifies session files.
