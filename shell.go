package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	plainText byte = iota
	quotedText
	heredocText
)

type heredoc struct {
	delimiter string
	stripTabs bool
}

type directoryState struct {
	directory string
	previous  string
	stack     []string
}

type directoryWalker struct {
	directoryState
	saved  []directoryState
	pushes []string
}

var (
	heredocStart    = regexp.MustCompile(`^<<(-?)[ \t]*(?:'([^'\n]*)'|"([^"\n]*)"|\\?([A-Za-z_][A-Za-z0-9_]*))`)
	shellAssignment = regexp.MustCompile(`(?:^|[\s;&(])([A-Za-z_][A-Za-z0-9_]*)=("[^"]*"|'[^']*'|[^\s;&|)]+)`)
	shellReference  = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)
	assignmentWord  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	valueOptions    = map[string]bool{"-c": true, "--git-dir": true, "--work-tree": true, "--namespace": true}
)

func prepareCommand(command string) (string, []byte) {
	prepared := expandAssignments(strings.ReplaceAll(command, "\\\n", "  "))
	return prepared, maskShell(prepared)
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
		if value, ok := values[parts[1]+parts[2]]; ok {
			return value
		}
		return reference
	})
}

func maskShell(command string) []byte {
	mask := make([]byte, len(command))
	quote := byte(0)
	var pending []heredoc
	for index := 0; index < len(command); index++ {
		character := command[index]
		switch {
		case character == '\n' && len(pending) > 0:
			index = maskHeredocBodies(command, mask, index+1, pending) - 1
			pending = nil
		case quote == '\'':
			if character == '\'' {
				quote = 0
			} else {
				mask[index] = quotedText
			}
		case character == '\\' && index+1 < len(command):
			if quote != 0 {
				mask[index], mask[index+1] = quotedText, quotedText
			}
			index++
		case character == '<' && strings.HasPrefix(command[index:], "<<") && !strings.HasPrefix(command[index:], "<<<"):
			found := heredocStart.FindStringSubmatch(command[index:])
			if found == nil {
				index++
				continue
			}
			pending = append(pending, heredoc{delimiter: found[2] + found[3] + found[4], stripTabs: found[1] == "-"})
			index += len(found[0]) - 1
		case quote == '"':
			if character == '"' {
				quote = 0
			} else {
				mask[index] = quotedText
			}
		case character == '\'' || character == '"':
			quote = character
		}
	}
	return mask
}

func maskHeredocBodies(command string, mask []byte, start int, pending []heredoc) int {
	position := start
	for _, document := range pending {
		for position <= len(command) {
			end := strings.IndexByte(command[position:], '\n')
			if end < 0 {
				end = len(command)
			} else {
				end += position
			}
			line := command[position:end]
			if document.stripTabs {
				line = strings.TrimLeft(line, "\t")
			}
			if line == document.delimiter {
				position = end + 1
				break
			}
			for body := position; body < end; body++ {
				mask[body] = heredocText
			}
			position = end + 1
		}
	}
	return min(position-1, len(command))
}

func blankMasked(command string, mask []byte) string {
	blanked := []byte(command)
	for index, kind := range mask {
		if kind != plainText && blanked[index] != '\n' {
			blanked[index] = '_'
		}
	}
	return string(blanked)
}

func matchOutsideQuotes(expression *regexp.Regexp, text string, mask []byte) bool {
	for _, location := range expression.FindAllStringIndex(text, -1) {
		start := location[0]
		for start < location[1] && strings.IndexByte(" \t\n;&|(", text[start]) >= 0 {
			start++
		}
		if start >= len(mask) || mask[start] == plainText {
			return true
		}
	}
	return false
}

func pushDirectories(command string, mask []byte, cwd string) []string {
	walker := &directoryWalker{directoryState: directoryState{directory: cwd, previous: cwd}}
	var words []string
	var word strings.Builder
	inWord := false
	endWord := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	endCommand := func() {
		endWord()
		walker.run(words)
		words = nil
	}
	for index := 0; index < len(command); index++ {
		character := command[index]
		switch {
		case mask[index] == heredocText:
		case mask[index] == quotedText:
			word.WriteByte(character)
			inWord = true
		case character == '\'' || character == '"':
			inWord = true
		case character == ' ' || character == '\t':
			endWord()
		case character == ';' || character == '&' || character == '|' || character == '\n':
			endCommand()
		case character == '(':
			endCommand()
			walker.enter()
		case character == ')':
			endCommand()
			walker.leave()
		case character == '$' && index+1 < len(command) && command[index+1] == '(':
		default:
			word.WriteByte(character)
			inWord = true
		}
	}
	endCommand()
	return walker.pushes
}

func (w *directoryWalker) enter() {
	saved := w.directoryState
	saved.stack = slices.Clone(w.stack)
	w.saved = append(w.saved, saved)
}

func (w *directoryWalker) leave() {
	if len(w.saved) == 0 {
		return
	}
	w.directoryState = w.saved[len(w.saved)-1]
	w.saved = w.saved[:len(w.saved)-1]
}

func (w *directoryWalker) run(words []string) {
	for len(words) > 0 && assignmentWord.MatchString(words[0]) {
		words = words[1:]
	}
	if len(words) == 0 {
		return
	}
	arguments := words[1:]
	switch words[0] {
	case "cd":
		for len(arguments) > 0 && strings.HasPrefix(arguments[0], "-") && arguments[0] != "-" {
			arguments = arguments[1:]
		}
		switch {
		case len(arguments) == 0:
			w.change("~")
		case arguments[0] == "-":
			w.directory, w.previous = w.previous, w.directory
		default:
			w.change(arguments[0])
		}
	case "pushd":
		if len(arguments) > 0 {
			w.stack = append(w.stack, w.directory)
			w.change(arguments[0])
		}
	case "popd":
		if len(w.stack) > 0 {
			w.change(w.stack[len(w.stack)-1])
			w.stack = w.stack[:len(w.stack)-1]
		}
	case "git":
		if directory, ok := gitPushDirectory(arguments, w.directory); ok {
			w.pushes = append(w.pushes, directory)
		}
	}
}

func (w *directoryWalker) change(target string) {
	w.previous, w.directory = w.directory, resolvePath(w.directory, target)
}

func gitPushDirectory(arguments []string, directory string) (string, bool) {
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		switch {
		case argument == "-C" && index+1 < len(arguments):
			directory = resolvePath(directory, arguments[index+1])
			index++
		case valueOptions[argument]:
			index++
		case strings.HasPrefix(argument, "-"):
		case argument != "push":
			return "", false
		default:
			for _, option := range arguments[index+1:] {
				if option == "--dry-run" || option == "-n" {
					return "", false
				}
			}
			return directory, true
		}
	}
	return "", false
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

func unquote(value string) string {
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		return value[1 : len(value)-1]
	}
	return value
}
