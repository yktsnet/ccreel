// Package picker は fzf で一覧から選ばせ、選んだセッションを resume する。
package picker

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/yktsnet/ccreel/internal/session"
)

const (
	dim   = "\x1b[2m"
	reset = "\x1b[0m"
)

// Line は fzf に渡す1行で、列は「UUID・タイトル・@リポ #番号・いつ・24時間以内の経過」。UUID は画面に出さず、選ばれた行から ID を取り出すのに使う。
// 狭いペインでもまずタイトルが見えるようタイトルを先頭に置き、リポと日時は後ろに薄く出す。
// fzf の中で @リポ・#番号 と打てば、その語にだけ当たる。タイトルの中の同じ言葉と混ざらない
func Line(m session.Meta, now time.Time) string {
	title := m.Title
	if title == "" {
		title = m.FirstPrompt
	}
	title = strings.Join(strings.Fields(title), " ")
	var tags []string
	if m.Agent != "" {
		tags = append(tags, "["+m.Agent+"]")
	}
	if m.Repo != "" {
		tags = append(tags, "@"+m.Repo)
	}
	if m.Issue != "" {
		tags = append(tags, "#"+m.Issue)
	}
	return fmt.Sprintf("%s\t%s\t%s%s%s\t%s%s%s\t%s%s%s", m.ID, title, dim, strings.Join(tags, " "), reset, dim, Ago(m.Updated, now), reset, dim, Elapsed(m.Updated, now), reset)
}

// Ago は一覧に出す日の目安で、更新からの経過時間を24時間ごとに数える。
// 暦の日で数えると、深夜0時をまたいで終えた作業が *0 と *1 に割れ、昨夜の作業をまとめて探せない。
// 9日前までは * に続けて日数（24時間以内は *0、24〜48時間前は *1）、それより前は週（2w）で返す。
// fzf はあいまいに当てるので、*1 が *10〜*19 にも当たらないよう、* を付けるのは1桁の日数だけにする
func Ago(t, now time.Time) string {
	days := max(int(now.Sub(t)/(24*time.Hour)), 0)
	if days < 10 {
		return fmt.Sprintf("*%d", days)
	}
	return fmt.Sprintf("%dw", days/7)
}

