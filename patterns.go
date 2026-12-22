package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

//go:embed patterns.yaml
var patternsYAML []byte

type patternFile struct {
	Fragments map[string]string `yaml:"fragments"`
	Patterns  []patternSpec     `yaml:"patterns"`
}

type patternSpec struct {
	ID       string   `yaml:"id"`
	Block    int      `yaml:"block"`
	Title    string   `yaml:"title"`
	Tools    []string `yaml:"tools"`
	Field    string   `yaml:"field"`
	Match    []string `yaml:"match"`
	Except   []string `yaml:"except"`
	Deploys  bool     `yaml:"deploys"`
	Unquoted bool     `yaml:"unquoted"`
}

type pattern struct {
	patternSpec
	match  []*regexp.Regexp
	except []*regexp.Regexp
}

type breach struct {
	Pattern *pattern
	Call    *toolCall
}

var (
	unresolvedFragment = regexp.MustCompile(`\{\{\w+\}\}`)
	shellAssignment    = regexp.MustCompile(`(?:^|[\s;&(])([A-Za-z_][A-Za-z0-9_]*)=("[^"]*"|'[^']*'|[^\s;&|)]+)`)
	shellReference     = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)
	gitInvocation      = regexp.MustCompile(`\bgit\s`)
	gitDirectoryFlag   = regexp.MustCompile(`^git\s+-C\s+("[^"]*"|'[^']*'|\S+)`)
	changeDirectory    = regexp.MustCompile(`(?:^|[;&|(\n]\s*)cd\s+("[^"]*"|'[^']*'|[^\s;&|)]+)`)
)

func loadPatterns(data []byte) ([]*pattern, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var file patternFile
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("patterns: %w", err)
	}
	seen := map[string]bool{}
	patterns := make([]*pattern, 0, len(file.Patterns))
	for index, spec := range file.Patterns {
		if spec.ID == "" || spec.Block <= 0 || spec.Title == "" || len(spec.Tools) == 0 || spec.Field == "" || len(spec.Match) == 0 {
			return nil, fmt.Errorf("pattern %d (%q) needs id, block, title, tools, field and match", index+1, spec.ID)
		}
		if seen[spec.ID] {
			return nil, fmt.Errorf("pattern %q is listed twice", spec.ID)
		}
		seen[spec.ID] = true
		compiled := &pattern{patternSpec: spec}
		var err error
		if compiled.match, err = compileAll(spec.ID, spec.Match, file.Fragments); err != nil {
			return nil, err
		}
		if compiled.except, err = compileAll(spec.ID, spec.Except, file.Fragments); err != nil {
			return nil, err
		}
		patterns = append(patterns, compiled)
	}
	return patterns, nil
}

func compileAll(id string, sources []string, fragments map[string]string) ([]*regexp.Regexp, error) {
	compiled := make([]*regexp.Regexp, 0, len(sources))
	for _, source := range sources {
		expanded := source
		for name, fragment := range fragments {
			expanded = strings.ReplaceAll(expanded, "{{"+name+"}}", fragment)
		}
		if leftover := unresolvedFragment.FindString(expanded); leftover != "" {
			return nil, fmt.Errorf("pattern %q names unknown fragment %s", id, leftover)
		}
		expression, err := regexp.Compile(expanded)
		if err != nil {
			return nil, fmt.Errorf("pattern %q: %w", id, err)
		}
		compiled = append(compiled, expression)
	}
	return compiled, nil
}

func findBreaches(calls []*toolCall, patterns []*pattern, deploys []string) []breach {
	var found []breach
	for _, call := range calls {
		for _, candidate := range patterns {
			if candidate.matches(call, deploys) {
				found = append(found, breach{Pattern: candidate, Call: call})
			}
		}
	}
	return found
}

func (p *pattern) matches(call *toolCall, deploys []string) bool {
	if !contains(p.Tools, call.Name) {
		return false
	}
	value, ok := call.Input[p.Field].(string)
	if !ok {
		return false
	}
	if call.Name == "Bash" {
		value = expandAssignments(value)
	}
	original := value
	if p.Unquoted {
		value = blankQuoted(value)
	}
	end := -1
	for _, expression := range p.match {
		location := expression.FindStringIndex(value)
		if location == nil {
			return false
		}
		if end < 0 {
			end = location[1]
		}
	}
	for _, expression := range p.except {
		if expression.MatchString(value) {
			return false
		}
	}
	if p.Deploys {
		return underAny(commandDirectory(original[:end], call.Cwd), deploys)
	}
	return true
}

func expandAssignments(command string) string {
	values := map[string]string{}
	for _, assignment := range shellAssignment.FindAllStringSubmatch(command, -1) {
		values[assignment[1]] = unquote(assignment[2])
	}
	if len(values) == 0 {
		return command
	}
	return shellReference.ReplaceAllStringFunc(command, func(reference string) string {
		parts := shellReference.FindStringSubmatch(reference)
		name := parts[1] + parts[2]
		if value, ok := values[name]; ok {
			return value
		}
		return reference
	})
}

func blankQuoted(command string) string {
	blanked := []byte(command)
	quote := byte(0)
	escaped := false
	for index, character := range blanked {
		switch {
		case quote == 0:
			if character == '\'' || character == '"' {
				quote = character
			}
		case escaped:
			escaped = false
			blanked[index] = ' '
		case character == quote:
			quote = 0
		default:
			escaped = quote == '"' && character == '\\'
			blanked[index] = ' '
		}
	}
	return string(blanked)
}

func commandDirectory(throughCommand, cwd string) string {
	directory := cwd
	for _, change := range changeDirectory.FindAllStringSubmatch(throughCommand, -1) {
		directory = resolvePath(directory, unquote(change[1]))
	}
	invocations := gitInvocation.FindAllStringIndex(throughCommand, -1)
	if len(invocations) == 0 {
		return directory
	}
	if flag := gitDirectoryFlag.FindStringSubmatch(throughCommand[invocations[len(invocations)-1][0]:]); flag != nil {
		directory = resolvePath(directory, unquote(flag[1]))
	}
	return directory
}

func resolvePath(base, target string) string {
	if target == "~" || strings.HasPrefix(target, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			target = filepath.Join(home, strings.TrimPrefix(target, "~"))
		}
	}
	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}
	return filepath.Join(base, target)
}

func underAny(directory string, roots []string) bool {
	if directory == "" {
		return false
	}
	for _, root := range roots {
		if directory == root || strings.HasPrefix(directory, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func unquote(value string) string {
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		return value[1 : len(value)-1]
	}
	return value
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
