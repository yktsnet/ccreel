// Package finder searches for sessions from a query and ranks them. Both the human picker and the find
// that Claude calls from the skill go through here.
//
// Branching is hardcoded here rather than left to the LLM's judgment.
//
//	parse  splits the query into @repo, #number and words
//	collect gathers with rg, from all config dirs, sessions matching the number, title or body
//	score  scores Issue number match > title match > body match, plus same repo and recency
//	decide decides if first is well above second, otherwise lists the candidates and asks
package finder

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yktsnet/ccreel/internal/session"
)

// Query is the query split by role.
type Query struct {
	Terms []string `json:"terms,omitempty"`
	Issue string   `json:"issue,omitempty"`
	Repo  string   `json:"repo,omitempty"`
}

var numberRe = regexp.MustCompile(`^#?([0-9]+)$`)

// ParseQuery reads @repo as the repo, and #123 or 123 as an Issue number. The number is also kept as a body word
// so that it matches conversations on main that mentioned "PR #951".
func ParseQuery(words []string) Query {
	var q Query
	for _, w := range words {
		for _, f := range strings.Fields(w) {
			switch {
			case strings.HasPrefix(f, "@") && len(f) > 1:
				q.Repo = f[1:]
			case numberRe.MatchString(f):
				n := numberRe.FindStringSubmatch(f)[1]
				q.Issue = n
				q.Terms = append(q.Terms, n)
			default:
				q.Terms = append(q.Terms, f)
			}
		}
	}
	return q
}

type Options struct {
	ConfigDirs  []string // config dirs to search. The first is the default. The first copy of a conversation wins
	CurrentRepo string   // the caller's repo. Conversations in the same repo get extra points
	Exclude     []string // sessions to exclude (the one being talked in)
	Hidden      []string // entrypoints whose sessions are left out (session.DropCopies)
	Limit       int
	Now         time.Time
}

// Candidate is one ranked session. Reasons is the score breakdown, so people and Claude can read why it matched.
type Candidate struct {
	session.Meta
	ConfigDir string   `json:"config_dir"`
	Score     int      `json:"score"`
	Reasons   []string `json:"reasons"`
}

type Result struct {
	Query      Query       `json:"query"`
	Decided    bool        `json:"decided"`
	Candidates []Candidate `json:"candidates"`
}

const (
	issueScore    = 100
	titleScore    = 30
	bodyCap       = 20
	allTermsScore = 15
	sameRepoScore = 10
	recencyMax    = 5
	recencyDays   = 30
	// Treat as decided when first is at least 1.5x second and at least 20 points ahead
	decideRatio = 1.5
	decideGap   = 20
	// Number of candidates whose content is read. Numbers also match digits in tool output, giving hundreds of candidates.
	// Rank provisionally on rg hits alone and read only the top ones
	scanMax = 40
)

// bodyScore scores by the log of the hit line count: more hits score higher, without one session running far ahead
func bodyScore(n int) int {
	return min(bodyCap, int(math.Round(5*math.Log2(1+float64(n)))))
}

var ErrEmpty = errors.New("nothing to search for: give words, #issue or @repo")

// Find searches for sessions matching the query and returns them by descending score.
func Find(q Query, o Options) (Result, error) {
	res := Result{Query: q}
	if len(q.Terms) == 0 && q.Issue == "" && q.Repo == "" {
		return res, ErrEmpty
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	var all []Candidate
	// For a conversation both local and on the hub, keep the one from the earlier location (local)
	seen := map[string]bool{}
	for _, dir := range o.ConfigDirs {
		cs, err := collect(q, o, dir)
		if err != nil {
			return res, err
		}
		for _, c := range cs {
			if !seen[c.ID] {
				seen[c.ID] = true
				all = append(all, c)
			}
		}
	}
	metas := make([]session.Meta, len(all))
	for i, c := range all {
		metas[i] = c.Meta
	}
	original := map[string]bool{}
	for _, m := range session.DropCopies(metas, o.Hidden) {
		original[m.ID] = true
	}
	var kept []Candidate
	for _, c := range all {
		if !original[c.ID] {
			continue
		}
		if slices.Contains(o.Exclude, c.ID) || (q.Repo != "" && c.Repo != q.Repo) {
			continue
		}
		if score(&c, q, o) {
			kept = append(kept, c)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].Score != kept[j].Score {
			return kept[i].Score > kept[j].Score
		}
		return kept[i].Updated.After(kept[j].Updated)
	})
	res.Decided = decided(kept)
	if o.Limit > 0 && len(kept) > o.Limit {
		kept = kept[:o.Limit]
	}
	res.Candidates = kept
	return res, nil
}

// With only one candidate, second place counts as 0. A lone session with a single body hit must not read as decided
func decided(cs []Candidate) bool {
	if len(cs) == 0 {
		return false
	}
	a, b := float64(cs[0].Score), 0.0
	if len(cs) > 1 {
		b = float64(cs[1].Score)
	}
	return a >= b*decideRatio && a-b >= decideGap
}

