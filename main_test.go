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

type fakeClock struct {
	now   time.Time
	waits []time.Duration
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func (c *fakeClock) Wait(interval time.Duration) {
	c.waits = append(c.waits, interval)
	c.now = c.now.Add(interval)
}

func runForTest(t *testing.T, args []string, clock *fakeClock, wait func(time.Duration)) (int, string, string) {
	t.Helper()
	var output, errorOutput bytes.Buffer
	status := run(args, &output, &errorOutput, clock.Now, wait)
	return status, output.String(), errorOutput.String()
}

func TestReport(t *testing.T) {
	clock := &fakeClock{now: fixtureNow}
	status, output, errorOutput := runForTest(t, []string{"--last", "3", "builder:20k=testdata/spend.jsonl"}, clock, clock.Wait)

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
	clock := &fakeClock{now: time.Date(2026, 1, 5, 11, 1, 0, 0, time.UTC)}
	status, output, errorOutput := runForTest(t, []string{"--deploys", "/srv/site", "testdata/breaches.jsonl"}, clock, clock.Wait)

	require.Equal(t, 0, status, errorOutput)
	assert.Contains(t, output, "  last entry 46s ago; ended\n")
	assert.Contains(t, output, "    block 12608 code edited in place by sed, perl, ruby or awk: 11:00:05Z Bash sed -i '' 's/oldName/newName/g' main.go\n")
	assert.Contains(t, output, "    block 44972 push to a repository where a push deploys: 11:00:13Z Bash git -C /srv/site push\n")
}

func TestReportReplacesControlCharactersAndCountsUnreadableLines(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 1, 6, 9, 1, 0, 0, time.UTC)}
	status, output, errorOutput := runForTest(t, []string{"testdata/irregular.jsonl"}, clock, clock.Wait)

	require.Equal(t, 0, status, errorOutput)
	assert.Contains(t, output, "  last entry 50s ago; ended; waiting on background task bgX; 4 unreadable lines\n")
	assert.Contains(t, output, "    09:00:03Z Bash make build -> error: ?[31mfailed?[0m?build?done\n")
}

func TestWatchRepeatsUntilAllAgentsEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(fixtureText(t, "testdata/spend.jsonl")), 0o600))
	clock := &fakeClock{now: fixtureNow}
	wait := func(interval time.Duration) {
		clock.Wait(interval)
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		require.NoError(t, err)
		defer file.Close()
		_, err = file.WriteString(`{"type":"assistant","timestamp":"2026-01-05T10:12:50.000Z","message":{"id":"msg_6","stop_reason":"end_turn","usage":{"input_tokens":1},"content":[{"type":"text","text":"Done."}]}}` + "\n")
		require.NoError(t, err)
	}

	status, output, errorOutput := runForTest(t, []string{"--watch", "10m", "worker=" + path}, clock, wait)

	require.Equal(t, 0, status, errorOutput)
	assert.Equal(t, []time.Duration{10 * time.Minute}, clock.waits)
	assert.Contains(t, output, "== 2026-01-05T10:03:00Z ==\n")
	assert.Contains(t, output, "== 2026-01-05T10:13:00Z ==\n")
	assert.Contains(t, output, "last entry 10s ago; ended; waiting on background task bg1\n")
	assert.NotContains(t, output, "stopping")
}

func quietTranscript(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "quiet.jsonl")
	text := fixtureText(t, "testdata/spend.jsonl") +
		`{"type":"user","timestamp":"2026-01-05T10:02:21.000Z","message":{"role":"user","content":"<task-notification><task-id>bg1</task-id><status>completed</status></task-notification>"}}` + "\n"
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}

func TestWatchWaitsForAgentWithBackgroundTask(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(fixtureText(t, "testdata/spend.jsonl")), 0o600))
	clock := &fakeClock{now: fixtureNow}
	wait := func(interval time.Duration) {
		clock.Wait(interval)
		if len(clock.waits) == 6 {
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			require.NoError(t, err)
			defer file.Close()
			_, err = file.WriteString(`{"type":"assistant","timestamp":"2026-01-05T11:03:00.000Z","message":{"id":"msg_6","stop_reason":"end_turn","content":[{"type":"text","text":"Done."}]}}` + "\n")
			require.NoError(t, err)
		}
	}

	status, output, errorOutput := runForTest(t, []string{"--watch", "10m", "--max-idle", "15m", path}, clock, wait)

	require.Equal(t, 0, status, errorOutput)
	assert.Len(t, clock.waits, 6)
	assert.NotContains(t, output, "stopping")
}

func TestWatchStopsWhenEveryAgentIsIdle(t *testing.T) {
	clock := &fakeClock{now: fixtureNow}
	status, output, errorOutput := runForTest(t, []string{"--watch", "10m", "--max-idle", "30m", quietTranscript(t)}, clock, clock.Wait)

	require.Equal(t, 0, status, errorOutput)
	assert.Equal(t, []time.Duration{10 * time.Minute, 10 * time.Minute, 10 * time.Minute}, clock.waits)
	assert.Equal(t, 4, strings.Count(output, "\n  spend "))
	assert.True(t, strings.HasSuffix(output, "stopping: no agent has written for more than 30m0s\n"), output)
}

func TestWatchKeepsGoingWhileOneAgentWrites(t *testing.T) {
	path := quietTranscript(t)
	clock := &fakeClock{now: fixtureNow}
	wait := func(interval time.Duration) {
		clock.Wait(interval)
		if len(clock.waits) < 5 {
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			require.NoError(t, err)
			defer file.Close()
			_, err = file.WriteString(`{"type":"attachment","timestamp":"` + clock.now.Format(time.RFC3339) + `"}` + "\n")
			require.NoError(t, err)
		}
	}

	status, output, errorOutput := runForTest(t, []string{"--watch", "10m", "--max-idle", "15m", "idle=" + quietTranscript(t), "busy=" + path}, clock, wait)

	require.Equal(t, 0, status, errorOutput)
	assert.Len(t, clock.waits, 6)
	assert.Contains(t, output, "stopping: no agent has written for more than 15m0s\n")
}

func TestMissingTranscriptFails(t *testing.T) {
	clock := &fakeClock{now: fixtureNow}
	status, _, errorOutput := runForTest(t, []string{"testdata/missing.jsonl"}, clock, clock.Wait)

	assert.Equal(t, 1, status)
	assert.Contains(t, errorOutput, "testdata/missing.jsonl")
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"--budget", "lots", "a.jsonl"}, {"name="}, {"--max-idle", "-1m", "a.jsonl"}} {
		clock := &fakeClock{now: fixtureNow}
		status, _, errorOutput := runForTest(t, args, clock, clock.Wait)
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
