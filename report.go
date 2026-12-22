package main

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const summaryWidth = 100

var summaryFields = []string{"command", "file_path", "notebook_path", "pattern", "description", "query", "url", "path", "prompt"}

type agent struct {
	Label  string
	Path   string
	Budget int64
}

type options struct {
	Last     int
	Deploys  []string
	Patterns []*pattern
	MaxIdle  time.Duration
}

type reportStatus struct {
	AllEnded bool
	AllIdle  bool
}

func reportAll(output io.Writer, agents []agent, settings options, now time.Time) (reportStatus, error) {
	status := reportStatus{AllEnded: true, AllIdle: settings.MaxIdle > 0}
	for _, watched := range agents {
		parsed, err := readTranscript(watched.Path)
		if err != nil {
			return reportStatus{}, err
		}
		writeReport(output, watched, parsed, findBreaches(parsed.ToolCalls, settings.Patterns, settings.Deploys), settings.Last, now)
		status.AllEnded = status.AllEnded && parsed.Ended
		idle := parsed.Ended || (len(parsed.Background) == 0 && !parsed.LastEntry.IsZero() && now.Sub(parsed.LastEntry) > settings.MaxIdle)
		status.AllIdle = status.AllIdle && idle
	}
	return status, nil
}

func writeReport(output io.Writer, watched agent, parsed *transcript, breaches []breach, last int, now time.Time) {
	fmt.Fprintf(output, "%s  %s\n", watched.Label, watched.Path)
	fmt.Fprintf(output, "  spend %s, %d calls, context %s\n", spendText(parsed.Tokens, watched.Budget), parsed.Calls, formatTokens(parsed.Context))
	fmt.Fprintf(output, "  %s\n", stateText(parsed, now))
	calls := parsed.ToolCalls
	if len(calls) > last {
		calls = calls[len(calls)-last:]
	}
	fmt.Fprintf(output, "  last %d calls:\n", len(calls))
	for _, call := range calls {
		fmt.Fprintf(output, "    %s %s %s -> %s\n", clock(call.At), printable(call.Name), inputSummary(call.Input), resultSummary(call.Result))
	}
	if len(breaches) == 0 {
		fmt.Fprintln(output, "  breaches: none")
		return
	}
	fmt.Fprintf(output, "  breaches: %d\n", len(breaches))
	for _, found := range breaches {
		fmt.Fprintf(output, "    block %d %s: %s %s %s\n", found.Pattern.Block, found.Pattern.Title, clock(found.Call.At), printable(found.Call.Name), inputSummary(found.Call.Input))
	}
}

func spendText(tokens, budget int64) string {
	if budget <= 0 {
		return formatTokens(tokens)
	}
	text := fmt.Sprintf("%s of %s (%d%%)", formatTokens(tokens), formatTokens(budget), tokens*100/budget)
	switch {
	case tokens > budget:
		return text + " OVER BUDGET"
	case tokens*2 >= budget:
		return text + " past half"
	}
	return text
}

func stateText(parsed *transcript, now time.Time) string {
	parts := []string{"last entry " + sinceText(parsed.LastEntry, now)}
	if parsed.Ended {
		parts = append(parts, "ended")
	}
	if len(parsed.Background) > 0 {
		parts = append(parts, "waiting on background task "+printable(strings.Join(parsed.Background, ", ")))
	}
	if parsed.Unreadable > 0 {
		parts = append(parts, fmt.Sprintf("%d unreadable lines", parsed.Unreadable))
	}
	return strings.Join(parts, "; ")
}

func clock(at time.Time) string {
	return at.UTC().Format("15:04:05Z")
}

func sinceText(at, now time.Time) string {
	if at.IsZero() {
		return "unknown"
	}
	return fmt.Sprintf("%ds ago", int64(now.Sub(at)/time.Second))
}

func inputSummary(input map[string]any) string {
	for _, field := range summaryFields {
		if value, ok := input[field].(string); ok && value != "" {
			return oneLine(value)
		}
	}
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if value, ok := input[key].(string); ok && value != "" {
			return oneLine(value)
		}
	}
	return "(no input)"
}

func resultSummary(result *toolResult) string {
	if result == nil {
		return "(no result yet)"
	}
	text := oneLine(result.Text)
	if text == "" {
		text = "(empty)"
	}
	if result.IsError {
		return "error: " + text
	}
	return text
}

func printable(text string) string {
	return strings.Map(func(character rune) rune {
		if character < 0x20 || (character >= 0x7f && character <= 0x9f) || character == utf8.RuneError {
			return '?'
		}
		return character
	}, text)
}

func oneLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	line := printable(strings.TrimSpace(lines[0]))
	more := len(lines) > 1
	if runes := []rune(line); len(runes) > summaryWidth {
		line = string(runes[:summaryWidth])
		more = true
	}
	if more {
		line += " …"
	}
	return line
}

func formatTokens(count int64) string {
	switch {
	case count >= 1_000_000:
		return strconv.FormatFloat(float64(count)/1_000_000, 'f', 1, 64) + "M"
	case count >= 1_000:
		return strconv.FormatFloat(float64(count)/1_000, 'f', 1, 64) + "k"
	}
	return strconv.FormatInt(count, 10)
}

func parseTokens(value string) (int64, error) {
	multiplier := 1.0
	number := value
	switch {
	case strings.HasSuffix(value, "M"), strings.HasSuffix(value, "m"):
		multiplier, number = 1_000_000, value[:len(value)-1]
	case strings.HasSuffix(value, "k"), strings.HasSuffix(value, "K"):
		multiplier, number = 1_000, value[:len(value)-1]
	}
	parsed, err := strconv.ParseFloat(number, 64)
	if err != nil || parsed <= 0 || parsed*multiplier > 1e15 {
		return 0, fmt.Errorf("budget %q must be a positive token count such as 25M, 500k or 200000", value)
	}
	return int64(parsed * multiplier), nil
}