// collect gathers from one config dir the sessions matching the number or any word, with body hit counts per word.
// With only @repo, the body is not searched and all of that repo's sessions are candidates.
func collect(q Query, o Options, configDir string) ([]Candidate, error) {
	var out []Candidate
	if fi, err := os.Stat(filepath.Join(configDir, "projects")); err == nil && fi.IsDir() {
		cs, err := collectJSONL(q, o, configDir, "projects", `"(aiTitle|customTitle)":"[^"]*`)
		if err != nil {
			return nil, err
		}
		out = append(out, cs...)
	}
	if session.IsPiDir(configDir) {
		cs, err := collectJSONL(q, o, configDir, "sessions", `"type":"session_info".*"name":"[^"]*`)
		if err != nil {
			return nil, err
		}
		out = append(out, cs...)
	}
	if fi, err := os.Stat(filepath.Join(configDir, "brain")); err == nil && fi.IsDir() {
		cs, err := collectAgy(q, o, configDir)
		if err != nil {
			return nil, err
		}
		out = append(out, cs...)
	}
	return out, nil
}

// collectJSONL covers Claude Code and Pi, which both keep one jsonl per session two levels down.
// titlePat is the regexp up to where the title text starts.
func collectJSONL(q Query, o Options, configDir, sub, titlePat string) ([]Candidate, error) {
	root := filepath.Join(configDir, sub)
	found := map[string]bool{}
	prelim := map[string]int{}
	if len(q.Terms) == 0 && q.Issue == "" {
		paths, err := filepath.Glob(filepath.Join(root, "*", "*.jsonl"))
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			found[p] = true
		}
	}
	// The repo is unknown until Scan, but not excluding before capping the number read lets other repos' candidates push these out.
	// Meta.Repo comes from the tail of one of the cwds (the original repo for a worktree), so those without that name in any cwd can go
	var inRepo map[string]int
	if q.Repo != "" {
		var err error
		inRepo, err = count(root, `"cwd":"[^"]*/`+regexp.QuoteMeta(q.Repo)+`[/".]`, false)
		if err != nil {
			return nil, err
		}
	}
	if q.Issue != "" {
		// The number is in the branch or worktree name. Meta.Issue verifies it, so cast a wide net here
		pat := fmt.Sprintf(`/%s-[A-Za-z]|"gitBranch":"%s-[A-Za-z]`, q.Issue, q.Issue)
		counts, err := count(root, pat, false)
		if err != nil {
			return nil, err
		}
		for p := range counts {
			found[p] = true
			prelim[p] += issueScore
		}
	}
	for _, t := range q.Terms {
		counts, err := count(root, t, true)
		if err != nil {
			return nil, err
		}
		for p, n := range counts {
			found[p] = true
			prelim[p] += bodyScore(n)
		}
		// The title is on its own lines of the jsonl. Old renamed titles match too, which is fine for a provisional rank
		titles, err := count(root, titlePat+regexp.QuoteMeta(t), false)
		if err != nil {
			return nil, err
		}
		for p := range titles {
			prelim[p] += titleScore
		}
	}
	return finishCollect(found, prelim, inRepo, q, o, configDir), nil
}

func collectAgy(q Query, o Options, configDir string) ([]Candidate, error) {
	root := filepath.Join(configDir, "brain")
	allPaths, err := filepath.Glob(filepath.Join(root, "*", ".system_generated", "logs", "transcript.jsonl"))
	if err != nil {
		return nil, err
	}
	if len(allPaths) == 0 {
		return nil, nil
	}
	info := session.LoadAgyInfo(configDir)
	byID := make(map[string]string, len(allPaths))
	var inRepo map[string]int
	if q.Repo != "" {
		inRepo = map[string]int{}
	}
	for _, p := range allPaths {
		id := session.ID(p)
		byID[id] = p
		if inRepo != nil && info[id].Repo == q.Repo {
			inRepo[p] = 1
		}
	}
	found := map[string]bool{}
	prelim := map[string]int{}
	if len(q.Terms) == 0 && q.Issue == "" {
		for _, p := range allPaths {
			found[p] = true
		}
	}
	for _, t := range q.Terms {
		counts, err := countAgy(root, t, allPaths)
		if err != nil {
			return nil, err
		}
		for p, n := range counts {
			found[p] = true
			prelim[p] += bodyScore(n)
		}
		lt := strings.ToLower(t)
		for id, p := range byID {
			if title := info[id].Title; title != "" && strings.Contains(strings.ToLower(title), lt) {
				found[p] = true
				prelim[p] += titleScore
			}
		}
	}
	return finishCollect(found, prelim, inRepo, q, o, configDir), nil
}

