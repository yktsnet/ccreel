package session

import (
	"encoding/json"
	"os"
	"strings"
	"time"
)

// Turn is one prompt from a person plus the responses up to the next. The unit of show, outline and search.
type Turn struct {
	Index    int       `json:"turn"`
	Time     time.Time `json:"time"`
	Prompt   string    `json:"prompt"`
	Messages []Message `json:"messages,omitempty"`
}

// Message is one piece of a response. Kind is text, tool_use or tool_result.
type Message struct {
	Kind string `json:"kind"`
	Tool string `json:"tool,omitempty"`
	Text string `json:"text"`
}

// FinalText is the turn's last text response: the conclusion, without the tool round trips.
func (t Turn) FinalText() string {
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].Kind == "text" {
			return t.Messages[i].Text
		}
	}
	return ""
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	ToolUseID string          `json:"tool_use_id"`
	Input     json.RawMessage `json:"input"`
	Content   json.RawMessage `json:"content"`
}

// ReadTurns splits one session into turns. Responses before the first prompt are discarded.
func ReadTurns(path string) ([]Turn, error) {
	if isAgyTranscript(path) {
		return readAgyTurns(path)
	}
	if IsPiSession(path) {
		return readPiTurns(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var turns []Turn
	toolNames := map[string]string{}
	add := func(m Message) {
		if len(turns) == 0 || m.Text == "" {
			return
		}
		t := &turns[len(turns)-1]
		t.Messages = append(t.Messages, m)
	}
	err = eachRecord(f, func(r record) {
		if r.IsSidechain {
			return
		}
		switch r.Type {
		case "user":
			if text, ok := promptText(r); ok {
				turns = append(turns, Turn{Index: len(turns) + 1, Time: r.Timestamp, Prompt: text})
				return
			}
			if r.IsMeta {
				return
			}
			for _, b := range contentBlocks(r.Message) {
				if b.Type == "tool_result" {
					add(Message{Kind: "tool_result", Tool: toolNames[b.ToolUseID], Text: resultText(b.Content)})
				}
			}
		case "assistant":
			for _, b := range contentBlocks(r.Message) {
				switch b.Type {
				case "text":
					add(Message{Kind: "text", Text: strings.TrimSpace(b.Text)})
				case "tool_use":
					toolNames[b.ID] = b.Name
					add(Message{Kind: "tool_use", Tool: b.Name, Text: toolInput(b.Input)})
				}
			}
		}
	})
	return turns, err
}

func contentBlocks(raw json.RawMessage) []block {
	var msg message
	if json.Unmarshal(raw, &msg) != nil {
		return nil
	}
	var blocks []block
	if json.Unmarshal(msg.Content, &blocks) != nil {
		return nil
	}
	return blocks
}

// tool_result content can be a string or an array of text blocks.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var blocks []block
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// For tool input, show only a representative field that tells what it acted on. Otherwise return the JSON as is.
func toolInput(raw json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	for _, k := range []string{"command", "CommandLine", "file_path", "Path", "pattern", "url", "query", "description", "prompt"} {
		if v, ok := in[k].(string); ok && v != "" {
			return v
		}
	}
	return string(raw)
}
