# Ralph Agent Loop

<details>
<summary>Relevant source files</summary>

- [`scripts/ralph/ralph.sh`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/ralph/ralph.sh)
- [`scripts/ralph/CLAUDE.md`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/ralph/CLAUDE.md)
- [`scripts/ralph/progress.txt`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/ralph/progress.txt)

</details>

`scripts/ralph/` holds a development helper, not a part of the operating system. `ralph.sh` is a 113-line Bash script
that starts a command-line coding agent (`amp` or `claude`) again and again, each time with the same prompt on
standard input, until the agent prints a completion marker or an iteration limit is reached. For the `claude` agent
the prompt is `scripts/ralph/CLAUDE.md`. Every agent run is a new process, so what one run hands to the next has to
live on disk: a story list named `prd.json`, the log `progress.txt` and the working tree itself. Nothing else in the
scope of this wiki calls the script: no target in `Makefile`, no line in `Dockerfile` and no other script mentions it.

This page describes what the script and its prompt say. The prompt is quoted as source material; the script was read,
not run.

## Responsibilities

`scripts/ralph/ralph.sh` does the following itself:

- Parses `--tool` and an iteration limit, and rejects any tool other than `amp` or `claude`.
- Compares the branch named in `prd.json` with the branch it recorded last time. If they differ, it copies the state
  files to a dated folder and starts a new progress log.
- Records the current branch name in `.last-branch`, and creates `progress.txt` if there is none.
- Runs the agent up to `MAX_ITERATIONS` times with the agent's permission prompts switched off, shows its output live
  and keeps a copy in a variable.
- Searches that copy for `<promise>COMPLETE</promise>` and turns the result into the exit status.

It leaves the rest to the agent. The script contains no `git` command, never builds or tests gooos, never writes
`prd.json` and never checks whether a story was really finished. Choosing a story, changing branch, editing, checking,
committing and marking the story as passed are all steps requested in the prompt text.

## Processing flow

```mermaid
flowchart TD
    A["Parse arguments: TOOL=amp, MAX_ITERATIONS=10 by default"] --> B{"TOOL is amp or claude?"}
    B -- no --> X1["Print error, exit 1"]
    B -- yes --> C{"prd.json and .last-branch exist, and the branches differ?"}
    C -- yes --> D["Copy prd.json and progress.txt to ARCHIVE_FOLDER"]
    D --> E["Overwrite progress.txt with a new 3-line header"]
    C -- no --> F
    E --> F["Write branchName to .last-branch if there is one"]
    F --> G["Create progress.txt if it is missing"]
    G --> H{"Iterations left?"}
    H -- no --> X2["Print the limit message, exit 1"]
    H -- yes --> I{"TOOL"}
    I -- amp --> J["scripts/ralph/prompt.md into amp"]
    I -- claude --> K["scripts/ralph/CLAUDE.md into claude"]
    J --> L["OUTPUT captured through tee /dev/stderr"]
    K --> L
    L --> M{"OUTPUT contains the COMPLETE marker?"}
    M -- yes --> X3["Print completed iteration, exit 0"]
    M -- no --> N["sleep 2"]
    N --> H
```

The next diagram follows one iteration with `--tool claude`. The steps inside the agent are what
`scripts/ralph/CLAUDE.md` asks for; the script can neither see nor enforce them.

```mermaid
sequenceDiagram
    participant R as "ralph.sh"
    participant C as "claude process"
    participant P as "prd.json"
    participant L as "progress.txt"
    participant W as "working tree and git"
    R->>C: scripts/ralph/CLAUDE.md on stdin, permission prompts skipped
    C->>P: read stories and branchName
    C->>L: read log, Codebase Patterns first
    C->>W: check out or make the branch
    C->>W: implement one story, run quality checks
    C->>W: commit all changes
    C->>P: set passes to true for that story
    C->>L: append a progress entry
    C-->>R: output, with the marker if every story passes
    R->>R: grep OUTPUT for the marker
```