func finishCollect(found map[string]bool, prelim, inRepo map[string]int, q Query, o Options, configDir string) []Candidate {
	paths := make([]string, 0, len(found))
	mtime := map[string]int64{}
	for p := range found {
		if inRepo != nil && inRepo[p] == 0 {
			continue
		}
		if slices.Contains(o.Exclude, session.ID(p)) {
			continue
		}
		if fi, err := os.Stat(p); err == nil {
			mtime[p] = fi.ModTime().UnixNano()
		}
		paths = append(paths, p)
	}
	// Leaving it to map order would change which of the tied ones get read on each run
	sort.Slice(paths, func(i, j int) bool {
		a, b := paths[i], paths[j]
		if prelim[a] != prelim[b] {
			return prelim[a] > prelim[b]
		}
		if mtime[a] != mtime[b] {
			return mtime[a] > mtime[b]
		}
		return a < b
	})
	if len(paths) > scanMax {
		paths = paths[:scanMax]
	}
	// rg counts raw jsonl lines, so it also hits tool output, injected CLAUDE.md and past ccreel find calls.
	// So that the body score reflects what was said, recount only prompts and text responses while reading
	var out []Candidate
	for _, m := range session.ScanAllTerms(paths, q.Terms) {
		out = append(out, Candidate{Meta: m, ConfigDir: configDir})
	}
	return out
}

// score assigns points and returns true if the candidate should be kept.
func score(c *Candidate, q Query, o Options) bool {
	matchedAny := false
	if q.Issue != "" && c.Issue == q.Issue {
		c.Score += issueScore
		c.Reasons = append(c.Reasons, "issue #"+q.Issue)
		matchedAny = true
	}
	title := strings.ToLower(c.Title)
	all := len(q.Terms) > 0
	for _, t := range q.Terms {
		inTitle := title != "" && strings.Contains(title, strings.ToLower(t))
		n := c.Hits[t]
		if inTitle {
			c.Score += titleScore
			c.Reasons = append(c.Reasons, "title:"+t)
		}
		if n > 0 {
			c.Score += bodyScore(n)
			c.Reasons = append(c.Reasons, fmt.Sprintf("body:%s×%d", t, n))
		}
		if !inTitle && n == 0 {
			all = false
		} else {
			matchedAny = true
		}
	}
	if all && len(q.Terms) > 1 {
		c.Score += allTermsScore
		c.Reasons = append(c.Reasons, "all terms")
	}
	if !matchedAny && (len(q.Terms) > 0 || q.Issue != "") {
		return false
	}
	if q.Repo != "" {
		c.Reasons = append(c.Reasons, "repo @"+q.Repo)
	}
	if o.CurrentRepo != "" && c.Repo == o.CurrentRepo {
		c.Score += sameRepoScore
		c.Reasons = append(c.Reasons, "same repo")
	}
	if age := o.Now.Sub(c.Updated).Hours() / 24; age < recencyDays {
		c.Score += int(math.Round(recencyMax * (recencyDays - age) / recencyDays))
	}
	return true
}

// count returns, per session directly under projects, the number of lines matching pattern. Case-insensitive.
// Without rg, the same is done in Go.
func count(root, pattern string, fixed bool) (map[string]int, error) {
	return countWith(root, pattern, fixed, []string{"--max-depth", "2", "--glob", "*.jsonl"}, func() ([]string, error) {
		return filepath.Glob(filepath.Join(root, "*", "*.jsonl"))
	})
}

func countAgy(root, pattern string, paths []string) (map[string]int, error) {
	return countWith(root, pattern, true, []string{"--hidden", "--no-ignore", "--max-depth", "4", "--glob", "transcript.jsonl"}, func() ([]string, error) {
		return paths, nil
	})
}

func countWith(root, pattern string, fixed bool, rgOpts []string, fallbackPaths func() ([]string, error)) (map[string]int, error) {
	out := map[string]int{}
	if _, err := exec.LookPath("rg"); err == nil {
		args := append([]string{"-c", "-i"}, rgOpts...)
		if fixed {
			args = append(args, "-F")
		}
		args = append(args, "-e", pattern, root)
		b, err := exec.Command("rg", args...).Output()
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			i := strings.LastIndex(line, ":")
			if i < 0 {
				continue
			}
			if n, err := strconv.Atoi(line[i+1:]); err == nil {
				out[line[:i]] = n
			}
		}
		return out, nil
	}
	re, err := regexp.Compile("(?i)" + map[bool]string{true: regexp.QuoteMeta(pattern), false: pattern}[fixed])
	if err != nil {
		return nil, err
	}
	paths, err := fallbackPaths()
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		n := 0
		for _, line := range bytes.Split(b, []byte("\n")) {
			if re.Match(line) {
				n++
			}
		}
		if n > 0 {
			out[p] = n
		}
	}
	return out, nil
}
