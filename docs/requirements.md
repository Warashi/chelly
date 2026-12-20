# Requirements

## Overview

chelly is a CLI tool for managing a personal container-based development environment.

## Commands

### `chelly build [--no-cache]`

Build the chelly container image.

- Reads the build context from `$XDG_CONFIG_HOME/chelly` (default: `$HOME/.config/chelly`)
- Auto-detects the container runtime: tries `container`, `podman`, `docker` in order
- `--no-cache`: disables the build cache

### `chelly run [--handoff NAME] [--profile NAME] [--workspace NAME] [--session-name NAME] [--] [command [args...]]`

Run a command inside the chelly container.

- Uses only the locally built `chelly:latest` of the configured runtime and never pulls it from a registry
  - Podman and Docker: passes `--pull=never`; a `--pull` option in `runtime_options` for `run` is rejected as an error
  - Apple container: `run` has no pull policy option (verified against 1.4.1), so only the pre-exec existence check below applies and an image removed between the check and the start could still be pulled
  - Container commands other than `container`, `podman`, and `docker` are rejected instead of running with the runtime's default pull policy
- Checks that the image exists before starting; when it is missing, fails without touching a registry and tells the user to run `chelly build` (no automatic build, no fallback image)
  - Podman and Docker use `image ls -q chelly:latest`, so a failing check (daemon unreachable, permission denied) is reported as that failure, not as a missing image
  - Apple container uses `image inspect chelly:latest`; a non-zero exit is reported as a missing image with the runtime's stderr shown (exit code semantics not yet verified on macOS)
  - The check writes nothing to stdout
- Prints only the error, not the command usage, when `run` fails before starting the container
- When no command is given, delegates command resolution to the container runtime, preserving the image's `ENTRYPOINT` and `CMD`
- Mounts the current directory at the same path inside the container, unless `mount_cwd` is false
- When run inside a linked Git worktree, also mounts the parent directory of the Git common dir at the same path inside the container, unless `mount_cwd` is false
- If Git metadata cannot be resolved, continues without the linked worktree mount
- Sets the container workdir to the current directory (configurable); with `mount_cwd` false and no `workdir`, fails without starting
- Inherits configured environment variables from the `chelly run` process into the container
- Passes configured dotenv files to the container runtime as `--env-file` flags, in configuration order (see `env_files` below)
- Keeps stdin attached for both terminal and piped protocols; adds `--tty` only when stdin and stdout are TTYs
- Passes `--init` by default so the runtime's init process is PID 1 and reaps orphaned processes; the same flag is used on Podman, Docker, and Apple container. Setting `init = false` omits it, e.g. to join a shared PID namespace, which Podman refuses with `--init`. When the host has no init binary, the runtime's own start failure is shown as is
- Replaces the `chelly` process with the container runtime, so the runtime's exit status, signal handling, TTY behavior, and process ownership pass through to the caller
- Parses its own flags only before the command, so flags after the command go to the command
- `--profile NAME` selects the profile NAME (see `profiles` below); without it, the profile `default` applies when configured. An unknown or empty NAME fails without starting
  - Appends the profile's `run_args` after the `runtime_options` for `run`; a `--pull` among them is rejected
  - Runs the profile's `pre_run` commands in order right before starting the container, after the busy check, in the current directory, with their output on stderr; a failing command stops the run. They see `CHELLY_AGENT_PROFILE` (the profile name), `CHELLY_SESSION_NAME`, `CHELLY_RUN_MOUNTS` (the `additional_mounts` of the run, including `--workspace`, comma-separated), `CHELLY_RUN_CLONES` (the subpaths of the mounted clones in `handoff_volume`, comma-separated), and `CHELLY_HANDOFF_VOLUME`
- `--workspace NAME` adds the `additional_mounts` of the configured workspace NAME after the configured ones; an unknown or empty NAME fails without starting
- Mounts each clone of `handoff_always` (`<ghq path>/<ID>` below `handoff_root`) at `<handoff_ghq_root>/<ghq path>` as a subpath of `handoff_volume`, after the workspace mounts; fails without starting when one is missing or malformed. The clones are found by listing the volume in one container of the `handoff` profile, as `chelly handoff` would, before the image is run
- `--handoff NAME` also mounts every clone of the handoff NAME that way
  - Clones are the first directories with `.git` below `handoff_root`, found without following symlinks; the ghq path has at least two components
  - A clone of NAME in the project of a `handoff_always` clone is skipped with a warning, unless it is that clone, which is mounted once
  - `main` and `master` name no handoff; they start a run without their clones and a warning
  - Fails without starting when no clone of NAME is mounted, every one being skipped or none existing, or NAME is invalid or empty