### Agent invocation

The core of the loop is one command substitution per tool (`scripts/ralph/ralph.sh:OUTPUT`):

```bash
  # Run the selected tool with the ralph prompt
  if [[ "$TOOL" == "amp" ]]; then
    OUTPUT=$(cat "$SCRIPT_DIR/prompt.md" | amp --dangerously-allow-all 2>&1 | tee /dev/stderr) || true
  else
    # Claude Code: use --dangerously-skip-permissions for autonomous operation, --print for output
    # ...
  fi
```

The line left out has the same shape. It runs `claude --dangerously-skip-permissions --print` with
`scripts/ralph/CLAUDE.md` redirected to standard input, and ends in the same `2>&1`, `tee` and `|| true`.

- `2>&1` merges the agent's error output into the captured text.
- `tee /dev/stderr` sends the same text to the terminal while the substitution collects it. The live view therefore
  appears on the script's standard error, while the banners printed with `echo` go to standard output.
- `|| true` keeps `set -e` from ending the script. The status would not reach it anyway: `pipefail` is not set, so the
  status of the pipeline is that of `tee`, not that of the agent.

### Completion check

```bash
  # Check for completion signal
  if echo "$OUTPUT" | grep -q "<promise>COMPLETE</promise>"; then
```

This is a plain substring search over everything the agent printed in that iteration. The prompt's "Stop Condition"
section tells the agent to reply with this marker only when every story has `passes: true`, and to end its response
normally otherwise.

## Key files

| File | Role |
|---|---|
| `scripts/ralph/ralph.sh` | The driver: argument parsing, state rotation, the agent loop and the exit status |
| `scripts/ralph/CLAUDE.md` | The prompt given to `claude` in every iteration. It defines the one-story workflow, the log format and the stop marker |
| `scripts/ralph/progress.txt` | The committed progress log. It holds only the three header lines |

The script also names four paths that are not in the `scripts/ralph/` directory of this snapshot:

| Path variable or name | Use in the script |
|---|---|
| `scripts/ralph/ralph.sh:PRD_FILE` (`prd.json`) | Read with `jq` for `branchName`, and copied when a run is archived |
| `scripts/ralph/ralph.sh:LAST_BRANCH_FILE` (`.last-branch`) | One line, the branch name seen at the latest start |
| `scripts/ralph/ralph.sh:ARCHIVE_DIR` | Parent of the dated folders for earlier runs |
| `prompt.md` | Prompt for `amp`, read only in the `amp` branch of the loop |

## Public API / entry points

The only entry point is the command line:

```bash
# Usage: ./ralph.sh [--tool amp|claude] [max_iterations]
```

| Argument | Effect |
|---|---|
| `--tool NAME` or `--tool=NAME` | Sets `scripts/ralph/ralph.sh:TOOL`. The default is `amp`, "for backwards compatibility" according to its comment |
| A string of digits only | Sets `scripts/ralph/ralph.sh:MAX_ITERATIONS`. The default is 10, and the last number given wins |
| Anything else | Dropped without a message. `--help`, or a misspelled option, therefore starts the loop with the defaults |

| Exit status | Meaning |
|---|---|
| 0 | The marker was found in the output of some iteration |
| 1 | The tool name is invalid, `--tool` is the last argument and has no value, or the limit was reached without the marker |

The two failure messages go to standard output. The missing-value case prints nothing: `shift 2` fails with one
argument left, and `set -e` ends the script there. A caller cannot tell "not finished yet" from "wrong arguments" by
the status alone. Any other failing command outside a condition, such as `mkdir` or a write to `progress.txt`, also
ends the script through `set -e`.

The programs it needs are `bash`, `jq` and the chosen agent, plus standard tools such as `sed`, `seq` and `tee`. It
does not check that they are installed.

## Internal structure

### Where the state lives

All state paths are built from the directory of the script, not from the caller's directory:

