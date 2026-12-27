package hubsync

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Hub is the rsync destination. "host:path" is over ssh; anything else is a local directory.
// Local directories are used by tests and when a network filesystem serves as the hub.
type Hub struct {
	Host string
	Root string
}

func ParseHub(spec string) (Hub, error) {
	if spec == "" {
		return Hub{}, fmt.Errorf("hub is not set (use --hub or CCREEL_HUB)")
	}
	// As rsync does, treat it as host:path if a : comes before the first /
	if i := strings.Index(spec, ":"); i > 0 && !strings.Contains(spec[:i], "/") {
		root := spec[i+1:]
		if root == "" {
			root = "."
		}
		return Hub{Host: spec[:i], Root: root}, nil
	}
	return Hub{Root: spec}, nil
}

func (h Hub) String() string {
	if h.Host == "" {
		return h.Root
	}
	return h.Host + ":" + h.Root
}

// rsyncPath is the form passed as an rsync argument.
func (h Hub) rsyncPath(rel string) string {
	p := strings.TrimRight(h.Root, "/") + "/" + rel
	if h.Host == "" {
		return p
	}
	return h.Host + ":" + p
}

// sh runs a POSIX sh script on the hub side. The same script runs for local and ssh hubs,
// so what passed the tests works as is on a real remote hub.
func (h Hub) sh(script string, stdin io.Reader) ([]byte, error) {
	var cmd *exec.Cmd
	if h.Host == "" {
		cmd = exec.Command("sh", "-c", script)
	} else {
		cmd = exec.Command("ssh", append(append([]string{}, sshOpts...), h.Host, script)...)
	}
	var stderr bytes.Buffer
	cmd.Stdin = stdin
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%s: %v: %s", h, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// quote wraps in sh single quotes.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (h Hub) dir(rel string) string {
	return quote(strings.TrimRight(h.Root, "/") + "/" + rel)
}

// destArgs are the args that let push's rsync create the destination directory. Over ssh, mkdir runs
// before starting the receiving rsync, to avoid an extra ssh connection just for mkdir.
func (h Hub) destArgs(rel string) ([]string, error) {
	if h.Host == "" {
		return nil, os.MkdirAll(strings.TrimRight(h.Root, "/")+"/"+rel, 0o755)
	}
	return []string{"--rsync-path", "mkdir -p " + h.dir(rel) + " && rsync"}, nil
}

// remoteFile is one session on the hub. Path is relative to projects.
type remoteFile struct {
	Path  string
	MTime int64 // Unix seconds
}

// listRecent returns sessions updated within days days, with their mtimes.
// pull rsyncs only those newer than the local mirror, so it normally takes a single ssh.
// The stat format differs between GNU and BSD, so if the GNU form fails, retry with the BSD form.
func (h Hub) listRecent(rel string, days int) ([]remoteFile, error) {
	find := fmt.Sprintf(`find . -mindepth 2 -maxdepth 2 -type f -name '*.jsonl' -mtime -%d`, days)
	script := fmt.Sprintf(`cd %s 2>/dev/null || exit 0
%s -exec stat -c '%%Y %%n' {} + 2>/dev/null || %s -exec stat -f '%%m %%N' {} +`, h.dir(rel), find, find)
	out, err := h.sh(script, nil)
	if err != nil {
		return nil, err
	}
	var list []remoteFile
	for _, line := range strings.Split(string(out), "\n") {
		var f remoteFile
		// Pi keeps spaces of the path in project names
		mtime, p, _ := strings.Cut(line, " ")
		var err error
		if f.MTime, err = strconv.ParseInt(mtime, 10, 64); err != nil {
			continue
		}
		f.Path = strings.TrimPrefix(p, "./")
		if isSessionFile(f.Path) {
			list = append(list, f)
		}
	}
	return list, nil
}

// prune deletes sessions last updated more than days days ago.
func (h Hub) prune(rel string, days int) error {
	script := fmt.Sprintf(`cd %s 2>/dev/null || exit 0
find . -mindepth 2 -maxdepth 2 -type f -name '*.jsonl' -mtime +%d -exec rm -f {} +
find . -mindepth 1 -maxdepth 1 -type d -empty -exec rmdir {} +`, h.dir(rel), days)
	_, err := h.sh(script, nil)
	return err
}

// sshOpts bypasses ~/.ssh/config multiplexing and drops unresponsive connections. ConnectTimeout applies only to new
// connections, so going through a stuck ControlMaster would leave pull hanging and pick unable to open fzf.
var sshOpts = []string{
	"-o", "ConnectTimeout=5", "-o", "BatchMode=yes", "-o", "ControlPath=none",
	"-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=3",
}

func rsyncArgs(h Hub) []string {
	args := []string{"-a", "--update"}
	if h.Host != "" {
		// --timeout cuts only a stalled transfer. A large first transfer is not cut however long it takes
		args = append(args, "--timeout=30", "-e", "ssh "+strings.Join(sshOpts, " "))
	}
	return args
}

func runRsync(args []string, stdin io.Reader) error {
	cmd := exec.Command("rsync", args...)
	var stderr bytes.Buffer
	cmd.Stdin = stdin
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("rsync: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
