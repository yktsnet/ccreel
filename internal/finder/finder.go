// Package finder は、言葉からセッションを探して順位を付ける。人の picker と、Claude が skill から呼ぶ find の
// 両方がここを通る。
//
// 分岐は LLM に判断させず、ここで決め打ちにする。
//
//	parse  言葉を @リポ・#番号・語に分ける
//	collect 全部の config dir から、番号・タイトル・本文のどれかに当たるセッションを rg で集める
//	score  Issue 番号の一致 > タイトルの一致 > 本文の一致、に同じリポと新しさを足して点を付ける
//	decide 1位が2位より十分に上なら決まり、そうでなければ候補を並べて聞く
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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yktsnet/ccreel/internal/session"
)

// Query は言葉を役割ごとに分けたもの。
type Query struct {
	Terms []string `json:"terms,omitempty"`
	Issue string   `json:"issue,omitempty"`
	Repo  string   `json:"repo,omitempty"`
}

var numberRe = regexp.MustCompile(`^#?([0-9]+)$`)

// ParseQuery は @リポ をリポの指定、#123 か 123 を Issue 番号として読む。番号は main の上で
// 「PR #951」と話した会話にも当たるよう、本文の語としても残す。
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
	ConfigDirs  []string // 探す config dir。先頭が既定のもの。同じ会話は先にある方を使う
	CurrentRepo string   // 呼ばれたリポ。同じリポの会話に点を足す
	Exclude     string   // 外すセッション（いま話しているもの）
	Limit       int
	Now         time.Time
}

// Candidate は順位の付いたセッション1本。Reasons は点の内訳で、人と Claude が当たった理由を読むために出す。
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
	// 決まりとみなすのは、1位が2位の1.5倍以上で、かつ20点以上離れているとき
	decideRatio = 1.5
	decideGap   = 20
	// 中身を読む候補の数。番号はツールの出力の数字にも当たり、候補が数百本になることがある。
	// rg の当たりだけで仮の順位を付け、上位だけを読む
	scanMax = 40
)

// bodyScore は当たり行数の対数で点を付ける。数が多いほど上がるが、1本が飛び抜けすぎないようにする
func bodyScore(n int) int {
	return min(bodyCap, int(math.Round(5*math.Log2(1+float64(n)))))
}

var ErrEmpty = errors.New("nothing to search for: give words, #issue or @repo")

// Find は言葉に当たるセッションを探し、点の高い順に返す。
func Find(q Query, o Options) (Result, error) {
	res := Result{Query: q}
	if len(q.Terms) == 0 && q.Issue == "" && q.Repo == "" {
		return res, ErrEmpty
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	var all []Candidate
	// 手元とハブの両方にある会話は、先に並んだ置き場（手元）の方を残す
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
	var kept []Candidate
	for _, c := range all {
		if c.ID == o.Exclude || (q.Repo != "" && c.Repo != q.Repo) {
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

// 候補が1本だけのときは2位を0点とみなす。本文に1回出ただけの1本を、決まりとして読ませない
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

// collect は1つの config dir から、番号・言葉のどれかに当たるセッションを集め、言葉ごとの本文の当たり数を添える。
// @リポ だけの指定では本文を探さず、そのリポの全部のセッションを候補にする。
func collect(q Query, o Options, configDir string) ([]Candidate, error) {
	var out []Candidate
	if fi, err := os.Stat(filepath.Join(configDir, "projects")); err == nil && fi.IsDir() {
		cs, err := collectClaude(q, o, configDir)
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

func collectClaude(q Query, o Options, configDir string) ([]Candidate, error) {
	root := filepath.Join(configDir, "projects")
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
	// リポは Scan するまで決まらないが、読む本数を絞る前に外さないと、他のリポの候補に押し出される。
	// Meta.Repo は cwd のどれかの末尾（worktree なら元のリポ）から取るので、その名前が cwd に無いものは外してよい
	var inRepo map[string]int
	if q.Repo != "" {
		var err error
		inRepo, err = count(root, `"cwd":"[^"]*/`+regexp.QuoteMeta(q.Repo)+`[/".]`, false)
		if err != nil {
			return nil, err
		}
	}
	if q.Issue != "" {
		// 番号はブランチ名か worktree の名前に入る。Meta.Issue で確かめるので、ここでは候補を広めに拾う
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
		// タイトルは jsonl の ai-title と custom-title の行にある。付け直された古いタイトルにも当たるが、仮の順位には足りる
		titles, err := count(root, `"(aiTitle|customTitle)":"[^"]*`+regexp.QuoteMeta(t), false)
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
		if o.Exclude != "" && session.ID(p) == o.Exclude {
			continue
		}
		if fi, err := os.Stat(p); err == nil {
			mtime[p] = fi.ModTime().UnixNano()
		}
		paths = append(paths, p)
	}
	// map の順に任せると、同点のどれを読むかが実行のたびに変わる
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
	// rg の数は jsonl の生の行なので、ツールの出力・注入された CLAUDE.md・過去に ccreel find を呼んだ行にも当たる。
	// 本文の点は、会話で話したかで付けるよう、読むときに発言と文章の応答だけで数え直す
	var out []Candidate
	for _, m := range session.ScanAllTerms(paths, q.Terms) {
		out = append(out, Candidate{Meta: m, ConfigDir: configDir})
	}
	return out
}

// score は点を付け、残すべき候補なら true を返す。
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

// count は projects 直下のセッションごとに、pattern に当たった行の数を返す。大文字小文字は区別しない。
// rg が無ければ同じことを Go で行う。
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
