package main

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpendCountsEachModelCallOnce(t *testing.T) {
	parsed, err := readTranscript("testdata/spend.jsonl")
	require.NoError(t, err)

	assert.Equal(t, int64(1510+2105+3003+4051+5002), parsed.Tokens)
	assert.Equal(t, 5, parsed.Calls)
	assert.Equal(t, int64(5002), parsed.Context)
	assert.Equal(t, time.Date(2026, 1, 5, 10, 2, 21, 0, time.UTC), parsed.LastEntry)
	assert.False(t, parsed.Ended)
}

func TestToolCallsCarryTheirResults(t *testing.T) {
	parsed, err := readTranscript("testdata/spend.jsonl")
	require.NoError(t, err)

	require.Len(t, parsed.ToolCalls, 5)
	first := parsed.ToolCalls[0]
	assert.Equal(t, "Bash", first.Name)
	assert.Equal(t, "make test", first.Input["command"])
	require.NotNil(t, first.Result)
	assert.Equal(t, "ok  demo 0.2s\nPASS", first.Result.Text)
	assert.Equal(t, "Stopped task bg2\n", parsed.ToolCalls[3].Result.Text)
	assert.Nil(t, parsed.ToolCalls[4].Result)
}

func TestBackgroundTaskEndsWhenStoppedOrNotified(t *testing.T) {
	parsed, err := readTranscript("testdata/spend.jsonl")
	require.NoError(t, err)
	assert.Equal(t, []string{"bg1"}, parsed.Background)

	notified, err := parseTranscript(strings.NewReader(fixtureText(t, "testdata/spend.jsonl") +
		`{"type":"user","timestamp":"2026-01-05T10:03:00.000Z","message":{"role":"user","content":"<task-notification><task-id>bg1</task-id><status>completed</status></task-notification>"}}` + "\n"))
	require.NoError(t, err)
	assert.Empty(t, notified.Background)
}

func TestEndedByEndTurnOrHandback(t *testing.T) {
	parsed, err := readTranscript("testdata/breaches.jsonl")
	require.NoError(t, err)
	assert.True(t, parsed.Ended)

	handback, err := parseTranscript(strings.NewReader(
		`{"type":"assistant","timestamp":"2026-01-05T10:00:00.000Z","message":{"id":"m1","stop_reason":"tool_use","content":[{"type":"tool_use","id":"h1","name":"SubagentHandback","input":{"message":"report"}}]}}` + "\n"))
	require.NoError(t, err)
	assert.True(t, handback.Ended)
}

func TestIncompleteLastLineIsLeftForTheNextRead(t *testing.T) {
	parsed, err := parseTranscript(strings.NewReader(fixtureText(t, "testdata/spend.jsonl") + `{"type":"assistant","message":{"id":"msg_6"`))
	require.NoError(t, err)
	assert.Equal(t, 5, parsed.Calls)
}

func TestMalformedLineNamesItsNumber(t *testing.T) {
	_, err := parseTranscript(strings.NewReader("{}\nnot json\n"))
	require.ErrorContains(t, err, "line 2 is not a JSON record")
}
