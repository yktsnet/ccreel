package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// AgentPi marks a session of the Pi coding agent.
const AgentPi = "pi"

// IsPiDir reports whether configDir is a Pi data directory. Claude Code also has a sessions/ directory
// (for other data), so one with projects/ or brain/ is not Pi's.
func IsPiDir(configDir string) bool {
	return dirExists(filepath.Join(configDir, "sessions")) &&
		!dirExists(filepath.Join(configDir, "projects")) &&
		!dirExists(filepath.Join(configDir, "brain"))
}

// IsPiSession checks for the form <root>/sessions/--<cwd>--/<timestamp>_<id>.jsonl.
func IsPiSession(path string) bool {
	project := filepath.Dir(path)
	name := filepath.Base(project)
	return strings.HasPrefix(name, "--") && strings.HasSuffix(name, "--") &&
		filepath.Base(filepath.Dir(project)) == "sessions" &&
		strings.HasSuffix(path, ".jsonl")
}

func piSessionID(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if _, id, ok := strings.Cut(name, "_"); ok {
		return id
	}
	return name
}

type piRecord struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	CWD       string    `json:"cwd"`
	Name      string    `json:"name"`
	ModelID   string    `json:"modelId"`
	Provider  string    `json:"provider"`
	Message   piMessage `json:"message"`
	// Set on custom entries, which extensions write
	CustomType string          `json:"customType"`
	Data       json.RawMessage `json:"data"`
}

// piWorkdir is the custom entry by which an extension records that the session moved to another directory, such as a
// worktree. Pi itself keeps only the directory the session started in.
const piWorkdir = "workdir"

func (r piRecord) workdir() string {
	var d struct {
		Dir string `json:"dir"`
	}
	if r.CustomType != piWorkdir || json.Unmarshal(r.Data, &d) != nil {
		return ""
	}
	return d.Dir
}

type piMessage struct {
	Role     string          `json:"role"`
	Model    string          `json:"model"`
	Provider string          `json:"provider"`
	ToolName string          `json:"toolName"`
	Content  json.RawMessage `json:"content"`
}

type piBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (m piMessage) blocks() []piBlock {
	var blocks []piBlock
	_ = json.Unmarshal(m.Content, &blocks)
	return blocks
}

var piWanted = [][]byte{
	[]byte(`"type":"session"`),
	[]byte(`"type":"session_info"`),
	[]byte(`"type":"model_change"`),
	[]byte(`"type":"message"`),
	[]byte(`"customType":"` + piWorkdir + `"`),
}