- Without a `workdir`, which `mount_cwd` false leaves unset, starts in the first mounted clone, and fails without starting when no clone is mounted
- Labels the container `io.github.warashi.chelly.clones` with a JSON array of the clones of NAME, as paths below `handoff_root`; the `handoff_always` clones are shared by several sessions and left out
- Refuses to start while another running container is labeled with a clone the run writes to. Busy clones are rechecked every 0.5 s for 10 s, because a restarted agent starts before the runtime removes its old container. Labeled containers are listed with `ps --quiet --filter label=…` and their labels read with `inspect`; when `ps` fails, the run does not start, and a non-zero `inspect` still counts what it printed, because a container that stops in between makes it fail
- Sets `CHELLY_SESSION_NAME` in the container, e.g. for the entrypoint to hand it to the agent. The name is `--session-name NAME` (an empty NAME fails), else the handoff NAME when `--handoff` collected clones, else `<repo> / <handoff name>` of the first clone when `mount_cwd` is false, else the name of the Git working tree around the current directory, else the name of the current directory
- Completes `--handoff` with the names it would collect, described by their projects, `--profile` with the configured profiles, and `--workspace` with the configured workspaces
- Refuses clones, as an error before starting, on runtimes that cannot mount a subpath of a volume: Apple container

### `chelly config list`

Print all current effective configuration values in TOML format.

- Shows the resolved configuration after applying config file and environment variable overrides

### `chelly config get <key>`

Print the effective value of a single configuration key.

- `key`: one of `container_cmd`, `config_home`, `workdir`, `init`, `mount_cwd`, `additional_mounts`, `inherit_env`, `env_files`, `handoff_root`, `handoff_volume`, `handoff_ghq_root`, `handoff_always`, or `runtime_options.<runtime>.<subcommand>`
- For `additional_mounts`, `inherit_env`, `env_files`, `handoff_always`, and `runtime_options.<runtime>.<subcommand>`, prints values as a comma-separated string
- `profiles` and `workspaces` print the sorted names of the configured profiles and workspaces as a comma-separated string; `set` does not accept them

### `chelly config set <key> <value>`

Write a key-value pair to `config.toml`.

- Creates the config file and its directory if they do not exist
- For `additional_mounts`, `inherit_env`, `env_files`, `handoff_always`, and `runtime_options.<runtime>.<subcommand>`, `value` is a comma-separated list
- For `init` and `mount_cwd`, `value` is a boolean (`true`/`false`) and is written as a TOML boolean
- Environment variable overrides still take precedence when reading back via `list`/`get`

### `chelly handoff`

Move Git history between the owner's repository and agent clones that live in a separate handoff root, so that an agent works on its own copy and the owner reviews and takes its commits.

Each handoff has a NAME chosen by the owner and an ID derived from it. The ID is used as the clone directory, the remote name suffix, and the bundle file name.

- A NAME that matches `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`, does not start with `x-`, and is a valid Git ref component (no `..`, no trailing `.` or `.lock`) is its own ID
- Any other NAME becomes `x-` followed by the lowercase hex of its UTF-8 bytes; such IDs longer than 200 bytes are rejected
- NAMEs with control characters are rejected

The owner's repository must be below a ghq root (`ghq.root`, default `~/ghq`); its clones live in the volume `handoff_volume`, which only containers see, at `<handoff_root>/<ghq path>/<ID>` where they mount it. The owner reaches a clone only through bundles and the scripts below, so the host never runs Git in a clone. The only state is the remote `handoff-<ID>` in the owner's repository: its URL is `<git common dir>/chelly-handoff/<ID>.bundle`, and `remote.handoff-<ID>.chelly-{base,branch,workspace,sent,fetched-base}` record the rest, so a linked worktree reaches the same clone. NAME defaults to the checked out branch.

Everything that touches a clone runs on the agent side as `bash` in the chelly container, with the same image, `additional_mounts`, `env_files`, and `runtime_options` as `chelly run`, and:

- with `handoff_volume` mounted at `handoff_root`, which is the working directory, and nothing of the current directory mounted
- with the profile `handoff` instead of `default`: its `run_args` are appended and its `pre_run` commands run once per command in the current directory, before any container starts, seeing `CHELLY_HANDOFF_VOLUME` and an empty `CHELLY_RUN_CLONES`
- only on runtimes that can mount a subpath of a volume (podman and docker), since `run` mounts the clones that way

