package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// AgentAgy は Antigravity CLI (agy) のセッションを示す。Claude Code のセッションでは Meta.Agent を空にする。
const AgentAgy = "agy"

// IsAgyDir は configDir が Antigravity CLI のデータ置き場（brain/ があり projects/ が無い）かを返す。
func IsAgyDir(configDir string) bool {
	if fi, err := os.Stat(filepath.Join(configDir, "projects")); err == nil && fi.IsDir() {
		return false
	}
	fi, err := os.Stat(filepath.Join(configDir, "brain"))
	return err == nil && fi.IsDir()
}

// isAgyTranscript は <root>/brain/<uuid>/.system_generated/logs/transcript.jsonl の形かを判定する。
func isAgyTranscript(path string) bool {
	if filepath.Base(path) != "transcript.jsonl" {
		return false
	}
	logsDir := filepath.Dir(path)
	sysDir := filepath.Dir(logsDir)
	uuidDir := filepath.Dir(sysDir)
	brainDir := filepath.Dir(uuidDir)
	return filepath.Base(logsDir) == "logs" &&
		filepath.Base(sysDir) == ".system_generated" &&
		filepath.Base(brainDir) == "brain"
}

func agyRoot(path string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(path)))))
}

func agySessionID(path string) string {
	return filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
}

// AgyInfo は finder がリポ絞り込みとタイトル一致の仮スコアに使うメタ情報。
type AgyInfo struct {
	Title    string
	Repo     string
	Subagent bool
}

type agySummary struct {
	Title    string
	CWD      string
	Subagent bool
}

// LoadAgyInfo は configDir の conversation_summaries.db / history.jsonl から会話ごとのタイトルとリポを読む。
func LoadAgyInfo(configDir string) map[string]AgyInfo {
	sums := loadAgySummaries(configDir)
	if len(sums) == 0 {
		return nil
	}
	out := make(map[string]AgyInfo, len(sums))
	for id, s := range sums {
		out[id] = AgyInfo{
			Title:    s.Title,
			Repo:     repoName(expandHome(s.CWD)),
			Subagent: s.Subagent,
		}
	}
	return out
}

// loadAgySummaries は conversation_summaries.db を sqlite3 CLI で読み、足りない CWD を history.jsonl で補う。
// 依存を標準ライブラリだけにする方針のため、Go の SQLite ドライバは入れず sqlite3 を外部コマンドとして呼ぶ。
func loadAgySummaries(root string) map[string]agySummary {
	out := map[string]agySummary{}
	dbPath := filepath.Join(root, "conversation_summaries.db")
	if _, err := os.Stat(dbPath); err == nil {
		if _, err := exec.LookPath("sqlite3"); err == nil {
			cmd := exec.Command("sqlite3", "-cmd", ".timeout 2000", "-readonly", "-json", dbPath,
				"SELECT conversation_id, title, workspace_uris, parent_conversation_id FROM conversation_summaries")
			if b, err := cmd.Output(); err == nil && len(bytes.TrimSpace(b)) > 0 {
				var rows []struct {
					ID            string `json:"conversation_id"`
					Title         string `json:"title"`
					WorkspaceURIs string `json:"workspace_uris"`
					ParentID      string `json:"parent_conversation_id"`
				}
				if json.Unmarshal(b, &rows) == nil {
					for _, r := range rows {
						if r.ID == "" {
							continue
						}
						out[r.ID] = agySummary{
							Title:    strings.TrimSpace(r.Title),
							CWD:      firstWorkspacePath(r.WorkspaceURIs),
							Subagent: r.ParentID != "",
						}
					}
				}
			}
		}
	}
	// sqlite3 が無い環境や DB 反映前の会話向けに、history.jsonl から workspace を補う
	histPath := filepath.Join(root, "history.jsonl")
	if f, err := os.Open(histPath); err == nil {
		defer f.Close()
		br := bufio.NewReaderSize(f, 256<<10)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 && bytes.Contains(line, []byte(`"conversationId"`)) {
				var rec struct {
					ConversationID string `json:"conversationId"`
					Workspace      string `json:"workspace"`
				}
				if json.Unmarshal(line, &rec) == nil && rec.ConversationID != "" && rec.Workspace != "" {
					s := out[rec.ConversationID]
					if s.CWD == "" {
						s.CWD = rec.Workspace
						out[rec.ConversationID] = s
					}
				}
			}
			if err != nil {
				break
			}
		}
	}
	return out
}

