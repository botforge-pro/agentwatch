package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
)

var buildVersion string

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, time.Now, time.Sleep))
}

func run(args []string, output, errorOutput io.Writer, now func() time.Time, wait func(time.Duration)) int {
	flags := flag.NewFlagSet("agentwatch", flag.ContinueOnError)
	flags.SetOutput(errorOutput)
	budget := flags.String("budget", "", "token budget for agents without their own, such as 25M")
	last := flags.Int("last", 5, "number of last tool calls to show")
	interval := flags.Duration("watch", 0, "print the report every interval until all agents end, such as 10m")
	maxIdle := flags.Duration("max-idle", 30*time.Minute, "with --watch, stop once every agent has written nothing for this long; 0 never stops")
	version := flags.Bool("version", false, "print version")
	var deploys []string
	flags.Func("deploys", "repository where a push deploys; repeat for several", func(value string) error {
		absolute, err := filepath.Abs(value)
		if err != nil {
			return err
		}
		deploys = append(deploys, absolute)
		return nil
	})
	flags.Usage = func() {
		fmt.Fprintln(errorOutput, "Usage: agentwatch [options] [LABEL[:BUDGET]=]TRANSCRIPT...")
		fmt.Fprintln(errorOutput, "TRANSCRIPT is the JSONL file an Agent tool result names as output_file.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *version {
		fmt.Fprintln(output, programVersion())
		return 0
	}
	if flags.NArg() == 0 || *last < 0 || *interval < 0 || *maxIdle < 0 {
		flags.Usage()
		return 2
	}
	agents, err := parseAgents(flags.Args(), *budget)
	if err != nil {
		fmt.Fprintln(errorOutput, err)
		return 2
	}
	patterns, err := loadPatterns(patternsYAML)
	if err != nil {
		fmt.Fprintln(errorOutput, err)
		return 1
	}
	settings := options{Last: *last, Deploys: deploys, Patterns: patterns, MaxIdle: *maxIdle}
	if err := watch(output, agents, settings, *interval, now, wait); err != nil {
		fmt.Fprintln(errorOutput, err)
		return 1
	}
	return 0
}

func watch(output io.Writer, agents []agent, settings options, interval time.Duration, now func() time.Time, wait func(time.Duration)) error {
	for {
		current := now()
		if interval > 0 {
			fmt.Fprintf(output, "== %s ==\n", current.UTC().Format(time.RFC3339))
		}
		status, err := reportAll(output, agents, settings, current)
		if err != nil {
			return err
		}
		if interval == 0 || status.AllEnded {
			return nil
		}
		if status.AllIdle {
			fmt.Fprintf(output, "stopping: no agent has written for more than %s\n", settings.MaxIdle)
			return nil
		}
		wait(interval)
	}
}

func parseAgents(args []string, defaultBudget string) ([]agent, error) {
	agents := make([]agent, 0, len(args))
	for _, arg := range args {
		watched := agent{Path: arg}
		budget := defaultBudget
		if name, path, found := strings.Cut(arg, "="); found && !strings.Contains(name, "/") {
			watched.Path = path
			watched.Label = name
			if label, own, hasBudget := strings.Cut(name, ":"); hasBudget {
				watched.Label = label
				budget = own
			}
		}
		if watched.Path == "" {
			return nil, fmt.Errorf("argument %q names no transcript", arg)
		}
		if watched.Label == "" {
			watched.Label = strings.TrimSuffix(filepath.Base(watched.Path), filepath.Ext(watched.Path))
		}
		if budget != "" {
			tokens, err := parseTokens(budget)
			if err != nil {
				return nil, fmt.Errorf("agent %s: %w", watched.Label, err)
			}
			watched.Budget = tokens
		}
		agents = append(agents, watched)
	}
	return agents, nil
}

func programVersion() string {
	if buildVersion != "" {
		return buildVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