func eachPiRecord(r io.Reader, fn func(piRecord)) error {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		for _, w := range piWanted {
			if bytes.Contains(line, w) {
				var rec piRecord
				if json.Unmarshal(line, &rec) == nil {
					fn(rec)
				}
				break
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Pi records a skill call as the whole skill body followed by the typed arguments
var piSkillRe = regexp.MustCompile(`(?s)^<skill name="([^"]+)"[^>]*>\n.*?\n</skill>(?:\n\n(.+))?$`)

func piPromptText(m piMessage) string {
	text := resultText(m.Content)
	if s := piSkillRe.FindStringSubmatch(text); s != nil {
		return strings.TrimSpace("/skill:" + s[1] + " " + s[2])
	}
	return text
}

func scanPi(path string, terms []string) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()

	m := Meta{
		ID:      piSessionID(path),
		Path:    path,
		Agent:   AgentPi,
		Project: filepath.Base(filepath.Dir(path)),
	}
	if len(terms) > 0 {
		m.Hits = map[string]int{}
	}
	hit := func(text string) {
		text = strings.ToLower(text)
		for _, t := range terms {
			if strings.Contains(text, strings.ToLower(t)) {
				m.Hits[t]++
			}
		}
	}
	var selected, selectedProvider string
	err = eachPiRecord(f, func(r piRecord) {
		if !r.Timestamp.IsZero() {
			if m.Started.IsZero() || r.Timestamp.Before(m.Started) {
				m.Started = r.Timestamp
			}
			if r.Timestamp.After(m.Updated) {
				m.Updated = r.Timestamp
			}
		}
		switch r.Type {
		case "session":
			m.CWD = expandHome(r.CWD)
			m.Issue = issueNumber("", m.CWD)
		case "custom":
			// Leaving the worktree keeps the number, as for Claude Code
			if n := issueNumber("", r.workdir()); n != "" {
				m.Issue = n
			}
		case "session_info":
			m.Title = strings.TrimSpace(r.Name)
		case "model_change":
			selected, selectedProvider = r.ModelID, r.Provider
		case "message":
			switch r.Message.Role {
			case "user":
				if text := piPromptText(r.Message); text != "" {
					m.Prompts++
					if m.FirstPrompt == "" {
						m.FirstPrompt = text
					}
					hit(text)
				}
			case "assistant":
				if m.Model == "" {
					m.Model, m.Provider = r.Message.Model, r.Message.Provider
				}
				if m.Prompts > 0 && len(terms) > 0 {
					for _, b := range r.Message.blocks() {
						if b.Type == "text" {
							hit(b.Text)
						}
					}
				}
			}
		}
	})
	if err != nil {
		return m, err
	}
	// Nothing answered yet, so the selected model is the best guess
	if m.Model == "" {
		m.Model, m.Provider = selected, selectedProvider
	}
	if m.Updated.IsZero() {
		if fi, err := os.Stat(path); err == nil {
			m.Updated = fi.ModTime()
		}
	}
	m.Repo = repoName(m.CWD)
	return m, nil
}

func readPiTurns(path string) ([]Turn, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var turns []Turn
	add := func(m Message) {
		if len(turns) == 0 || m.Text == "" {
			return
		}
		t := &turns[len(turns)-1]
		t.Messages = append(t.Messages, m)
	}
	err = eachPiRecord(f, func(r piRecord) {
		if r.Type != "message" {
			return
		}
		switch r.Message.Role {
		case "user":
			if text := piPromptText(r.Message); text != "" {
				turns = append(turns, Turn{Index: len(turns) + 1, Time: r.Timestamp, Prompt: text})
			}
		case "assistant":
			for _, b := range r.Message.blocks() {
				switch b.Type {
				case "text":
					add(Message{Kind: "text", Text: strings.TrimSpace(b.Text)})
				case "toolCall":
					add(Message{Kind: "tool_use", Tool: b.Name, Text: toolInput(b.Arguments)})
				}
			}
		case "toolResult":
			add(Message{Kind: "tool_result", Tool: r.Message.ToolName, Text: resultText(r.Message.Content)})
		}
	})
	return turns, err
}

// Extensions that run another agent under Pi leave a copy of the conversation in that agent's own history.
// The copy's clock can run slightly past Pi's, since Pi writes a reply only when it is complete.
const copySlack = 5 * time.Minute

// DropCopies removes sessions of other agents that are copies of a Pi session in metas: they start with the same
// prompt and lie within its time span. One continued outside Pi afterwards runs past the span and stays.
// It also removes sessions run only from an entrypoint in hidden, which covers copies that start midway through the Pi session.
func DropCopies(metas []Meta, hidden []string) []Meta {
	if len(hidden) > 0 {
		var kept []Meta
		for _, m := range metas {
			if m.Entrypoint == "" || !slices.Contains(hidden, m.Entrypoint) {
				kept = append(kept, m)
			}
		}
		metas = kept
	}
	var pis []Meta
	for _, m := range metas {
		if m.Agent == AgentPi && m.FirstPrompt != "" {
			pis = append(pis, m)
		}
	}
	if len(pis) == 0 {
		return metas
	}
	var out []Meta
	for _, m := range metas {
		if m.Agent == AgentPi || !copyOfAny(m, pis) {
			out = append(out, m)
		}
	}
	return out
}

func copyOfAny(m Meta, pis []Meta) bool {
	for _, p := range pis {
		if strings.HasPrefix(m.FirstPrompt, p.FirstPrompt) &&
			!m.Started.Before(p.Started.Add(-copySlack)) && !m.Updated.After(p.Updated.Add(copySlack)) {
			return true
		}
	}
	return false
}
