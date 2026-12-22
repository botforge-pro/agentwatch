# agentwatch

Read the transcripts of running Claude Code subagents and print, for each one,
what it has spent, what it last ran and got back, what it waits for, and which
rule breaches its log shows. It only reads and prints: it never changes a file
and never stops an agent.

[![Go Reference](https://pkg.go.dev/badge/github.com/botforge-pro/agentwatch.svg)](https://pkg.go.dev/github.com/botforge-pro/agentwatch)

## Install

With Go:

```sh
go install github.com/botforge-pro/agentwatch@latest
```

Or download the binary for your OS and architecture from
[Releases](https://github.com/botforge-pro/agentwatch/releases). Rename it to
`agentwatch`, run `chmod +x agentwatch`, and put it in a directory on your `PATH`.

## Use

```sh
agentwatch --budget 20M /path/to/agent.output
agentwatch --budget 20M --last 8 builder=/path/to/a.output critic:5M=/path/to/b.output
agentwatch --watch 10m --deploys ~/Developer/site builder=/path/to/a.output
```

Each argument is a transcript: the JSONL file that the `Agent` tool's result
names as `output_file`. Write it as `LABEL=FILE` to name the agent and
`LABEL:BUDGET=FILE` to give it its own budget; otherwise the label is the file
name and the budget is `--budget`. Budgets are token counts such as `25M`,
`500k` or `200000`.

Options:

- `--budget` — token budget for agents without their own;
- `--last` — how many of the last tool calls to show, 5 by default;
- `--deploys` — a repository where a push deploys; repeat for several;
- `--watch` — print the report every interval until all agents have ended.
  Run it under the Claude Code `Monitor` tool to get each report as an event.

Exit status is 0 after a report, 1 when a transcript cannot be read, and 2 on
a usage error.

## What each line means

```text
builder  /path/to/a.output
  spend 15.7k of 20.0k (78%) past half, 5 calls, context 5.0k
  last entry 39s ago; waiting on background task bg1
  last 3 calls:
    10:00:15Z Bash make serve -> Command moved to background with ID: bg2
    10:02:18Z TaskStop bg2 -> Stopped task bg2
    10:02:21Z Read /work/demo/main.go -> (no result yet)
  breaches: 1
    block 53716 polling with sleep: 10:01:02Z Bash sleep 30; gh run list
```

- The first line is the label and the transcript.
- `spend` is the sum, over every model call, of `input_tokens`,
  `cache_read_input_tokens` and `cache_creation_input_tokens`. A call written
  as several records counts once. With a budget it shows the share and adds
  `past half` from 50% and `OVER BUDGET` past 100%. `calls` is the number of
  model calls, and `context` is the input of the last one.
- The state line gives the seconds since the last record, `ended` once the
  agent finished its turn or handed back its report, and the background tasks
  it started that have neither been stopped nor reported finished.
- Each call line gives the time in UTC, the tool, one line of its input and,
  after `->`, one line of what came back. `(no result yet)` means the agent is
  waiting on that call; `error:` marks a failed one.
- Each breach line names the wiki block of the rule, what was found, and the
  call it came from. The block is in
  [the development wiki](https://wikilayer.org/smee-again/codestyle).

## Breaches

The patterns are data in [`patterns.yaml`](https://github.com/botforge-pro/agentwatch/blob/main/patterns.yaml):

- polling with `sleep` in a Bash command;
- a file written in the session scratchpad, or a script written there or run
  from it; redirected command output is allowed;
- code edited by a script: `python3` with `.replace(`, `sed -i` with the `g`
  flag, `perl -i`;
- `git commit -a`, `git commit --amend`, a forced push, `git stash` without
  paths, `git reset --hard`, `rm -rf`;
- `git push` in a repository given by `--deploys`, judged by the agent's
  working directory, a `cd` earlier in the command, or `git -C`.

Bash commands are matched after `$NAME` is replaced by a value the same
command assigns. Git and `rm` patterns ignore quoted text, so a commit message
does not count. A line still being written at the end of a transcript is left
for the next read.

Transcripts hold private project content. The tool prints only to the
terminal, and tests use short made-up fixtures.
