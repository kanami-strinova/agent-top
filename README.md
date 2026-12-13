# agent-top

A local terminal dashboard for coding agents, Git changes and repeated errors.
Point it at a working tree. Keep your existing terminals open.

[简体中文](#中文快速上手) · [Controls](#interactive-controls) · [Limits](#what-it-can-see)

```text
AGENT-TOP  DEMO   ~/demo/atlas
  log build            5 consecutive errors   ALERT
  log lint             0 consecutive errors   ok
AGENTS  3     PID       RSS      SCOPE       STATUS
> codex        1425     183 MiB  here        seen
  claude       2871     332 MiB  here        seen
  gemini       4550     240 MiB  other/?     seen
WORKTREE  3 changed   1 protected
  !  M  infra/prod.tf
     M  src/index.ts
    ??  tests/index.test.ts
```

## Try it

With Git and Go 1.26 or newer on your PATH:

```sh
go install github.com/kanami-strinova/agent-top@latest
agent-top --demo
agent-top --repo . --watch infra --watch src/auth --log build=build.log
```

The demo uses fixed sample data and disables controls. Live mode polls every two
seconds. Without a terminal it prints one plain snapshot. Add `--once` for
plain text in a terminal or `--json` for a machine-readable snapshot.

### What it can see

- **Processes.** Matches common Codex, Claude Code, Gemini CLI, Aider and
  OpenCode executables and selected Node entry points. Shows process ID, resident
  memory in MiB, and whether the working directory is inside the selected repo.
  Wrappers may appear twice. Permissions, custom launchers, desktop apps and
  container boundaries can hide processes or working directories. `seen` only
  means the process was detected.
- **Files.** Uses Git porcelain status, including staged changes, untracked
  files and edits that predate startup. Renames appear as two paths.
  Protected paths are highlighted in red. By default these are `.github`,
  `infra` and `migrations`. Supplying `--watch` replaces the defaults.
  Use exact, case-sensitive repository-relative filenames or directory prefixes.
  The dashboard cannot attribute a shared working tree's edits to a particular
  PID. Use separate Git worktrees for isolation.
- **Errors.** Pass one `--log LABEL=FILE` per UTF-8 text log. Relative log paths
  resolve from the shell's working directory. An alert appears when the last
  four nonblank lines all match error words like `failed`, `fatal` or `error`.
  Set `--threshold 3` to change the count. A normal line clears the alert.
  This is a heuristic over the last 64 KiB, so stack traces and structured logs
  may confuse it. Log labels are independent of PIDs. The tool doesn't capture
  terminal output, estimate token spend or send telemetry.

### Interactive controls

Observation is the default. Set `NO_COLOR=1` to suppress colors.

| Key | Action |
| --- | --- |
| Tab | Switch between agents and files |
| j / k | Move selection down / up |
| p | With `--control`, pause or resume the selected process |
| x then x | With `--restore`, stash the selected file's changes |
| q / Ctrl+C | Quit and attempt to resume processes paused here |

Only use controls in a trusted checkout. Check the PID first. Pause targets
one recognized PID with a known working directory inside this repository and
rechecks its start time. Child processes may keep writing. A crash or forced
exit can leave a process suspended. Resume it before quitting if possible.

**Before stashing, stop writers and review the file.** The file must have been
clean at startup, currently be a modified tracked regular file, and HEAD must
still match the initial commit. Staged changes or conflicts anywhere block
the operation. The second `x` runs a path-limited `git stash push`. This saves
all current edits to that file regardless of author. Concurrent writes can
race with Git. Recover with `git stash list`, then `git stash apply 'stash@{N}'`
using the matching entry number.

## Build and test

```sh
go build .
go test -v ./...
go vet ./...
```

Tests create a temporary Git repo and a temporary process for suspend/resume.
The app uses [gopsutil](https://github.com/shirou/gopsutil) and
[Go terminal support](https://pkg.go.dev/golang.org/x/term). MIT licensed.

## 中文快速上手

安装 Git 和 Go 1.26+，执行 `go install github.com/kanami-strinova/agent-top@latest`。
先用 `agent-top --demo` 预览，再进入项目运行：

```sh
agent-top --watch src/auth --watch infra --log test=test.log
```

按 Tab 切换进程和文件，j/k 上下移动，q 退出。日志需自行指定，默认连续四行报错会标红。
同一工作区的改动无法准确归因给某个进程。默认只监控，添加 `--control` 后可用 p 暂停或恢复选中的单个进程，
子进程可能仍在写文件。添加 `--restore` 后连按两次 x，可将启动时干净、当前未暂存的单个文件改动保存到 Git stash。
先停止写入并核对文件，其他人的改动也会一起保存。可通过 `git stash list` 找到对应记录后用 `git stash apply` 恢复。
