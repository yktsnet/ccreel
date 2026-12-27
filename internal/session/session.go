package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Meta is what one list row needs. It holds no body.
type Meta struct {
	ID          string    `json:"id"`
	Path        string    `json:"path"`
	Agent       string    `json:"agent,omitempty"`
	Model       string    `json:"model,omitempty"`    // the model that answered first. Set only for Pi, where one session can use several
	Provider    string    `json:"provider,omitempty"` // the provider of Model, as Pi records it
	Project     string    `json:"project"`
	CWD         string    `json:"cwd"`
	Repo        string    `json:"repo"`
	Branch      string    `json:"branch,omitempty"`
	Issue       string    `json:"issue,omitempty"`
	Title       string    `json:"title"`
	FirstPrompt string    `json:"first_prompt"`
	Prompts     int       `json:"prompts"`
	Started     time.Time `json:"started"`
	Updated     time.Time `json:"updated"`
	// Entrypoint is what ran Claude Code (cli, or the name an embedding tool sends), when it is the same in the whole session
	Entrypoint string `json:"entrypoint,omitempty"`
	// A session run with claude -p. Not a human conversation, so not listed
	Headless bool `json:"-"`
	// per word passed to ScanAllTerms, the number of prompts and text responses containing it. Tool input/output is not counted
	Hits map[string]int `json:"-"`
}

// Tag is the label lists show for sessions not made by Claude Code, such as agy or pi:<model>.
func (m Meta) Tag() string {
	if m.Agent != "" && m.Model != "" {
		return m.Agent + ":" + m.Model
	}
	return m.Agent
}

// IsLocalOnly reports whether configDir belongs to an agent whose sessions the hub does not carry.
func IsLocalOnly(configDir string) bool {
	return IsAgyDir(configDir)
}

