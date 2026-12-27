// Package picker lets the user choose from a list with fzf and resumes the chosen session.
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

// Line is one line passed to fzf, with columns "UUID, title, @repo #number, when". The UUID is hidden and used to get the ID from the chosen line.
// The title comes first so it is visible even in a narrow pane; repo and time follow, dimmed.
// Typing @repo or #number in fzf matches only that column's term, without mixing with the same words in titles
func Line(m session.Meta, now time.Time) string {
	title := m.Title
	if title == "" {
		title = m.FirstPrompt
	}
	title = strings.Join(strings.Fields(title), " ")
	var tags []string
	if tag := m.Tag(); tag != "" {
		tags = append(tags, "["+tag+"]")
	}
	if m.Repo != "" {
		tags = append(tags, "@"+m.Repo)
	}
	if m.Issue != "" {
		tags = append(tags, "#"+m.Issue)
	}
	return fmt.Sprintf("%s\t%s\t%s%s%s\t%s%s%s", m.ID, title, dim, strings.Join(tags, " "), reset, dim, Ago(m.Updated, now), reset)
}

// Color per agent, so the kinds can be told apart without reading
var markColor = map[string]string{"claude": "\x1b[33m", session.AgentAgy: "\x1b[34m", session.AgentPi: "\x1b[35m"}

// mark is the agent name put at the head of the title when the list mixes agents.
func mark(m session.Meta) string {
	name := m.Agent
	if name == "" {
		name = "claude"
	}
	return fmt.Sprintf("%s%-6s%s ", markColor[name], name, reset)
}

func mixed(metas []session.Meta) bool {
	for _, m := range metas {
		if m.Agent != metas[0].Agent {
			return true
		}
	}
	return false
}

// Ago is the rough update time shown in the list. Within 24 hours, elapsed time (*now under 1 minute, minutes *12m under 60 minutes, else hours *23h);
// before that, days of elapsed time counted in 24-hour units (*1d to *9d); 10 days or older, weeks (2w).
// Days are 24 hours, not calendar days, so work finished across midnight can be searched as one stretch.
// Minutes and hours are not combined. A rough sense of order, and that it may be open in another pane or device, is enough.
// The unit keeps typing *1d from matching *1h or *12m.
// * is used only within 24 hours and up to 9 days, so *1d does not match *10d to *19d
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
	Self      string   // path of ccreel itself, called for the preview
	ConfigDir string   // passed to the preview ccreel
	Query     string   // initial fzf filter
	Extra     []string // fzf arguments added from CCREEL_FZF_OPTS
}

// ErrCancelled is when fzf was closed with Esc or the like.
var ErrCancelled = errors.New("cancelled")

// Pick opens fzf and returns the chosen sessions' UUIDs in the order chosen. Tab selects several.
func Pick(metas []session.Meta, o Options) ([]string, error) {
	if len(metas) == 0 {
		return nil, fmt.Errorf("no sessions in %s", o.ConfigDir)
	}
	var in bytes.Buffer
	now := time.Now()
	showMark := mixed(metas)
	for _, m := range metas {
		line := Line(m, now)
		if showMark {
			id, rest, _ := strings.Cut(line, "\t")
			line = id + "\t" + mark(m) + rest
		}
		in.WriteString(line)
		in.WriteByte('\n')
	}
	preview := fmt.Sprintf("%s preview {1} --config-dir %s", shellQuote(o.Self), shellQuote(o.ConfigDir))
	// The preview is Markdown, so color it with bat if present
	if bat, err := exec.LookPath("bat"); err == nil {
		preview += " | " + shellQuote(bat) + " --language md --style plain --color always --paging never --theme ansi"
	}
	args := []string{
		// --no-sort keeps the given order (newest first or find's ranking) even while filtering
		"--delimiter", "\t", "--with-nth", "2..", "--no-sort", "--ansi", "--tabstop", "2", "--multi",
		// Open full screen. With --height, what was drawn stays after closing and overlaps the resumed claude screen
		"--layout", "reverse", "--no-height",
		// On narrow terminals move the preview below so titles are not cut. fzf's <N compares the preview window width, not the terminal's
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
	// fzf returns 130 when closed without selecting, 1 when nothing matches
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

// ResumeDir decides the directory to enter on resume. If the recorded cwd is absent locally
// (e.g. a worktree only on the other device), use the nearest existing ancestor. claude --resume
// opens and appends to the original jsonl even from another directory, so the jsonl is not moved.
// If that ancestor is home itself or above it (/home or /), open in home.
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

// Resume moves to dir and execs the target agent (claude / agy / pi). The ccreel process is replaced by it.
func Resume(bin string, args []string, dir string, env []string) error {
	path, err := exec.LookPath(bin)
	if err != nil {
		return err
	}
	if err := os.Chdir(dir); err != nil {
		return err
	}
	// What fzf drew, left on the terminal, garbles displays drawn without clearing, such as claude's trust prompt.
	// Clear the screen before handing over
	if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
		tty.WriteString("\x1b[H\x1b[2J\x1b[3J")
		tty.Close()
	}
	argv := append([]string{filepath.Base(bin)}, args...)
	return syscall.Exec(path, argv, env)
}

// OpenWindow starts the target agent in a new tmux window, leaving the current pane alone.
// New windows start with the tmux server's environment, so pass variables the target needs explicitly via setEnv.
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
