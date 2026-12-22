package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var fixtureNow = time.Date(2026, 1, 5, 10, 3, 0, 0, time.UTC)

func fixtureText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

func runForTest(t *testing.T, args []string, wait func(time.Duration)) (int, string, string) {
	t.Helper()
	var output, errorOutput bytes.Buffer
	status := run(args, &output, &errorOutput, func() time.Time { return fixtureNow }, wait)
	return status, output.String(), errorOutput.String()
}

func TestReport(t *testing.T) {
	status, output, errorOutput := runForTest(t, []string{"--last", "3", "builder:20k=testdata/spend.jsonl"}, nil)

	require.Equal(t, 0, status, errorOutput)
	assert.Equal(t, `builder  testdata/spend.jsonl
  spend 15.7k of 20.0k (78%) past half, 5 calls, context 5.0k
  last entry 39s ago; waiting on background task bg1
  last 3 calls:
    10:00:15Z Bash make serve -> Command moved to background with ID: bg2
    10:02:18Z TaskStop bg2 -> Stopped task bg2
    10:02:21Z Read /work/demo/main.go -> (no result yet)
  breaches: none
`, output)
}

func TestReportListsBreachesWithTheirCalls(t *testing.T) {
	status, output, errorOutput := runForTest(t, []string{"--budget", "1k", "--deploys", "/srv/site", "testdata/breaches.jsonl"}, nil)

	require.Equal(t, 0, status, errorOutput)
	assert.Contains(t, output, "breaches  testdata/breaches.jsonl\n  spend 2.3k of 1.0k (232%) OVER BUDGET, 23 calls, context 101\n")
	assert.Contains(t, output, "; ended\n")
	assert.Contains(t, output, "  breaches: 16\n")
	assert.Contains(t, output, "    block 12608 code edited by a script: 11:00:06Z Bash sed -i '' 's/oldName/newName/g' main.go\n")
	assert.Contains(t, output, "    block 44972 push to a repository where a push deploys: 11:00:21Z Bash git -C /srv/site push\n")
}

func TestWatchRepeatsUntilAllAgentsEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(fixtureText(t, "testdata/spend.jsonl")), 0o600))
	var waits []time.Duration
	wait := func(interval time.Duration) {
		waits = append(waits, interval)
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		require.NoError(t, err)
		defer file.Close()
		_, err = file.WriteString(`{"type":"assistant","timestamp":"2026-01-05T10:02:50.000Z","message":{"id":"msg_6","stop_reason":"end_turn","usage":{"input_tokens":1,"cache_read_input_tokens":0,"cache_creation_input_tokens":0},"content":[{"type":"text","text":"Done."}]}}` + "\n")
		require.NoError(t, err)
	}

	status, output, errorOutput := runForTest(t, []string{"--watch", "10m", "worker=" + path}, wait)

	require.Equal(t, 0, status, errorOutput)
	assert.Equal(t, []time.Duration{10 * time.Minute}, waits)
	assert.Equal(t, 2, strings.Count(output, "== 2026-01-05T10:03:00Z ==\n"))
	assert.Contains(t, output, "last entry 10s ago; ended; waiting on background task bg1\n")
}

func TestMissingTranscriptFails(t *testing.T) {
	status, _, errorOutput := runForTest(t, []string{"testdata/missing.jsonl"}, nil)

	assert.Equal(t, 1, status)
	assert.Contains(t, errorOutput, "testdata/missing.jsonl")
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"--budget", "lots", "a.jsonl"}, {"name="}} {
		status, _, errorOutput := runForTest(t, args, nil)
		assert.Equal(t, 2, status, args)
		assert.NotEmpty(t, errorOutput, args)
	}
}

func TestParseAgents(t *testing.T) {
	agents, err := parseAgents([]string{"/runs/a1.jsonl", "critic=/runs/a2.jsonl", "builder:5M=/runs/a3.jsonl"}, "25M")
	require.NoError(t, err)
	assert.Equal(t, []agent{
		{Label: "a1", Path: "/runs/a1.jsonl", Budget: 25_000_000},
		{Label: "critic", Path: "/runs/a2.jsonl", Budget: 25_000_000},
		{Label: "builder", Path: "/runs/a3.jsonl", Budget: 5_000_000},
	}, agents)
}

func TestParseTokens(t *testing.T) {
	for text, want := range map[string]int64{"25M": 25_000_000, "1.5M": 1_500_000, "500k": 500_000, "200000": 200_000} {
		got, err := parseTokens(text)
		require.NoError(t, err, text)
		assert.Equal(t, want, got, text)
	}
	for _, text := range []string{"", "M", "-5M", "ten"} {
		_, err := parseTokens(text)
		assert.Error(t, err, text)
	}
}
