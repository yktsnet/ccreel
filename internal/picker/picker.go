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

// Line は fzf に渡す1行で、列は「UUID・タイトル・@リポ #番号・いつ」。UUID は画面に出さず、選ばれた行から ID を取り出すのに使う。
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
	return fmt.Sprintf("%s\t%s\t%s%s%s\t%s%s%s", m.ID, title, dim, strings.Join(tags, " "), reset, dim, Ago(m.Updated, now), reset)
}

// Ago は一覧に出す更新の目安。24時間以内は経過時間（1分未満は *now、60分未満は分の *12m、それ以上は時間の *23h）、
// それより前は更新からの経過時間を24時間ごとに数えた日数（*1d〜*9d）、10日以上前は週（2w）で返す。
// 日を暦ではなく24時間で数えるのは、深夜0時をまたいで終えた作業を一続きに探せるようにするため。
// 分と時間は組み合わせない。並ぶ順の見当と、別のペインや端末でいま開いているかもしれないことが分かれば足りる。
// 単位を付けるのは、*1d と打ったときに *1h・*12m に当たらないようにするため。
// * を付けるのは24時間以内と9日までにし、*1d が *10d〜*19d に当たらないようにする
func Ago(t, now time.Time) string {
	d := max(now.Sub(t), 0)
	days := int(d / (24 * time.Hour))
	switch {
	case d < time.Minute:
		return "*now"
	case d < time.Hour:
		return fmt.Sprintf("*%dm", int(d/time.Minute))
	case days == 0:
		return fmt.Sprintf("*%dh", int(d/time.Hour))
	case days < 10:
		return fmt.Sprintf("*%dd", days)
	}
	return fmt.Sprintf("%dw", days/7)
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
		// --no-sort で、絞り込んでも渡した順（新しい順か find の順位）を保つ
		"--delimiter", "\t", "--with-nth", "2..", "--no-sort", "--ansi", "--tabstop", "2", "--multi",
		// 全画面で開く。--height の表示は閉じたあとも描いたものが残り、resume した claude の画面と重なる
		"--layout", "reverse", "--no-height",
		// 幅が足りない端末では、タイトルを切らないようにプレビューを下へ回す。fzf の <N は端末ではなくプレビュー欄の幅で比べる
		"--preview", preview, "--preview-window", "right,55%,wrap,<60(down,45%,wrap)",
		"--bind", "ctrl-/:toggle-preview",
		"--header", "enter: resume · tab: select several (tmux windows) · ctrl-/: preview · narrow with @repo #issue *3h *1d …",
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