- never with `--tty`; stdin is a pipe or empty
- without `SSH_AUTH_SOCK`, `SSH_AGENT_PID`, and `GIT_{AUTHOR,COMMITTER}_{NAME,EMAIL}`, even when `inherit_env` lists them
- with Git ignoring the global and system configuration, and with background maintenance and the untracked cache disabled
- refusing clone paths outside `<handoff_root>/<ghq path>/<ID>`
- counting a submodule on another commit as an uncommitted change, but not changes inside submodules, whose work is never collected

#### Working on several handoffs

`fetch`, `update`, and `remove` take several NAMEs, and `create`, `fetch`, `log`, `take`, `update`, `send`, and `remove` take `--repo DIR` (repeatable) to work in those repositories instead of the current one. With `--every-repo`, all of them but `create` work in every repository that has a clone of one of the NAMEs, as found by `list --all`. With more than one target, each is preceded by a `== DIR NAME` line, a failure is reported and the rest still run, and the command fails if any target failed.

#### `chelly handoff list [--all] [--json]`

List the handoffs of the current repository: those recorded as remotes and those with a clone under `<handoff_root>/<ghq path>`. With `--all`, list every clone under `handoff_root` instead, finding each owner repository below the ghq roots. All clones are inspected in a single agent run, and each owner repository is read with the same number of Git commands however many handoffs it has. Each entry has a state:

| State       | Meaning                                                  |
|-------------|----------------------------------------------------------|
| `idle`      | the clone's HEAD is the base                             |
| `unfetched` | the clone's HEAD is not in the owner's repository        |
| `fetched`   | the clone's HEAD is in the owner's repository            |
| `dirty`     | the clone has uncommitted changes                        |
| `missing`   | recorded, but the clone is gone (not shown by `--all`)   |
| `orphan`    | a clone without a record or without an owner repository |

The default output is a table; `--json` prints an array of objects with `repo`, `owner`, `name`, `id`, `clone`, `state`, `head`, `branch`, `dirty`, `base`, and `recordedBranch`, sorted by repository and ID for `--all`.

#### `chelly handoff create [NAME [COMMIT]] [--pr NUMBER]`

Clone HEAD into a new clone on the current branch (or on a branch named after the ID when HEAD is detached) and record the remote. Initialized submodules are sent at their gitlinks; uninitialized ones are skipped with a warning. With COMMIT, clone that commit without moving HEAD and without sending submodules. Prints the clone path. Fails when the remote exists or outside a ghq root.

With `--pr NUMBER`, for reviewing a pull request: `gh pr view` (with prompts disabled) gives its head commit and URL, `refs/pull/NUMBER/head` is fetched from the repository in that URL, which holds it even for a fork, and the head is cloned as with COMMIT. NAME defaults to `<repository>-pr-NUMBER`, with the repository name from that URL, so that `run --handoff` does not gather pull requests of other repositories with the same number; COMMIT and more than one repository are refused.

#### `chelly handoff fetch [NAME]`

Collect the commits between the base and the clone's HEAD, whichever branch the agent is on, into `refs/remotes/handoff-<ID>/<branch>` (the recorded branch when detached), after deleting the remote's older refs. Fails when the agent made no commits or the clone has uncommitted changes. Then checks the range:

- The check starts at the nearest ancestor among the base and the commits recorded by `send`, never at refs in the clone, and is recorded as `chelly-fetched-base`
- Every commit must have exactly the previous commit as parent; merges and new gitlinks are rejected
- Each path a commit adds, including paths removed again later, is matched against the base's `.gitignore` files and the owner's global and info excludes; matches are printed as `ignored addition: …` lines and the command exits non-zero with the commits fetched for review
- A tip that passes is recorded as `chelly-checked`; a failing check removes the record

#### `chelly handoff log [NAME [GIT-LOG-ARGS...]]`

Run `git log` on the fetched range, from `chelly-fetched-base` to the fetched ref, with the arguments after NAME (flags included, an optional `--` before them dropped) and the terminal, pager, and colors of the owner, so `--repo` and `--every-repo` go before NAME. Only `--every-repo` starts the agent, to find the repositories; each repository gets its own `git log`.

#### `chelly handoff archive [--repo DIR] NAME [PATH...]`

Write the regular files of the clone's HEAD below the PATHs (every file without PATHs) to stdout as a tar, without fetching or touching the owner's repository, e.g. for a monitor that reads what the agent committed. Files are read from Git objects as committed: uncommitted changes, symlinks, and submodules are left out, and no filter or attribute of the clone applies. Fails without the handoff's remote or clone.

