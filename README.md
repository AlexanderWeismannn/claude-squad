# Adroit

Adroit is a terminal app that manages multiple coding agents — [Claude Code](https://github.com/anthropics/claude-code), [Codex](https://github.com/openai/codex), [Gemini](https://github.com/google-gemini/gemini-cli), [Aider](https://github.com/Aider-AI/aider) — each in its own isolated git workspace, so you can run several tasks at once and review them side by side.

It is a fork of [claude-squad](https://github.com/smtg-ai/claude-squad), which contributed the tmux-and-git-worktree foundation. The session model, the instance list, theming and most of the interface have since been reworked; see [Differences from claude-squad](#differences-from-claude-squad).

![Screenshot](assets/screenshot.png)

### Highlights

- Complete tasks in the background, including auto-accept mode
- Manage every session from one terminal window
- Review the diff before applying, check changes out before pushing
- Each session gets its own git worktree and branch, so nothing collides
- Each row carries its branch, CI verdict and pull-request state at a glance

### Prerequisites

- [tmux](https://github.com/tmux/tmux/wiki/Installing)
- [gh](https://cli.github.com/) — for CI status and pull-request actions
- [Go](https://go.dev/dl/) 1.23 or newer, to build

Linux (including WSL) and macOS. tmux is the session model, so native Windows is
out; use WSL there. The dev stack needs to see the system's processes and
listening sockets — `ss` or `lsof`, and `ps` — which it finds through `/proc` on
Linux and through `lsof`/`ps` on macOS. Without any of them the readiness lamps
still work; only `own_cwd` (which check owns a port) degrades to "owner not
resolved".

### Installation

Adroit is built from source. There are no published releases, and the upstream
Homebrew formula and installer will get you claude-squad rather than this fork.

```bash
git clone <this repo> adroit && cd adroit
go build -o ~/.local/bin/adroit .
```

To keep `cs` working as well — handy if you came from claude-squad and have
scripts or muscle memory built on it:

```bash
ln -sf ~/.local/bin/adroit ~/.local/bin/cs
```

The binary takes its name from however it was invoked, so help text and usage
come out right under either name.

### Usage

```
Usage:
  adroit [flags]
  adroit [command]

Available Commands:
  completion  Generate the autocompletion script for the specified shell
  debug       Print debug information like config paths
  help        Help about any command
  reset       Reset all stored instances
  theme       Show, list, and change the colour theme
  version     Print the version number

Flags:
  -y, --autoyes          [experimental] If enabled, all instances will automatically accept prompts
  -h, --help             help for adroit
  -p, --program string   Program to run in new instances (e.g. 'aider --model ollama_chat/gemma3:1b')
```

Run it from inside a git repository:

```bash
adroit
```

The default program is `claude`, and it is worth keeping that on its latest version.

**Using other agents:**

- For [Codex](https://github.com/openai/codex), set your key: `export OPENAI_API_KEY=<your_key>`
- Launch a one-off: `adroit -p "codex"`, `adroit -p "aider ..."`, `adroit -p "gemini"`
- Make it the default by editing the config file (find it with `adroit debug`)

### Keys

The menu at the bottom of the screen shows what is available in the current context.

##### Sessions

- `n` — new session
- `N` — new session, prompting for its first message
- `tab` at the name prompt — start on an existing branch, or on none at all
- `D` — kill the selected session
- `↑`/`k`, `↓`/`j` — move between sessions
- `K`, `J` — reorder the selected session in the list

##### Actions

- `↵`/`o` — attach to the session
- `ctrl-q` — detach
- `p` — commit and push the branch
- `c` — checkout: commit, then pause the session and remove its worktree
- `r` — resume a paused session
- `g` — open the session's pull request in a browser
- `u` — update: bring in the commits pushed to the branch since the worktree was
  created. Offered only on a row whose badge says there are some
- `t` — change the colour theme
- `?` — help

##### Navigation

- `tab` — cycle the Preview, Diff and Terminal tabs
- `shift-↑`/`shift-↓` — scroll the active tab; `esc` leaves scroll mode
- `q` — quit

### Configuration

Adroit stores its configuration in `~/.adroit/config.json`, and its worktrees in
`~/.adroit/worktrees`. Find the exact paths with `adroit debug`.

#### Upstream tracking

A worktree is a checkout that nothing updates on its own, so a session opened to
review a branch someone else is still pushing to quietly goes out of date. Adroit
fetches each session's repository at most once a minute and marks the rows that
have drifted: `↓3` for commits waiting on the remote, `⇅3/1` for a history that
has parted company with it (an upstream force-push, usually), and a dim `↑2` for
commits of your own that are not pushed. `u` clears the first two — a
fast-forward, or, for a divergence, a reset that discards the local commits after
naming how many. Both ask first.

It is the one feature that touches the network on a timer, so it can be switched
off:

```json
{ "upstream_status": false }
```

#### Starting from a current base

A new session's branch is cut from wherever the main checkout is sitting, which
is only ever as fresh as the last time you pulled — so a session started on a
week-old `master` begins a week behind, and nothing says so until it surfaces as
a rebase, a conflict, or a CI run against a base that has moved. Before cutting
the branch, Adroit brings the repository's default branch up to date.

It is deliberately narrow. Only the **default** branch: a checkout parked on a
feature branch is parked there on purpose, and a session cut from it branches
from where you left it. Only a **fast-forward**: a default branch carrying local
commits, or with an uncommitted change in the way, is left exactly as it is. And
never fatal — offline, no remote or no upstream, and the session starts from the
current commit as it always did.

Switch it off on a metered connection, or where the default branch is held back
on purpose:

```json
{ "sync_base_branch": false }
```

#### Themes

`adroit theme` lists the built-in themes and `adroit theme use <name>` installs one.
`t` inside the app opens a picker that previews each theme as you move through
it — the interface behind the overlay *is* the preview. Individual roles can be
overridden with a `colors` object in the config file.

#### Profiles

Profiles let you define named program configurations and pick between them when
creating a session. With more than one defined, the creation overlay shows a
picker you navigate with `←`/`→`.

```json
{
  "default_program": "claude",
  "profiles": [
    { "name": "claude", "program": "claude" },
    { "name": "codex", "program": "codex" },
    { "name": "aider", "program": "aider --model ollama_chat/gemma3:1b" }
  ]
}
```

| Field     | Description                                             |
|-----------|---------------------------------------------------------|
| `name`    | Display name shown in the profile picker                |
| `program` | Shell command used to launch the agent for that profile |

With no profiles defined, `default_program` is used directly as the launch
command (the default is `claude`).

A bare name like `"claude"` is resolved on `PATH` at launch, and is what you want
in a config shared between machines. Adroit writes the *resolved* path when it
creates a config — `claude` is often an install only a login shell can find — so
copying that file elsewhere leaves it pointing at a path that does not exist
there. It repairs itself: an absolute program that is missing is looked up again
by name, keeping any arguments after it.

#### Per-repository settings

Some settings are answers about *you* and some are answers about a *project*.
The second kind live under `repos`, keyed by the path of the repository root (the
main checkout, not a worktree — every session of a repository shares them). A
leading `~` is expanded, and anything a repository does not override falls back
to the top-level value:

```json
{
  "branch_prefix": "alexander/",
  "repos": {
    "~/postilize": {
      "branch_prefix": "TASK-",
      "preserve_branch_case": true,
      "dev": { "command": "npm run dev" }
    },
    "~/other-app": {
      "branch_prefix": "",
      "dev": { "command": "cargo watch -x run" }
    }
  }
}
```

| Field                  | Overrides                                        |
|------------------------|--------------------------------------------------|
| `branch_prefix`        | The prefix on branches cut in this repository    |
| `preserve_branch_case` | The case policy for those branch names           |
| `dev`                  | The development stack that runs this repository  |

`"branch_prefix": ""` means *no prefix here*, which is different from leaving the
key out (inherit the global one). A ticket convention is a property of the
project — `TASK-` is the right answer in one repository and noise in every other.

#### The dev stack

`d` runs a project's development stack — servers, watchers, a queue worker — in
the selected session's worktree, and the Run tab shows its output with a
readiness lamp per check. It is a **singleton**: the ports it binds and the
services it talks to are machine-wide, so pointing it at another session tears
the old one down.

```json
{
  "repos": {
    "~/postilize": {
      "dev": {
        "command": "npm run dev",
        "env": { "PORT": "3000" },
        "checks": [
          { "name": "redis", "type": "tcp", "target": "127.0.0.1:6379",
            "start_command": "sudo service redis-server start" },
          { "name": "web", "type": "http", "target": "http://127.0.0.1:3000/",
            "own_cwd": true }
        ],
        "open_url": "http://localhost:3000",
        "ready_timeout_seconds": 240
      }
    }
  }
}
```

| Field                   | Description                                                              |
|-------------------------|--------------------------------------------------------------------------|
| `command`               | One shell command that runs the whole stack, from the worktree root      |
| `env`                   | Added to the inherited environment                                       |
| `checks`                | Readiness lamps, polled together — `tcp` or `http`                       |
| `checks[].start_command`| Run once if that check is down at launch, for a shared service you don't own |
| `checks[].own_cwd`      | Require the process holding the port to be running inside *this* worktree |
| `open_url`              | Opened once, when every lamp is green                                    |
| `ready_timeout_seconds` | Bounds the wait for the lamps (default 180)                              |

A top-level `dev` block still works and applies to any repository with no entry
of its own. With more than one repository in play that is usually not what you
want — `npm run dev` is an answer about one project, and running it in another
repository's worktree fails in ways that have nothing to do with the code in
front of you. An entry that exists but has an empty `command` means "no stack
here" and does *not* fall back.

### Differences from claude-squad

The worktree and tmux foundation is claude-squad's. On top of it:

- **Colour themes**, a semantic palette behind them, a CLI command and an
  in-app picker that previews as you move
- **A readable instance list on a dark terminal**, with named glyphs
- **GitHub CI verdict, pull-request state and mergeability** on each row, and
  `g` to open the pull request
- **Upstream drift on each row**, and `u` to fast-forward or reset a worktree
  onto the branch as it now stands on the remote
- **Each row labelled with the branch its worktree actually has checked out**,
  rather than the one it was created with
- **Sessions that start on an existing branch**, named after that branch
- **Sessions that run in the repository itself**, with no worktree
- **A Terminal tab** alongside Preview and Diff
- **A preview pane that shows the session it says it is showing** — see
  `5fb9800` for the four separate ways it did not

### FAQs

#### Failed to start new session

If you get `failed to start new session: timed out waiting for tmux session`,
update the underlying program (e.g. `claude`) to its latest version.

### How it works

1. **tmux** gives each agent an isolated terminal session
2. **git worktrees** give each session its own branch and checkout
3. A TUI over both, so the set of them is navigable

### License

[AGPL-3.0](LICENSE.md), inherited from claude-squad.