// Elapsed は24時間以内（*0）の分にだけ添える経過時間で、1分未満は now、60分未満は分（12m）、それ以上は時間（23h）で返す。
// *0 の中で並ぶ順の見当と、別のペインや端末でいま開いているかもしれないことが分かれば足りるので、分と時間を組み合わせない
func Elapsed(t, now time.Time) string {
	if Ago(t, now) != "*0" {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return fmt.Sprintf("%dh", int(d/time.Hour))
}

type Options struct {
	Self      string   // プレビューで呼ぶ ccreel 自身のパス
	ConfigDir string   // プレビューの ccreel に渡す
	Query     string   // fzf の初期の絞り込み
	Extra     []string // CCREEL_FZF_OPTS から足す fzf の引数
}

// ErrCancelled は fzf を Esc などで閉じたとき。
var ErrCancelled = errors.New("cancelled")

// Pick は fzf を開き、選ばれたセッションの UUID を選んだ順に返す。Tab で複数を選べる。
func Pick(metas []session.Meta, o Options) ([]string, error) {
	if len(metas) == 0 {
		return nil, fmt.Errorf("no sessions in %s", o.ConfigDir)
	}
	var in bytes.Buffer
	now := time.Now()
	for _, m := range metas {
		in.WriteString(Line(m, now))
		in.WriteByte('\n')
	}
	preview := fmt.Sprintf("%s preview {1} --config-dir %s", shellQuote(o.Self), shellQuote(o.ConfigDir))
	// プレビューは Markdown なので、bat があれば色を付けて読ませる
	if bat, err := exec.LookPath("bat"); err == nil {
		preview += " | " + shellQuote(bat) + " --language md --style plain --color always --paging never --theme ansi"
	}
	args := []string{
		// --no-sort で、絞り込んでも渡した順（新しい順か find の順位）を保つ。
		// 経過時間（--with-nth 後の4列目）は --nth で絞り込みから外す。数字が当たると *1 や 12 が *0 の行にも当たる
		"--delimiter", "\t", "--with-nth", "2..", "--nth", "1..3", "--no-sort", "--ansi", "--tabstop", "2", "--multi",
		// 全画面で開く。--height の表示は閉じたあとも描いたものが残り、resume した claude の画面と重なる
		"--layout", "reverse", "--no-height",
		// 幅が足りない端末では、タイトルを切らないようにプレビューを下へ回す。fzf の <N は端末ではなくプレビュー欄の幅で比べる
		"--preview", preview, "--preview-window", "right,55%,wrap,<60(down,45%,wrap)",
		"--bind", "ctrl-/:toggle-preview",
		"--header", "enter: resume · tab: select several (tmux windows) · ctrl-/: preview · narrow with @repo #issue *0 (last 24h) *1 …",
		"--query", o.Query,
	}
	args = append(args, o.Extra...)
	cmd := exec.Command("fzf", args...)
	cmd.Stdin = &in
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	var ee *exec.ExitError
	// fzf は何も選ばずに閉じると 130、一致が無いと 1 を返す
	if errors.As(err, &ee) && (ee.ExitCode() == 130 || ee.ExitCode() == 1) {
		return nil, ErrCancelled
	}
	if err != nil {
		return nil, fmt.Errorf("fzf: %w", err)
	}
	ids := selectedIDs(string(out))
	if len(ids) == 0 {
		return nil, ErrCancelled
	}
	return ids, nil
}

func selectedIDs(out string) []string {
	var ids []string
	for _, l := range strings.Split(out, "\n") {
		if id, _, _ := strings.Cut(strings.TrimSpace(l), "\t"); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// ResumeDir は resume するときに入るディレクトリを決める。記録された cwd が手元に無ければ
// （相手の端末にしか無い worktree など）、手元にある一番近い祖先を使う。claude --resume は
// 別のディレクトリからでも元の jsonl を開いて追記するので、jsonl は動かさない。
// 祖先がホームそのものか、ホームより上（/home や /）になるなら、ホームで開く。
func ResumeDir(cwd, home string) string {
	home = filepath.Clean(home)
	for d := filepath.Clean(cwd); cwd != ""; d = filepath.Dir(d) {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			if d != filepath.Clean(cwd) && strings.HasPrefix(home+"/", d+"/") {
				return home
			}
			return d
		}
		if d == filepath.Dir(d) {
			break
		}
	}
	return home
}

// Resume は dir に移って対象エージェント（claude / agy）を exec する。ccreel のプロセスは起動先に置き換わる。
func Resume(bin string, args []string, dir string, env []string) error {
	path, err := exec.LookPath(bin)
	if err != nil {
		return err
	}
	if err := os.Chdir(dir); err != nil {
		return err
	}
	// fzf が描いたものが端末に残っていると、claude の信頼の確認のように画面を消さずに描く表示が重なって崩れる。
	// 起動先に渡す前に画面を消す
	if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
		tty.WriteString("\x1b[H\x1b[2J\x1b[3J")
		tty.Close()
	}
	argv := append([]string{filepath.Base(bin)}, args...)
	return syscall.Exec(path, argv, env)
}

// OpenWindow は tmux の新しいウィンドウで対象エージェントを起動する。いまのペインは動かさない。
// 新しいウィンドウは tmux サーバーの環境で始まるので、起動先に要る変数は setEnv で明示して渡す。
func OpenWindow(bin string, args []string, dir string, setEnv []string) error {
	path, err := exec.LookPath(bin)
	if err != nil {
		return err
	}
	tmuxArgs := []string{"new-window", "-d", "-c", dir}
	for _, kv := range setEnv {
		tmuxArgs = append(tmuxArgs, "-e", kv)
	}
	tmuxArgs = append(tmuxArgs, path)
	tmuxArgs = append(tmuxArgs, args...)
	if out, err := exec.Command("tmux", tmuxArgs...).CombinedOutput(); err != nil {
		return fmt.Errorf("tmux new-window: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
