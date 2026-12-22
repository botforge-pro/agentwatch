package main

import (
	"bytes"
	_ "embed"
	"fmt"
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

var unresolvedFragment = regexp.MustCompile(`\{\{\w+\}\}`)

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
	if call.Name != "Bash" {
		return p.matchesText(value, make([]byte, len(value)))
	}
	return p.matchesCommand(value, call.Cwd, deploys, false, 0)
}

func (p *pattern) matchesCommand(command, cwd string, deploys []string, remote bool, depth int) bool {
	prepared, mask := prepareCommand(command)
	if p.matchesText(prepared, mask) && (!p.Deploys || (!remote && pushesInto(prepared, mask, cwd, deploys))) {
		return true
	}
	if depth >= maxWrapperDepth {
		return false
	}
	for _, inner := range wrappedCommands(prepared, mask) {
		if p.matchesCommand(inner.text, cwd, deploys, remote || inner.remote, depth+1) {
			return true
		}
	}
	return false
}

func (p *pattern) matchesText(value string, mask []byte) bool {
	subject := value
	if p.Unquoted {
		subject = blankMasked(value, mask)
	}
	if !matchOutsideQuotes(p.match[0], subject, mask) {
		return false
	}
	for _, expression := range p.match[1:] {
		if !expression.MatchString(subject) {
			return false
		}
	}
	for _, expression := range p.except {
		if expression.MatchString(subject) {
			return false
		}
	}
	return true
}

func pushesInto(command string, mask []byte, cwd string, deploys []string) bool {
	for _, directory := range pushDirectories(command, mask, cwd) {
		if underAny(directory, deploys) {
			return true
		}
	}
	return false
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

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
