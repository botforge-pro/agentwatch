package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEachCallInFixtureTriggersExactlyWhatItsIDSays(t *testing.T) {
	patterns, err := loadPatterns(patternsYAML)
	require.NoError(t, err)
	parsed, err := readTranscript("testdata/breaches.jsonl")
	require.NoError(t, err)
	require.Zero(t, parsed.Unreadable)

	flagged := map[string][]string{}
	for _, item := range findBreaches(parsed.ToolCalls, patterns, []string{"/srv/site"}) {
		flagged[item.Call.ID] = append(flagged[item.Call.ID], item.Pattern.ID)
	}
	hits, nearMisses := map[string]int{}, map[string]int{}
	for _, call := range parsed.ToolCalls {
		kind, rest, _ := strings.Cut(call.ID, ":")
		patternID, _, _ := strings.Cut(rest, ":")
		switch kind {
		case "hit":
			hits[patternID]++
			assert.Equal(t, []string{patternID}, flagged[call.ID], call.ID)
		case "near":
			nearMisses[patternID]++
			assert.Empty(t, flagged[call.ID], call.ID)
		default:
			t.Errorf("call %s is neither hit:<pattern>:<n> nor near:<pattern>:<n>", call.ID)
		}
	}
	for _, candidate := range patterns {
		assert.Positive(t, hits[candidate.ID], "pattern %s has no breach in the fixture", candidate.ID)
		assert.Positive(t, nearMisses[candidate.ID], "pattern %s has no near miss in the fixture", candidate.ID)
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

func TestMaskCoversQuotesAndHeredocBodies(t *testing.T) {
	command := "git commit -F - <<'EOF' && echo \"a \\\"b\\\" c\" 'd'\nbody line\n\tEOF\nEOF\nls"
	prepared, mask := prepareCommand(command)

	assert.Equal(t, "git commit -F - <<'EOF' && echo \"_________\" '_'\n_________\n____\nEOF\nls", blankMasked(prepared, mask))
}

func TestMaskEndsTabStrippedHeredocAtIndentedDelimiter(t *testing.T) {
	prepared, mask := prepareCommand("cat <<-END > x\n\tsleep 5\n\tEND\nsleep 1")

	assert.Equal(t, "cat <<-END > x\n________\n\tEND\nsleep 1", blankMasked(prepared, mask))
}

func TestHeredocInsideCommandSubstitution(t *testing.T) {
	prepared, mask := prepareCommand("git commit -m \"$(cat <<'EOF'\nSay \"git commit -a\"\nEOF\n)\" -- a.go")

	assert.NotContains(t, blankMasked(prepared, mask), "commit -a")
	assert.Contains(t, blankMasked(prepared, mask), "-- a.go")
}

func TestContinuationLinesAreJoined(t *testing.T) {
	prepared, _ := prepareCommand("git push \\\n  --force origin main")

	assert.Equal(t, "git push     --force origin main", prepared)
}

func TestPushDirectories(t *testing.T) {
	for command, want := range map[string][]string{
		"git push":                              {"/w"},
		"cd /a && git push; cd /b && git push":  {"/a", "/b"},
		"(cd /a; git push) && git push":         {"/a", "/w"},
		"cd /a; cd /b; cd -; git push":          {"/a"},
		"pushd /a && popd && git push":          {"/w"},
		"git -C /a -c user.name=x push":         {"/a"},
		"git -C sub push":                       {"/w/sub"},
		"git push --dry-run && git push -n":     nil,
		"git status && echo git push":           nil,
		"X=1 git push origin main":              {"/w"},
		"cd \"/srv/my site\" && git push":       {"/srv/my site"},
		"echo $(cd /a && git push) && git push": {"/a", "/w"},
	} {
		prepared, mask := prepareCommand(command)
		assert.Equal(t, want, pushDirectories(prepared, mask, "/w"), command)
	}
}

func TestPushDirectoriesWithAttachedGitOptions(t *testing.T) {
	for command, want := range map[string][]string{
		"git -C/a push":                  {"/a"},
		"git --git-dir=/a/.git push":     {"/a/.git"},
		"git --git-dir /a/.git push":     {"/a/.git"},
		"git --work-tree=sub push":       {"/w/sub"},
		"git -C/a --git-dir=b/.git push": {"/a/b/.git"},
	} {
		prepared, mask := prepareCommand(command)
		assert.Equal(t, want, pushDirectories(prepared, mask, "/w"), command)
	}
}

func TestAnsiQuoteEscapesItsQuote(t *testing.T) {
	prepared, mask := prepareCommand(`echo $'it\'s; x' 'a\' && ls`)

	assert.Equal(t, `echo $'________' '__' && ls`, blankMasked(prepared, mask))
}

func TestUnquotedHeredocExposesSubstitutions(t *testing.T) {
	prepared, mask := prepareCommand("cat <<EOM\nsay $(git stash \"x\") and `ls 'y'`\nEOM\ncat <<'EOM'\n$(rm -rf /)\nEOM")

	assert.Equal(t, "cat <<EOM\n____$(git stash \"_\")_____`ls '_'`\nEOM\ncat <<'EOM'\n___________\nEOM", blankMasked(prepared, mask))
}

func TestWrappedCommands(t *testing.T) {
	for command, want := range map[string][]wrappedCommand{
		"bash -c 'sleep 1; ls'":                    {{text: "sleep 1; ls"}},
		"sh -e -o pipefail -c \"echo \\\"a\\\"\"":  {{text: `echo "a"`}},
		"eval \"git commit -am x\"":                {{text: "git commit -am x"}},
		"ssh -p 22 host 'cd /a && git push'":       {{text: "cd /a && git push", remote: true}},
		"find . | xargs sh -c 'rm -rf \"$1\"' _":   {{text: `rm -rf "$1"`}},
		"timeout 9 zsh -lc 'git stash' && eval ls": {{text: "git stash"}, {text: "ls"}},
		"bash script.sh -c x":                      nil,
		"ssh host":                                 nil,
		"echo 'bash -c x'":                         nil,
	} {
		prepared, mask := prepareCommand(command)
		assert.Equal(t, want, wrappedCommands(prepared, mask), command)
	}
}
