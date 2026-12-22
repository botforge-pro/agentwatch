package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBreachesInFixture(t *testing.T) {
	patterns, err := loadPatterns(patternsYAML)
	require.NoError(t, err)
	parsed, err := readTranscript("testdata/breaches.jsonl")
	require.NoError(t, err)

	var found [][2]string
	for _, item := range findBreaches(parsed.ToolCalls, patterns, []string{"/srv/site"}) {
		found = append(found, [2]string{item.Call.ID, item.Pattern.ID})
	}

	assert.Equal(t, [][2]string{
		{"sleep", "sleep-polling"},
		{"scratch-write", "scratchpad-file"},
		{"scratch-run", "scratchpad-script"},
		{"scratch-heredoc", "scratchpad-script"},
		{"sed-g", "script-edit"},
		{"python-replace", "script-edit"},
		{"perl-pi", "script-edit"},
		{"commit-am", "commit-all"},
		{"amend", "commit-amend"},
		{"force", "push-force"},
		{"stash", "stash-all"},
		{"reset", "reset-hard"},
		{"rm", "rm-rf"},
		{"push-cd", "deploying-push"},
		{"push-cwd", "deploying-push"},
		{"push-flag", "deploying-push"},
	}, found)

	covered := map[string]bool{}
	for _, pair := range found {
		covered[pair[1]] = true
	}
	for _, candidate := range patterns {
		assert.True(t, covered[candidate.ID], "pattern %s has no breach in the fixture", candidate.ID)
	}
}

func TestPushCountsOnlyWhereItDeploys(t *testing.T) {
	patterns, err := loadPatterns(patternsYAML)
	require.NoError(t, err)
	parsed, err := readTranscript("testdata/breaches.jsonl")
	require.NoError(t, err)

	for _, item := range findBreaches(parsed.ToolCalls, patterns, nil) {
		assert.NotEqual(t, "deploying-push", item.Pattern.ID)
	}
}

func TestEveryPatternNamesItsWikiBlock(t *testing.T) {
	patterns, err := loadPatterns(patternsYAML)
	require.NoError(t, err)
	for _, candidate := range patterns {
		assert.Positive(t, candidate.Block, candidate.ID)
	}
}

func TestPatternWithUnknownFragmentIsRejected(t *testing.T) {
	_, err := loadPatterns([]byte("patterns:\n  - {id: x, block: 1, title: x, tools: [Bash], field: command, match: ['{{missing}}']}\n"))
	require.ErrorContains(t, err, "unknown fragment {{missing}}")
}

func TestPatternWithUnknownKeyIsRejected(t *testing.T) {
	_, err := loadPatterns([]byte("patterns:\n  - {id: x, block: 1, title: x, tools: [Bash], field: command, match: [x], rule: 2}\n"))
	require.ErrorContains(t, err, "field rule not found")
}

func TestBlankQuotedKeepsPositions(t *testing.T) {
	command := `git commit -m "say \"hi\" -a" -- 'a b'`
	blanked := blankQuoted(command)
	assert.Len(t, blanked, len(command))
	assert.Equal(t, `git commit -m "             " -- '   '`, blanked)
}