#### `chelly handoff take [NAME [COMMIT...]] [--force] [--no-update]`

Cherry-pick the fetched range, or only the given COMMITs of it in history order, onto HEAD without fast-forwarding, so the commits are recreated with the owner's Git configuration, including signing. Commits the agent made empty are kept, and commits that become empty, such as ones taken before, are skipped.

- Fails without a fetched range, and unless `--force` when the fetched tip is not `chelly-checked`
- When cherry-pick stops on a conflict, it is left in progress and the command fails, naming `git cherry-pick --continue` and `git cherry-pick --abort` followed by `send`
- Afterwards runs `update`, except with `--no-update`, with COMMITs, or when the recorded branch is not checked out; it then prints why the clone stays
- COMMITs need a single repository

#### `chelly handoff update [NAME]`

Reset the clone to the tip of the recorded branch (or HEAD when none is recorded), send changed submodules (overwriting changes inside them), record the tip as the new base, and delete the remote's refs. The clone returns to its recorded branch and a branch the agent created is deleted. Fails while the clone has commits not fetched yet or uncommitted changes; prints that it is up to date when the clone is already on that tip and branch.

#### `chelly handoff send [NAME [REF...]]`

Place each REF (default: the recorded branch, or HEAD) at `refs/remotes/upstream/<branch>` in the clone, replacing earlier ones, without touching the clone's HEAD, index, or work tree, and record the commits as trusted starting points for `fetch`. REF must be a branch or a remote-tracking branch other than `handoff-*`, and REFs need a single repository. Submodules are not sent.

#### `chelly handoff remove [NAME] [--force]`

Delete the clone, its now empty parent directories, the remote, and the bundle. Without `--force`, fails while the clone has commits not fetched yet or uncommitted changes. A missing clone or remote is not an error.

#### `chelly handoff where`

Print `<handoff_root>/<ghq path>` for the current repository.

#### `chelly handoff id NAME`

Print the ID of NAME. Works outside a repository.

#### `chelly handoff name ID`

Print the NAME whose ID is ID. Fails for strings that `id` never produces (for example `x-6d61696e`, because the ID of `main` is `main`).

#### `chelly handoff agent`

Start the agent container that the other handoff commands would each start, print `CHELLY_HANDOFF_AGENT_CONTAINER=<container>` on a line, and keep the container until stdin closes. Handoff commands run with that variable set run their scripts in it without the image check, the `pre_run` commands, and a container start of their own; `run` does not use it. Ignores the interrupt signal, so a Ctrl+C typed in the terminal it shares does not end it.

## Program status

