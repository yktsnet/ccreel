package session

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Hit is one place matched by search. Snippet cuts out only the surroundings of the matched word.
type Hit struct {
	ID      string `json:"id"`
	Repo    string `json:"repo"`
	Title   string `json:"title"`
	Updated string `json:"updated"`
	Turn    int    `json:"turn"`
	Kind    string `json:"kind"`
	Snippet string `json:"snippet"`
}

type SearchOptions struct {
	Tools      bool // include tool_use and tool_result
	Context    int  // characters kept around the matched word
	Limit      int  // limit on the total count
	PerSession int  // limit on hits from one session
	Filter     func(Meta) bool
}

// Candidates returns the sessions containing query, narrowing raw jsonl with rg before decoding in full.
// Without rg, the same narrowing is done in Go.
func Candidates(configDir, query string) ([]string, error) {
	if _, err := exec.LookPath("rg"); err == nil {
		var hits []string
		// CCREEL_CONFIG_DIRS may include a config dir not used yet. rg fails on a missing path
		if root := filepath.Join(configDir, "projects"); dirExists(root) {
			h, err := rgFiles(query, root, "--max-depth", "2", "--glob", "*.jsonl")
			if err != nil {
				return nil, err
			}
			hits = append(hits, h...)
		}
		if root := filepath.Join(configDir, "brain"); dirExists(root) {
			// .system_generated is a hidden directory, so --hidden --no-ignore is needed
			h, err := rgFiles(query, root, "--hidden", "--no-ignore", "--max-depth", "4", "--glob", "transcript.jsonl")
			if err != nil {
				return nil, err
			}
			for _, p := range h {
				if isAgyTranscript(p) {
					hits = append(hits, p)
				}
			}
		}
		if root := filepath.Join(configDir, "sessions"); dirExists(root) {
			h, err := rgFiles(query, root, "--no-ignore", "--max-depth", "2", "--glob", "*.jsonl")
			if err != nil {
				return nil, err
			}
			for _, p := range h {
				if isPiSession(p) {
					hits = append(hits, p)
				}
			}
		}
		return hits, nil
	}
	paths, err := Discover(configDir)
	if err != nil {
		return nil, err
	}
	lq := bytes.ToLower([]byte(query))
	var hits []string
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err == nil && bytes.Contains(bytes.ToLower(b), lq) {
			hits = append(hits, p)
		}
	}
	return hits, nil
}

func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func rgFiles(query, root string, extra ...string) ([]string, error) {
	args := append([]string{"-l", "-F", "-i"}, extra...)
	args = append(args, "--", query, root)
	out, err := exec.Command("rg", args...).Output()
	var ee *exec.ExitError
	// rg exits with code 1 when nothing matches
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return nil, nil
	}
	return strings.Split(s, "\n"), nil
}

// Search reads candidates newest first and returns the places in prompts and responses that match query.
// A match in the raw jsonl string that exists only in escapes or tool output does not become a Hit.
func Search(paths []string, query string, opt SearchOptions) ([]Hit, error) {
	lq := strings.ToLower(query)
	var hits []Hit
	// Read one at a time in mtime order instead of Scanning all, so the count limit can stop early
	// When the same UUID is in several places (local and hub, projects before and after a move), read only the newer one.
	// Hub copies keep the original mtime, so on a tie the one passed first (local) remains
	seen := map[string]bool{}
	for _, p := range byMtime(paths) {
		m, err := Scan(p)
		if err != nil || m.Prompts == 0 || seen[m.ID] || (opt.Filter != nil && !opt.Filter(m)) {
			continue
		}
		seen[m.ID] = true
		turns, err := ReadTurns(m.Path)
		if err != nil {
			continue
		}
		n := 0
		emit := func(turn int, kind, text string) bool {
			snip, ok := snippet(text, lq, opt.Context)
			if !ok {
				return true
			}
			hits = append(hits, Hit{
				ID: m.ID, Repo: m.Repo, Title: m.Title, Updated: m.Updated.Format("2006-01-02T15:04:05Z07:00"),
				Turn: turn, Kind: kind, Snippet: snip,
			})
			n++
			return (opt.PerSession <= 0 || n < opt.PerSession) && (opt.Limit <= 0 || len(hits) < opt.Limit)
		}
	turns:
		for _, t := range turns {
			if !emit(t.Index, "prompt", t.Prompt) {
				break
			}
			for _, msg := range t.Messages {
				if msg.Kind != "text" && !opt.Tools {
					continue
				}
				if !emit(t.Index, msg.Kind, msg.Text) {
					break turns
				}
			}
		}
		if opt.Limit > 0 && len(hits) >= opt.Limit {
			break
		}
	}
	return hits, nil
}

func byMtime(paths []string) []string {
	type pm struct {
		path string
		mod  int64
	}
	ps := make([]pm, 0, len(paths))
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			ps = append(ps, pm{p, fi.ModTime().UnixNano()})
		}
	}
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].mod > ps[j].mod })
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.path
	}
	return out
}

// snippet cuts ctx characters around the matched word. Case-insensitive.
func snippet(text, lq string, ctx int) (string, bool) {
	lower := strings.ToLower(text)
	i := strings.Index(lower, lq)
	if i < 0 {
		return "", false
	}
	// With characters whose byte length changes under ToLower, positions cannot be aligned, so cut from the lowercased text
	src := text
	if len(lower) != len(text) {
		src = lower
	}
	head := []rune(src[:i])
	tail := []rune(src[i:])
	start := max(len(head)-ctx, 0)
	end := min(len([]rune(lq))+ctx, len(tail))
	s := string(head[start:]) + string(tail[:end])
	s = strings.Join(strings.Fields(s), " ")
	if start > 0 {
		s = "…" + s
	}
	if end < len(tail) {
		s += "…"
	}
	return s, true
}
