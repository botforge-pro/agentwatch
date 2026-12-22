package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

type record struct {
	Type          string          `json:"type"`
	Timestamp     string          `json:"timestamp"`
	Cwd           string          `json:"cwd"`
	RequestID     string          `json:"requestId"`
	Message       *message        `json:"message"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
}

type message struct {
	ID         string          `json:"id"`
	StopReason string          `json:"stop_reason"`
	Usage      *usage          `json:"usage"`
	Content    json.RawMessage `json:"content"`
}

type usage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

func (u usage) total() int64 {
	return u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
}

type contentBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
	Text      string          `json:"text"`
}

type toolUseResult struct {
	BackgroundTaskID string `json:"backgroundTaskId"`
	TaskID           string `json:"task_id"`
}

type toolCall struct {
	ID     string
	Name   string
	Input  map[string]any
	Cwd    string
	At     time.Time
	Result *toolResult
}

type toolResult struct {
	Text    string
	IsError bool
}

type transcript struct {
	Tokens     int64
	Calls      int
	Context    int64
	ToolCalls  []*toolCall
	LastEntry  time.Time
	Background []string
	Ended      bool
	Unreadable int
}

type transcriptParser struct {
	result         *transcript
	countedCalls   map[string]bool
	callsByID      map[string]*toolCall
	lastType       string
	lastStopReason string
}

var (
	stoppingTools       = map[string]bool{"TaskStop": true, "KillShell": true}
	continuingStopTypes = map[string]bool{"": true, "tool_use": true, "pause_turn": true}
)

func readTranscript(path string) (*transcript, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open transcript: %w", err)
	}
	defer file.Close()
	result, err := parseTranscript(file)
	if err != nil {
		return nil, fmt.Errorf("read transcript %s: %w", path, err)
	}
	return result, nil
}

func parseTranscript(input io.Reader) (*transcript, error) {
	parser := &transcriptParser{
		result:       &transcript{},
		countedCalls: map[string]bool{},
		callsByID:    map[string]*toolCall{},
	}
	reader := bufio.NewReader(input)
	for {
		line, err := reader.ReadBytes('\n')
		stillWritten := errors.Is(err, io.EOF)
		if len(bytes.TrimSpace(line)) > 0 && !parser.add(line) && !stillWritten {
			parser.result.Unreadable++
		}
		if errors.Is(err, io.EOF) {
			return parser.finish(), nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (p *transcriptParser) add(line []byte) bool {
	var entry record
	if json.Unmarshal(line, &entry) != nil {
		return false
	}
	at, ok := entryTime(entry.Timestamp)
	if !ok {
		return false
	}
	if entry.Message != nil {
		switch entry.Type {
		case "assistant":
			if !p.addAssistant(entry, at) {
				return false
			}
		case "user":
			if !p.addUser(entry) {
				return false
			}
		}
	}
	if at.After(p.result.LastEntry) {
		p.result.LastEntry = at
	}
	return true
}

func (p *transcriptParser) addAssistant(entry record, at time.Time) bool {
	blocks, ok := contentBlocks(entry.Message.Content)
	if !ok {
		return false
	}
	var calls []*toolCall
	for _, block := range blocks {
		if block.Type != "tool_use" {
			continue
		}
		call := &toolCall{ID: block.ID, Name: block.Name, Input: map[string]any{}, Cwd: entry.Cwd, At: at}
		if len(block.Input) > 0 && string(block.Input) != "null" && json.Unmarshal(block.Input, &call.Input) != nil {
			return false
		}
		calls = append(calls, call)
	}
	p.lastType = entry.Type
	p.lastStopReason = entry.Message.StopReason
	if entry.Message.Usage != nil {
		key := callKey(entry)
		if key == "" || !p.countedCalls[key] {
			p.countedCalls[key] = true
			total := entry.Message.Usage.total()
			p.result.Tokens += total
			p.result.Calls++
			p.result.Context = total
		}
	}
	for _, call := range calls {
		if call.ID != "" && p.callsByID[call.ID] != nil {
			continue
		}
		p.callsByID[call.ID] = call
		p.result.ToolCalls = append(p.result.ToolCalls, call)
	}
	return true
}

func (p *transcriptParser) addUser(entry record) bool {
	blocks, ok := contentBlocks(entry.Message.Content)
	if !ok {
		return false
	}
	p.lastType = entry.Type
	for _, block := range blocks {
		switch block.Type {
		case "tool_result":
			call := p.callsByID[block.ToolUseID]
			if call == nil {
				continue
			}
			call.Result = &toolResult{Text: resultText(block.Content), IsError: block.IsError}
			p.result.Background = applyTaskResult(p.result.Background, call, entry.ToolUseResult)
		case "text":
			p.result.Background = withoutNotified(p.result.Background, block.Text)
		}
	}
	return true
}

func (p *transcriptParser) finish() *transcript {
	p.result.Ended = p.lastType == "assistant" && !continuingStopTypes[p.lastStopReason]
	if count := len(p.result.ToolCalls); count > 0 && p.result.ToolCalls[count-1].Name == "SubagentHandback" {
		p.result.Ended = true
	}
	return p.result
}

func callKey(entry record) string {
	if entry.Message.ID != "" {
		return "message:" + entry.Message.ID
	}
	if entry.RequestID != "" {
		return "request:" + entry.RequestID
	}
	return ""
}

func entryTime(value string) (time.Time, bool) {
	if value == "" {
		return time.Time{}, true
	}
	at, err := time.Parse(time.RFC3339Nano, value)
	return at, err == nil
}

func contentBlocks(raw json.RawMessage) ([]contentBlock, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, true
	}
	var text string
	if json.Unmarshal(trimmed, &text) == nil {
		return []contentBlock{{Type: "text", Text: text}}, true
	}
	var blocks []contentBlock
	if json.Unmarshal(trimmed, &blocks) != nil {
		return nil, false
	}
	return blocks, true
}

func resultText(raw json.RawMessage) string {
	blocks, _ := contentBlocks(raw)
	var parts []string
	for _, block := range blocks {
		if block.Type == "text" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func applyTaskResult(running []string, call *toolCall, raw json.RawMessage) []string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return running
	}
	var outcome toolUseResult
	if json.Unmarshal(trimmed, &outcome) != nil {
		return running
	}
	if outcome.BackgroundTaskID != "" {
		running = append(running, outcome.BackgroundTaskID)
	}
	if stoppingTools[call.Name] && outcome.TaskID != "" {
		running = without(running, outcome.TaskID)
	}
	return running
}

func withoutNotified(running []string, text string) []string {
	for _, id := range running {
		if strings.Contains(text, "<task-id>"+id+"</task-id>") {
			running = without(running, id)
		}
	}
	return running
}

func without(ids []string, id string) []string {
	kept := make([]string, 0, len(ids))
	for _, candidate := range ids {
		if candidate != id {
			kept = append(kept, candidate)
		}
	}
	return kept
}
