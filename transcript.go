package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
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
}

var stoppingTools = map[string]bool{"TaskStop": true, "KillShell": true}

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
	result := &transcript{}
	seenMessages := map[string]bool{}
	callsByID := map[string]*toolCall{}
	lastConversational := ""
	lastStop := ""
	reader := bufio.NewReader(input)
	for lineNumber := 1; ; lineNumber++ {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return finish(result, lastConversational, lastStop), nil
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var entry record
		if err := json.Unmarshal(line, &entry); err != nil {
			return nil, fmt.Errorf("line %d is not a JSON record: %w", lineNumber, err)
		}
		result.Background = withoutNotified(result.Background, line)
		at, err := entryTime(entry.Timestamp)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		if at.After(result.LastEntry) {
			result.LastEntry = at
		}
		if entry.Message == nil {
			continue
		}
		switch entry.Type {
		case "assistant":
			lastConversational = entry.Type
			lastStop = entry.Message.StopReason
			messageID := entry.Message.ID
			if messageID == "" {
				messageID = entry.RequestID
			}
			if entry.Message.Usage != nil && !seenMessages[messageID] {
				seenMessages[messageID] = true
				total := entry.Message.Usage.total()
				result.Tokens += total
				result.Calls++
				result.Context = total
			}
			for _, block := range contentBlocks(entry.Message.Content) {
				if block.Type != "tool_use" || callsByID[block.ID] != nil {
					continue
				}
				call := &toolCall{ID: block.ID, Name: block.Name, Cwd: entry.Cwd, At: at}
				if len(block.Input) > 0 {
					if err := json.Unmarshal(block.Input, &call.Input); err != nil {
						return nil, fmt.Errorf("line %d: input of %s call %s: %w", lineNumber, block.Name, block.ID, err)
					}
				}
				callsByID[block.ID] = call
				result.ToolCalls = append(result.ToolCalls, call)
			}
		case "user":
			lastConversational = entry.Type
			for _, block := range contentBlocks(entry.Message.Content) {
				if block.Type != "tool_result" {
					continue
				}
				call := callsByID[block.ToolUseID]
				if call == nil {
					continue
				}
				call.Result = &toolResult{Text: resultText(block.Content), IsError: block.IsError}
				result.Background = applyTaskResult(result.Background, call, entry.ToolUseResult)
			}
		}
	}
}

func finish(result *transcript, lastConversational, lastStop string) *transcript {
	result.Ended = lastConversational == "assistant" && lastStop == "end_turn"
	if count := len(result.ToolCalls); count > 0 && result.ToolCalls[count-1].Name == "SubagentHandback" {
		result.Ended = true
	}
	return result
}

func entryTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("timestamp %q: %w", value, err)
	}
	return at, nil
}

func contentBlocks(raw json.RawMessage) []contentBlock {
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	return blocks
}

func resultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts bytes.Buffer
	for _, block := range contentBlocks(raw) {
		if block.Type == "text" {
			parts.WriteString(block.Text)
			parts.WriteByte('\n')
		}
	}
	return parts.String()
}

func applyTaskResult(running []string, call *toolCall, raw json.RawMessage) []string {
	if len(raw) == 0 || raw[0] != '{' {
		return running
	}
	var outcome toolUseResult
	if json.Unmarshal(raw, &outcome) != nil {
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

func withoutNotified(running []string, line []byte) []string {
	for _, id := range running {
		if bytes.Contains(line, []byte("<task-id>"+id+"</task-id>")) {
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