```bash
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PRD_FILE="$SCRIPT_DIR/prd.json"
PROGRESS_FILE="$SCRIPT_DIR/progress.txt"
ARCHIVE_DIR="$SCRIPT_DIR/archive"
LAST_BRANCH_FILE="$SCRIPT_DIR/.last-branch"
```

The `cd` runs in a subshell, so the agent still starts in the directory from which `ralph.sh` was called. The prompt
tells the agent that `prd.json` is "in the same directory as this file", but the agent receives the text on standard
input, and the script passes neither a path nor an exported variable. Finding `scripts/ralph/` is left to the agent.

Three of these files act as memory between iterations, with different writers:

| State | Written by | Read by |
|---|---|---|
| `prd.json` | The agent (`passes`); its author is not shown in these sources | The script (`branchName` only) and the agent |
| `progress.txt` | The script (header), the agent (entries) | The agent |
| `.last-branch` | The script | The script, at the next start |

The prompt refers to these parts of the story list: a `branchName`, and user stories with an ID, a title, a priority
and a `passes` flag. No schema for the file appears in the sources, and the script uses only `branchName`.

### Rotation when the branch changes

At startup the script compares the two branch names and rotates the state if both are non-empty and different:

```bash
    # Archive the previous run
    DATE=$(date +%Y-%m-%d)
    # Strip "ralph/" prefix from branch name for folder
    FOLDER_NAME=$(echo "$LAST_BRANCH" | sed 's|^ralph/||')
    ARCHIVE_FOLDER="$ARCHIVE_DIR/$DATE-$FOLDER_NAME"
    
    echo "Archiving previous run: $LAST_BRANCH"
    mkdir -p "$ARCHIVE_FOLDER"
    [ -f "$PRD_FILE" ] && cp "$PRD_FILE" "$ARCHIVE_FOLDER/"
    [ -f "$PROGRESS_FILE" ] && cp "$PROGRESS_FILE" "$ARCHIVE_FOLDER/"
    echo "   Archived to: $ARCHIVE_FOLDER"
```

It then overwrites `progress.txt` with a new header. Three details follow from the code:

- **The archived story list belongs to the new run.** The change is detected because `prd.json` already names the new
  branch. The `cp` that follows copies this same file into the folder named after the old branch. The folder thus
  pairs the old log with the new `prd.json`, and the script keeps no copy of the old one.
- The date is that of the rotation, not of the archived run.
- Only a leading `ralph/` is stripped. A branch such as `feature/x` produces a nested directory, and a second
  rotation away from the same branch on the same day overwrites the first copy.

Rotation needs a readable `branchName`. The expression is `jq -r '.branchName // empty'` with errors discarded and an
empty string as fallback, so a missing `jq`, malformed JSON and a missing field all look the same: no rotation, no
update of `.last-branch`, no message.

### The progress log

The script writes the same three-line header in two places, after a rotation and when the file does not exist:

```bash
  echo "# Ralph Progress Log" > "$PROGRESS_FILE"
  echo "Started: $(date)" >> "$PROGRESS_FILE"
  echo "---" >> "$PROGRESS_FILE"
```

The committed `scripts/ralph/progress.txt` is exactly this header and nothing more:

```text
# Ralph Progress Log
Started: Mon Apr 13 18:16:55 JST 2026
---
```

It contains no story entry, so it gives no evidence of which gooos changes, if any, came from this loop. Because the
file exists, a new checkout does not get a fresh header at its first start: the old "Started" line stays until a
branch change rotates the log.

