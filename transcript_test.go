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
	assert.Zero(t, parsed.Unreadable)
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
	assert.Equal(t, "Stopped task bg2", parsed.ToolCalls[3].Result.Text)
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

func TestIrregularLinesAreSkippedAndCounted(t *testing.T) {
	parsed, err := readTranscript("testdata/irregular.jsonl")
	require.NoError(t, err)

	assert.Equal(t, 4, parsed.Unreadable)
	assert.Equal(t, int64(10+20+100+1000+5), parsed.Tokens)
	assert.Equal(t, 5, parsed.Calls)
	assert.Equal(t, int64(5), parsed.Context)
	require.Len(t, parsed.ToolCalls, 1)
	assert.Equal(t, "t1", parsed.ToolCalls[0].ID)
}

func TestFinalLineWithoutNewlineIsRead(t *testing.T) {
	text := fixtureText(t, "testdata/irregular.jsonl")
	require.False(t, strings.HasSuffix(text, "\n"))

	parsed, err := readTranscript("testdata/irregular.jsonl")
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 1, 6, 9, 0, 10, 0, time.UTC), parsed.LastEntry)
	assert.True(t, parsed.Ended)
}

func TestUnfinishedLastLineIsNotCountedAsUnreadable(t *testing.T) {
	text := fixtureText(t, "testdata/spend.jsonl")

	unfinished, err := parseTranscript(strings.NewReader(text + `{"type":"assistant","message":{"id":"msg_6"`))
	require.NoError(t, err)
	assert.Zero(t, unfinished.Unreadable)
	assert.Equal(t, 5, unfinished.Calls)

	broken, err := parseTranscript(strings.NewReader(text + `{"type":"assistant","message":{"id":"msg_6"` + "\n"))
	require.NoError(t, err)
	assert.Equal(t, 1, broken.Unreadable)
}

func TestNotificationCountsOnlyInUserRecords(t *testing.T) {
	parsed, err := readTranscript("testdata/irregular.jsonl")
	require.NoError(t, err)

	assert.Equal(t, []string{"bgX"}, parsed.Background)
}

func TestEndedStates(t *testing.T) {
	const prompt = `{"type":"user","timestamp":"2026-01-05T10:00:00.000Z","message":{"role":"user","content":"Go."}}` + "\n"
	reply := func(stopReason, content string) string {
		return `{"type":"assistant","timestamp":"2026-01-05T10:00:01.000Z","message":{"id":"m1","stop_reason":"` + stopReason + `","content":[` + content + `]}}` + "\n"
	}
	const text = `{"type":"text","text":"Done."}`
	const call = `{"type":"tool_use","id":"c1","name":"Bash","input":{"command":"make"}}`
	const handback = `{"type":"tool_use","id":"h1","name":"SubagentHandback","input":{"message":"report"}}`
	result := `{"type":"user","timestamp":"2026-01-05T10:00:02.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":"ok"}]}}` + "\n"

	for name, testCase := range map[string]struct {
		transcript string
		ended      bool
	}{
		"end_turn":       {prompt + reply("end_turn", text), true},
		"max_tokens":     {prompt + reply("max_tokens", text), true},
		"stop_sequence":  {prompt + reply("stop_sequence", text), true},
		"refusal":        {prompt + reply("refusal", text), true},
		"handback":       {prompt + reply("tool_use", handback), true},
		"tool_use":       {prompt + reply("tool_use", call), false},
		"pause_turn":     {prompt + reply("pause_turn", text), false},
		"no stop reason": {prompt + reply("", text), false},
		"result last":    {prompt + reply("tool_use", call) + result, false},
		"prompt only":    {prompt, false},
		"empty":          {"", false},
	} {
		parsed, err := parseTranscript(strings.NewReader(testCase.transcript))
		require.NoError(t, err, name)
		assert.Equal(t, testCase.ended, parsed.Ended, name)
	}
}