`build`, `run`, and the `handoff` commands `create`, `fetch`, `take`, `update`, `send`, and `remove` tell the terminal what they are doing with [OSC 7501](https://superlogical.com/rex/docs/build/program-status) (revision 0.4), so that a terminal that knows it shows the state of the command, e.g. in its tab.

- Reports go to stderr, and only when stderr is a terminal; the terminal is not asked whether it knows the protocol
- A report names the program `chelly` and carries the command, e.g. `chelly build`, as its message
- `build` and the `handoff` commands report `working`, then `done`, or `error` with the error
- `run` reports `working` until the container starts and then clears every report on the terminal, because the runtime replaces `chelly` and nothing would end the report; a run that fails before that reports `error` with the error
- With more than one target, a `handoff` command reports each target it starts as `(n/m)` in the message, with the share of the targets already finished as the progress

## Configuration

Config file: `$XDG_CONFIG_HOME/chelly/config.toml` (default: `$HOME/.config/chelly/config.toml`)

Environment variables override config file values.

| TOML key               | Environment variable           | Default                      | Description                                          |
|------------------------|--------------------------------|------------------------------|------------------------------------------------------|
| `container_cmd`        | `CHELLY_CONTAINER_CMD`         | auto-detect                  | Container runtime command (`container`/`podman`/`docker`) |
| `config_home`          | `CHELLY_CONFIG_HOME`           | `$XDG_CONFIG_HOME/chelly`    | Build context directory                              |
| `workdir`              | `CHELLY_WORKDIR`               | current directory, or none without `mount_cwd` | Working directory inside the container |
| `init`                 | `CHELLY_INIT`                  | `true`                       | Pass `--init` to `run`                               |
| `mount_cwd`            | `CHELLY_MOUNT_CWD`             | `true`                       | Mount the current directory and the linked worktree's common parent in `run`; false keeps host paths out, e.g. when the runtime is remote |
| `additional_mounts`    | `CHELLY_ADDITIONAL_MOUNTS`     | (empty)                      | Additional volume mounts (`host:container` format, comma-separated for env var) |
| `inherit_env`          | `CHELLY_INHERIT_ENV`           | (empty)                      | Environment variable names inherited from `chelly run` into the container |
| `env_files`            | `CHELLY_ENV_FILES`             | (empty)                      | Dotenv files passed to the container runtime via `--env-file` (see below) |
| `runtime_options`      | `CHELLY_RUNTIME_OPTIONS_<RUNTIME>_<SUBCOMMAND>` | (empty)      | Extra arguments for a specific container runtime and subcommand (see below) |
| `handoff_root`         | `CHELLY_HANDOFF_ROOT`          | `/var/lib/chelly/handoff`    | Container directory where the containers of `chelly handoff` mount `handoff_volume` |
| `handoff_volume`       | `CHELLY_HANDOFF_VOLUME`        | `chelly-handoff`             | Volume that holds the agent clones of `chelly handoff` |
| `handoff_ghq_root`     | `CHELLY_HANDOFF_GHQ_ROOT`      | `$HOME/ghq`                  | Container directory below which `run` mounts clones at their ghq path |
| `handoff_always`       | `CHELLY_HANDOFF_ALWAYS`        | (empty)                      | Clones, as `<ghq path>/<ID>` (comma-separated for env var), that every `run` mounts |
| `profiles`             | (none)                         | (empty)                      | Profiles `run --profile` selects (see below)        |
| `workspaces`           | (none)                         | (empty)                      | Mount sets `run --workspace` selects (see below)    |

### `runtime_options`

`runtime_options` is a list of `{runtime, subcommand, args}` entries. Each entry's
`args` are inserted into the corresponding container runtime invocation only when
`container_cmd` resolves to a basename matching `runtime`, and the chelly command
being run maps to `subcommand` (`run` for `chelly run`, `build` for `chelly build`).

- `chelly config get`/`set` address a single entry via the key
  `runtime_options.<runtime>.<subcommand>` (e.g. `runtime_options.podman.run`),
  with `value` as a comma-separated list of arguments.
- The environment variable `CHELLY_RUNTIME_OPTIONS_<RUNTIME>_<SUBCOMMAND>`
  (uppercased runtime and subcommand) overrides the corresponding config file
  entry, e.g. `CHELLY_RUNTIME_OPTIONS_PODMAN_RUN`.
- `subcommand` must be one of `run` or `build`.
- Duplicate entries for the same `runtime`/`subcommand` pair are rejected when
  `run`/`build` validate the loaded configuration.
- `run` entries must not contain `--pull` (see `chelly run` above).

### `profiles`

`profiles` maps a profile name to `run_args`, extra runtime arguments for `run`, and `pre_run`, commands given as argument lists and run without a shell before the container starts. Profiles are read only from the config file. `default` applies to `run` without `--profile`, and `handoff` to the containers of `chelly handoff`.

```toml
[profiles.default]
run_args = ["--network=agent-daily"]
pre_run = [["egress-setup"]]

[profiles.handoff]
run_args = ["--network=none"]
```

### `workspaces`

`workspaces` maps a workspace name to the settings `run --workspace NAME` adds. A workspace holds `additional_mounts`. Workspaces are read only from the config file.

```toml
[workspaces.web]
additional_mounts = ["/data/web.json:/etc/claude-code/managed-settings.json:ro"]
```

### `env_files`

`env_files` is a list of dotenv file paths passed to the container runtime as
`--env-file` flags, in configuration order.

- Paths starting with `~` are expanded to the user home directory and treated as absolute paths.
- Relative paths are resolved against the current working directory of `chelly run`.
- A missing file referenced by an absolute path aborts `chelly run` with an error.
- A missing file referenced by a relative path is skipped with a warning on stderr.
- Merge semantics for a variable defined in multiple files are delegated to the
  container runtime; docker and podman apply files in order, so the last file wins.
- Variables listed in `inherit_env` take precedence over `env_files` values,
  because container runtimes prioritize `--env` over `--env-file`.

### Example config file

```toml
container_cmd = "podman"
workdir = "/workspace"
additional_mounts = ["/home/user/.cache:/home/user/.cache"]
inherit_env = ["SSH_AUTH_SOCK", "GITHUB_TOKEN"]
env_files = [".env", "~/.config/chelly/common.env"]

[[runtime_options]]
runtime = "podman"
subcommand = "run"
args = ["--userns=keep-id"]
```