// Discover returns the sessions directly under projects, the transcripts under Antigravity's brain and Pi's sessions.
// Attachments such as <uuid>/subagents are not listed.
func Discover(configDir string) ([]string, error) {
	claude, err := filepath.Glob(filepath.Join(configDir, "projects", "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	agy, err := filepath.Glob(filepath.Join(configDir, "brain", "*", ".system_generated", "logs", "transcript.jsonl"))
	if err != nil {
		return nil, err
	}
	pi, err := filepath.Glob(filepath.Join(configDir, "sessions", "--*--", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	return append(append(claude, agy...), pi...), nil
}

// ErrNotFound means no session matches the ID.
var ErrNotFound = errors.New("no session matches")

// Find looks up a session by the leading characters of its UUID. Fails on several candidates to avoid opening the wrong one.
// The same UUID in several projects is a session that moved to another repo midway; return the most recently updated.
func Find(configDir, prefix string) (string, error) {
	if prefix == "" || strings.Trim(prefix, "0123456789abcdef-") != "" {
		return "", fmt.Errorf("invalid session id %q", prefix)
	}
	paths, err := filepath.Glob(filepath.Join(configDir, "projects", "*", prefix+"*.jsonl"))
	if err != nil {
		return "", err
	}
	agyPaths, err := filepath.Glob(filepath.Join(configDir, "brain", prefix+"*", ".system_generated", "logs", "transcript.jsonl"))
	if err != nil {
		return "", err
	}
	paths = append(paths, agyPaths...)
	piPaths, err := filepath.Glob(filepath.Join(configDir, "sessions", "--*--", "*_"+prefix+"*.jsonl"))
	if err != nil {
		return "", err
	}
	paths = append(paths, piPaths...)
	if len(paths) == 0 {
		return "", fmt.Errorf("%w %q in %s", ErrNotFound, prefix, configDir)
	}
	var ids []string
	for _, p := range paths {
		if id := ID(p); !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > 1 {
		return "", fmt.Errorf("%q matches %d sessions: %s", prefix, len(ids), strings.Join(ids, ", "))
	}
	return newest(paths), nil
}

// ID extracts the UUID from a session file path.
func ID(path string) string {
	if isAgyTranscript(path) {
		return agySessionID(path)
	}
	if IsPiSession(path) {
		return piSessionID(path)
	}
	return strings.TrimSuffix(filepath.Base(path), ".jsonl")
}

func newest(paths []string) string {
	var best string
	var bt time.Time
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && (best == "" || fi.ModTime().After(bt)) {
			best, bt = p, fi.ModTime()
		}
	}
	if best == "" {
		return paths[0]
	}
	return best
}

type record struct {
	Type        string          `json:"type"`
	IsMeta      bool            `json:"isMeta"`
	IsSidechain bool            `json:"isSidechain"`
	CWD         string          `json:"cwd"`
	GitBranch   string          `json:"gitBranch"`
	Entrypoint  string          `json:"entrypoint"`
	Timestamp   time.Time       `json:"timestamp"`
	AITitle     string          `json:"aiTitle"`
	CustomTitle string          `json:"customTitle"`
	Message     json.RawMessage `json:"message"`
}

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// Lines irrelevant to reading the body (raw API data etc.) reach several MB, so dispatch by type before decoding.
var wanted = [][]byte{
	[]byte(`"type":"user"`),
	[]byte(`"type":"assistant"`),
	[]byte(`"type":"ai-title"`),
	[]byte(`"type":"custom-title"`),
}

func relevant(line []byte) bool {
	for _, w := range wanted {
		if bytes.Contains(line, w) {
			return true
		}
	}
	return false
}

// Scan reads one session and assembles the list information.
func Scan(path string) (Meta, error) {
	return scan(path, nil)
}

// With terms, scan counts Meta.Hits during the same read. Rereading just to count would slow down find
func scan(path string, terms []string) (Meta, error) {
	if isAgyTranscript(path) {
		return scanAgy(path, terms, nil)
	}
	if IsPiSession(path) {
		return scanPi(path, terms)
	}
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()

	m := Meta{
		ID:      ID(path),
		Path:    path,
		Project: filepath.Base(filepath.Dir(path)),
	}
	var firstCWD string
	var branch, cwd string
	var custom string
	entrypoints := map[string]bool{}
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
	err = eachRecord(f, func(r record) {
		if !r.Timestamp.IsZero() {
			if m.Started.IsZero() || r.Timestamp.Before(m.Started) {
				m.Started = r.Timestamp
			}
			if r.Timestamp.After(m.Updated) {
				m.Updated = r.Timestamp
			}
		}
		if r.CWD != "" {
			m.CWD = expandHome(r.CWD)
			if firstCWD == "" {
				firstCWD = m.CWD
			}
		}
		if r.Entrypoint != "" {
			entrypoints[r.Entrypoint] = true
		}
		if r.Entrypoint == "sdk-cli" {
			m.Headless = true
		}
		if r.GitBranch != "" {
			m.Branch = r.GitBranch
		}
		// Removing the worktree after a PR ends on main, so keep a number that appeared midway
		if m.Branch != branch || m.CWD != cwd {
			branch, cwd = m.Branch, m.CWD
			if n := issueNumber(branch, cwd); n != "" {
				m.Issue = n
			}
		}
		switch r.Type {
		case "ai-title":
			// Retitled as the conversation goes, so use the last one
			m.Title = r.AITitle
		case "custom-title":
			custom = r.CustomTitle
		case "user":
			if text, ok := promptText(r); ok {
				m.Prompts++
				if m.FirstPrompt == "" {
					m.FirstPrompt = text
				}
				if counting {
					hit(text)
				}
			}
		case "assistant":
			// As in ReadTurns, responses before the first prompt and subagent-side responses are not counted
			if counting && m.Prompts > 0 && !r.IsSidechain {
				for _, b := range contentBlocks(r.Message) {
					if b.Type == "text" {
						hit(b.Text)
					}
				}
			}
		}
	})
	if err != nil {
		return m, err
	}
	if len(entrypoints) == 1 {
		for e := range entrypoints {
			m.Entrypoint = e
		}
	}
	if m.Updated.IsZero() {
		if fi, err := os.Stat(path); err == nil {
			m.Updated = fi.ModTime()
		}
	}
	// A name set with /rename takes precedence over ai-titles added after it
	if custom != "" {
		m.Title = custom
	}
	m.Repo = repoName(repoCWD(firstCWD, m.CWD))
	return m, nil
}

func eachRecord(r io.Reader, fn func(record)) error {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && relevant(line) {
			var rec record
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

// promptText extracts only prompts typed by a person, excluding tool_result, isMeta and subagent-side ones.
func promptText(r record) (string, bool) {
	if r.IsMeta || r.IsSidechain || len(r.Message) == 0 {
		return "", false
	}
	var msg message
	if json.Unmarshal(r.Message, &msg) != nil {
		return "", false
	}
	var text string
	if json.Unmarshal(msg.Content, &text) != nil {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(msg.Content, &blocks) != nil {
			return "", false
		}
		// A prompt with an image has image and text blocks side by side. Only one containing tool_result is not a prompt
		for _, b := range blocks {
			switch b.Type {
			case "text":
				text += b.Text
			case "tool_result":
				return "", false
			}
		}
	}
	text = commandText(strings.TrimSpace(text))
	for _, p := range notPrompts {
		if strings.HasPrefix(text, p) {
			return "", false
		}
	}
	return text, text != ""
}

// Recorded in the same shape as a person's prompt, but not typed by a person
var notPrompts = []string{
	// summary inserted automatically after compact
	"This session is being continued from a previous conversation",
	// marker left when a response is stopped. `[Request interrupted by user for tool use]` also exists
	"[Request interrupted by user",
}

// Slash commands are recorded with <command-name> and <command-args> tags, so restore the typed form.
// Command output such as <local-command-stdout> is not a prompt, so drop it.
func commandText(s string) string {
	// Pasted text is wrapped in tags but is a person's prompt
	if !strings.HasPrefix(s, "<") || strings.HasPrefix(s, "<pasted_content") {
		return s
	}
	name := between(s, "<command-name>", "</command-name>")
	if name == "" {
		return ""
	}
	if args := between(s, "<command-args>", "</command-args>"); args != "" {
		return name + " " + args
	}
	return name
}

func between(s, open, close string) string {
	i := strings.Index(s, open)
	if i < 0 {
		return ""
	}
	s = s[i+len(open):]
	j := strings.Index(s, close)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(s[:j])
}

// Sessions started inside a worktree are listed under the original repo's name. Two worktree layouts are handled:
// .claude/worktrees/<name> inside the repo, and <repo>.wt/<name> next to the repo.
// cwd can also be the holding directory itself (.../.claude/worktrees or .../<repo>.wt): records where a worktree
// only on the other device was rewritten to a local ancestor take this form.
func repoName(cwd string) string {
	if cwd == "" {
		return ""
	}
	const wt = "/.claude/worktrees"
	if i := strings.Index(cwd+"/", wt+"/"); i >= 0 {
		cwd = cwd[:i]
	}
	if dir, _, ok := siblingWorktree(cwd); ok {
		return strings.TrimSuffix(filepath.Base(dir), siblingSuffix)
	}
	return filepath.Base(cwd)
}

const siblingSuffix = ".wt"

// siblingWorktree, when cwd is <repo>.wt or <repo>.wt/<name> (or below), returns
// the <repo>.wt path and the worktree name.
func siblingWorktree(cwd string) (dir, name string, ok bool) {
	parts := strings.Split(filepath.Clean(cwd), "/")
	for i, p := range parts {
		if strings.HasSuffix(p, siblingSuffix) && len(p) > len(siblingSuffix) {
			if i+1 < len(parts) {
				name = parts[i+1]
			}
			return strings.Join(parts[:i+1], "/"), name, true
		}
	}
	return "", "", false
}

// Hub jsonl stores the leading home of cwd as "~". Reading the hub directly gives the same cwd as a pulled copy
func expandHome(cwd string) string {
	if cwd != "~" && !strings.HasPrefix(cwd, "~/") {
		return cwd
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return cwd
	}
	return strings.TrimRight(home, "/") + cwd[1:]
}

// The repo is decided by where it started. Even after cd to another repo, the conversation's subject is in the starting one.
// When started in home and then moved into a repo, home tells nothing, so use the last location.
func repoCWD(first, last string) string {
	home, _ := os.UserHomeDir()
	if first == "" || (home != "" && filepath.Clean(first) == filepath.Clean(home)) {
		return last
	}
	return first
}

// The Issue number comes from a branch name like task/417-s3-journal-store, or the leading digits of the worktree name.
// Digits count as a number only when directly followed by "-<letter>", so dates like day/2026-10-08 are not picked up.
var issueRe = regexp.MustCompile(`(?:^|/)([0-9]+)-[A-Za-z]`)

func issueNumber(branch, cwd string) string {
	if m := issueRe.FindStringSubmatch(branch); m != nil {
		return m[1]
	}
	if _, wt, ok := strings.Cut(cwd, "/.claude/worktrees/"); ok {
		if m := issueRe.FindStringSubmatch(wt); m != nil {
			return m[1]
		}
	}
	if _, wt, ok := siblingWorktree(cwd); ok {
		if m := issueRe.FindStringSubmatch(wt); m != nil {
			return m[1]
		}
	}
	return ""
}

// ScanAll reads in parallel and returns newest first. Unreadable files and sessions without a person's prompt are skipped.
// When the same UUID is in several projects, only the most recently updated is kept.
func ScanAll(paths []string) []Meta {
	return ScanAllTerms(paths, nil)
}

// ScanAllTerms returns the same list as ScanAll, with per-word hit counts in each row's Hits.
func ScanAllTerms(paths []string, terms []string) []Meta {
	var metas []Meta
	for _, m := range scanEach(paths, terms) {
		if m != nil {
			metas = append(metas, *m)
		}
	}
	return finish(metas)
}

// scanEach returns results in the same order as paths. Unreadable files become nil
func scanEach(paths []string, terms []string) []*Meta {
	// Antigravity conversations are read once per root together, not one sqlite3 call each
	agyByRoot := map[string]map[string]agySummary{}
	for _, p := range paths {
		if isAgyTranscript(p) {
			r := agyRoot(p)
			if _, ok := agyByRoot[r]; !ok {
				agyByRoot[r] = loadAgySummaries(r)
			}
		}
	}
	out := make([]*Meta, len(paths))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, p := range paths {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			var (
				m   Meta
				err error
			)
			if isAgyTranscript(p) {
				m, err = scanAgy(p, terms, agyByRoot[agyRoot(p)])
			} else {
				m, err = scan(p, terms)
			}
			if err == nil {
				out[i] = &m
			}
		}()
	}
	wg.Wait()
	return out
}

// finish drops sessions without a person's prompt and claude -p sessions, and sorts newest first.
// When the same UUID is in several projects, only the most recently updated is kept.
func finish(all []Meta) []Meta {
	metas := all[:0]
	for _, m := range all {
		if m.Prompts > 0 && !m.Headless {
			metas = append(metas, m)
		}
	}
	sort.SliceStable(metas, func(i, j int) bool { return metas[i].Updated.After(metas[j].Updated) })
	seen := map[string]bool{}
	uniq := metas[:0]
	for _, m := range metas {
		if !seen[m.ID] {
			seen[m.ID] = true
			uniq = append(uniq, m)
		}
	}
	return uniq
}