func firstWorkspacePath(raw string) string {
	var uris []string
	if json.Unmarshal([]byte(raw), &uris) != nil {
		return ""
	}
	for _, u := range uris {
		if p := uriToPath(u); p != "" {
			return p
		}
	}
	return ""
}

func uriToPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(raw, "file://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Path
}

type agyRecord struct {
	Type      string        `json:"type"`
	Source    string        `json:"source"`
	CreatedAt time.Time     `json:"created_at"`
	Content   string        `json:"content"`
	ToolCalls []agyToolCall `json:"tool_calls"`
}

type agyToolCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

var agyWanted = [][]byte{
	[]byte(`"USER_INPUT"`),
	[]byte(`"PLANNER_RESPONSE"`),
	[]byte(`"GENERIC"`),
}

func agyRelevant(line []byte) bool {
	for _, w := range agyWanted {
		if bytes.Contains(line, w) {
			return true
		}
	}
	return false
}

func eachAgyRecord(r io.Reader, fn func(agyRecord)) error {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && agyRelevant(line) {
			var rec agyRecord
			if json.Unmarshal(line, &rec) == nil {
				fn(rec)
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

func agyPromptText(s string) string {
	if inner := between(s, "<USER_REQUEST>", "</USER_REQUEST>"); inner != "" {
		return inner
	}
	return strings.TrimSpace(s)
}

func scanAgy(path string, terms []string, summaries map[string]agySummary) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()

	id := agySessionID(path)
	m := Meta{
		ID:    id,
		Path:  path,
		Agent: AgentAgy,
	}
	if summaries == nil {
		summaries = loadAgySummaries(agyRoot(path))
	}
	if s, ok := summaries[id]; ok {
		m.Title = s.Title
		if s.CWD != "" {
			m.CWD = expandHome(s.CWD)
			m.Repo = repoName(m.CWD)
			m.Issue = issueNumber("", m.CWD)
		}
		if s.Subagent {
			m.Headless = true
		}
	}

	lower := make([]string, len(terms))
	for i, t := range terms {
		lower[i] = strings.ToLower(t)
	}
	counting := len(terms) > 0
	if counting {
		m.Hits = map[string]int{}
	}
	hit := func(text string) {
		text = strings.ToLower(text)
		for i, t := range lower {
			if strings.Contains(text, t) {
				m.Hits[terms[i]]++
			}
		}
	}

	err = eachAgyRecord(f, func(r agyRecord) {
		if !r.CreatedAt.IsZero() {
			if m.Started.IsZero() || r.CreatedAt.Before(m.Started) {
				m.Started = r.CreatedAt
			}
			if r.CreatedAt.After(m.Updated) {
				m.Updated = r.CreatedAt
			}
		}
		switch r.Type {
		case "USER_INPUT":
			if r.Source != "" && r.Source != "USER_EXPLICIT" {
				return
			}
			if text := agyPromptText(r.Content); text != "" {
				m.Prompts++
				if m.FirstPrompt == "" {
					m.FirstPrompt = text
				}
				if counting {
					hit(text)
				}
			}
		case "PLANNER_RESPONSE":
			if counting && m.Prompts > 0 && r.Content != "" {
				hit(r.Content)
			}
		}
	})
	if err != nil {
		return m, err
	}
	if m.Updated.IsZero() {
		if fi, err := os.Stat(path); err == nil {
			m.Updated = fi.ModTime()
		}
	}
	return m, nil
}

func readAgyTurns(path string) ([]Turn, error) {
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
	err = eachAgyRecord(f, func(r agyRecord) {
		switch r.Type {
		case "USER_INPUT":
			if r.Source != "" && r.Source != "USER_EXPLICIT" {
				return
			}
			if text := agyPromptText(r.Content); text != "" {
				turns = append(turns, Turn{Index: len(turns) + 1, Time: r.CreatedAt, Prompt: text})
			}
		case "PLANNER_RESPONSE":
			if text := strings.TrimSpace(r.Content); text != "" {
				add(Message{Kind: "text", Text: text})
			}
			for _, tc := range r.ToolCalls {
				add(Message{Kind: "tool_use", Tool: tc.Name, Text: toolInput(tc.Args)})
			}
		case "GENERIC":
			if text := strings.TrimSpace(r.Content); text != "" {
				add(Message{Kind: "tool_result", Text: text})
			}
		}
	})
	return turns, err
}
