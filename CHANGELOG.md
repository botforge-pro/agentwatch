# Changelog

## [0.1.0] - 2026-12-22

### Added

- Read Claude Code subagent transcripts and print, for each agent, its token
  spend against a budget, its last tool calls with what came back, how long
  ago it last wrote, the background tasks it waits on, and rule breaches
  visible in its log.
- Install with `go install github.com/botforge-pro/agentwatch@v0.1.0`, then run
  `agentwatch --budget 20M builder=/path/to/agent.output`.
- Breach patterns in `patterns.yaml`, each naming its wiki block: polling with
  `sleep`, scripts and files in the session scratchpad, code edited by a
  script, `git commit -a`, `--amend`, forced push, `git stash` without paths,
  `git reset --hard`, `rm -rf`, and `git push` in a repository given by
  `--deploys`.
- `--watch 10m` repeats the report until every agent has ended, or until no
  agent has written for `--max-idle` (30m by default).
- Unreadable transcript lines are skipped and counted, and control
  characters from the transcript are printed as `?`.
- Commands inside `bash -c`, `sh -c`, `zsh -c`, `eval` and `ssh` are checked
  as commands of their own.