Below the header the agent is asked to append one entry per story in this shape (`scripts/ralph/CLAUDE.md`, "Progress
Report Format"):

```text
## [Date/Time] - [Story ID]
- What was implemented
- Files changed
- **Learnings for future iterations:**
  - Patterns discovered (e.g., "this codebase uses X for Y")
  - Gotchas encountered (e.g., "don't forget to update Z when changing W")
  - Useful context (e.g., "the evaluation panel is in component X")
---
```

Lessons that apply beyond one story go to a `## Codebase Patterns` section at the top of the same file, which the
prompt tells each new run to read first. This is the loop's way to carry knowledge across processes that share no
conversation. The prompt adds a second, more local channel: notes in instruction files next to the edited code, limited
to reusable knowledge rather than story details or debugging notes.

### The prompt's workflow

`scripts/ralph/CLAUDE.md` fixes one unit of work per iteration: take the highest-priority story with `passes: false`,
implement only that one, check it, commit it, mark it, log it. The commit message format is
`feat: [Story ID] - [Story Title]`.

The numbered order matters for what is left in the tree. The commit is step 8, while setting `passes: true` is step 9
and appending to `progress.txt` is step 10. An agent that follows the order literally leaves those two edits
uncommitted. The next iteration would include them, as it is asked to commit all changes, but after the last story no
iteration follows.

The text is generic. It names no gooos directory, command or test. "Quality checks" are described as "typecheck, lint,
test - use whatever your project requires", its sample patterns mention SQL and UI components, and one section covers
checking UI changes in a browser. In this repository the agent would have to find the equivalents by itself: `lint` and
`verify-globals` in the `Makefile` (see [2 Build System and Toolchain](2-Build-System-and-Toolchain.md)) and the scripts
described in [13 QEMU Test Harnesses](13-QEMU-Test-Harnesses.md).

## Edge cases and invariants

- **The default tool has no prompt in this snapshot.** `TOOL` defaults to `amp`, whose branch reads
  `$SCRIPT_DIR/prompt.md`, and `scripts/ralph/` has no such file. `cat` then prints an error and `amp` gets empty input.
  The script does not stop, because neither failure reaches `set -e`. With the committed files, `--tool claude` is the
  variant that has its prompt.
- **A missing or failing agent uses up the iterations.** The agent's exit status is never examined. If the program is
  not installed, or fails at once, the shell's or the agent's message is captured as `OUTPUT`, the marker is absent, and
  the script sleeps 2 seconds and tries again. With the defaults this gives ten quick failures and then the ordinary
  "reached max iterations" message.
- **The script trusts the marker.** It does not compare the claim with the `passes` flags in `prd.json`. Any output that
  contains the literal string ends the loop with status 0, for example a response that quotes the prompt's stop
  condition.
- **A missing `prd.json` does not stop the loop.** Both branch blocks are guarded by `[ -f "$PRD_FILE" ]`, so the script
  skips them and starts the agent, whose first instruction is to read that file.
- **The limit bounds the number of runs, not their length.** There is no timeout, so an agent that hangs blocks the
  loop. A limit of `0` is accepted: the loop body never runs and the script exits with 1. The digits-only test is also
  what makes the unquoted `$(seq 1 $MAX_ITERATIONS)` safe.
- **"Continuing..." is printed after the last iteration too**, followed by the 2-second sleep, before the limit message.
- **There is no lock.** Two copies of the script started together would share `progress.txt`, `prd.json`,
  `.last-branch` and the working tree.
- **No sandbox.** Both command lines pass a flag that turns off the agent's approval prompts, and the script adds no
  isolation of its own. The agent acts with the rights of the user who started the script. The word "autonomous" in the
  script's comment is meant literally.
- **Redirecting standard error to a regular file loses output.** On Linux `tee /dev/stderr` reopens the target file and
  truncates it, in every iteration. After `./ralph.sh > run.log 2>&1`, the file does not hold the complete log.
  A pipe, as in `./ralph.sh 2>&1 | cat > run.log`, does not have this effect.

## See also

- [1 Overview](1-Overview.md): what gooos itself is
- [2 Build System and Toolchain](2-Build-System-and-Toolchain.md): the build and lint commands of the repository
- [13 QEMU Test Harnesses](13-QEMU-Test-Harnesses.md): the scripts in `scripts/` that do test the kernel

Sources:

- `scripts/ralph/ralph.sh`
- `scripts/ralph/CLAUDE.md`
- `scripts/ralph/progress.txt`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
