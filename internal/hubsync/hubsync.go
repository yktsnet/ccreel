// Package hubsync carries sessions between the local config dir and the hub.
//
// Between local and hub it keeps one copy in the hub's form (home replaced with ~ by pathmap): the mirror.
//
// Only the session's main jsonl is carried.
//
//	push: config dir → mirror (converts and writes only what is newer locally) → rsync → hub
//	pull: hub → rsync (only the last PullDays days) → mirror → config dir (converts back only what is newer in mirror)
//
// Written files get the original mtime back. What pull brought has the same mtime and content as mirror at push time,
// so rsync sees no difference and nothing is sent back.
package hubsync

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/yktsnet/ccreel/internal/pathmap"
	"github.com/yktsnet/ccreel/internal/session"
)

type Options struct {
	ConfigDir string // local config dir (~/.claude etc.)
	Home      string // local home. Used to convert to and from the hub form
	Mirror    string // location of the copy in the hub's form. Separate per config dir
	Hub       Hub
	PullDays  int  // range pull carries. Matches Claude Code's retention period
	KeepDays  int  // how long hub and mirror keep sessions. Longer than PullDays
	Force     bool // send to the hub even with no changes (e.g. after rebuilding the hub)
}

// Stats is the counts carried, for display.
type Stats struct {
	Staged      int  // number push wrote to mirror
	Sent        bool // whether push connected to the hub
	Pruned      bool // whether push deleted old ones
	Fetched     int  // number pull fetched from the hub
	Materialize int  // number pull wrote to the config dir
}

// ErrBusy means another push or pull is using the same mirror. Returned when a timer run and a manual run overlap.
var ErrBusy = errors.New("another push or pull is running")

const (
	// Marks that push failed before finishing the send to the hub. The next push resends even with no changes
	pendingMark = ".push-pending"
	// Time old ones were last deleted. Deleting once a day is enough
	pruneMark  = ".last-prune"
	pruneEvery = 24 * time.Hour
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var piTimeRe = regexp.MustCompile(`^[0-9TZ-]+$`)

// isSessionFile checks for the "<project>/<uuid>.jsonl" form, or "<project>/<time>_<uuid>.jsonl" of Pi.
// Non-sessions such as memory/ are not carried.
func isSessionFile(rel string) bool {
	dir, file := filepath.Split(rel)
	if t, id, ok := strings.Cut(file, "_"); ok && piTimeRe.MatchString(t) {
		file = id
	}
	return dir != "" && !strings.Contains(strings.TrimSuffix(dir, "/"), "/") &&
		strings.HasSuffix(file, ".jsonl") && uuidRe.MatchString(strings.TrimSuffix(file, ".jsonl"))
}

func (o Options) configName() string { return filepath.Base(filepath.Clean(o.ConfigDir)) }

// projects is the directory that holds one directory per project. The hub and the mirror use the same name.
func (o Options) projects() string {
	if session.IsPiDir(o.ConfigDir) {
		return "sessions"
	}
	return "projects"
}

func (o Options) mirrorProjects() string { return filepath.Join(o.Mirror, o.projects()) }

func (o Options) localProjects() string { return filepath.Join(o.ConfigDir, o.projects()) }

func (o Options) hubProjects() string { return o.configName() + "/" + o.projects() + "/" }

func (o Options) projectToHub(m pathmap.Mapper, name string) string {
	if session.IsPiDir(o.ConfigDir) {
		return m.PiProjectToHub(name)
	}
	return m.ProjectToHub(name)
}

func (o Options) projectFromHub(m pathmap.Mapper, name string) string {
	if session.IsPiDir(o.ConfigDir) {
		return m.PiProjectFromHub(name)
	}
	return m.ProjectFromHub(name)
}

// Push copies local sessions to mirror, sends them to the hub, and deletes old ones from hub and mirror.
// The first run sends all local sessions (backfill).
// Meant to run every minute on a timer: with no changes and the last send done, it exits without connecting to the hub.
func Push(o Options) (Stats, error) {
	var st Stats
	unlock, err := lock(o.Mirror)
	if err != nil {
		return st, err
	}
	defer unlock()

	m := pathmap.New(o.Home)
	n, err := stage(o, m)
	st.Staged = n
	if err != nil {
		return st, err
	}
	pending := filepath.Join(o.Mirror, pendingMark)
	if n == 0 && !o.Force && !exists(pending) {
		return st, nil
	}
	if err := os.WriteFile(pending, nil, 0o644); err != nil {
		return st, err
	}
	dest, err := o.Hub.destArgs(o.hubProjects())
	if err != nil {
		return st, err
	}
	args := append(append(rsyncArgs(o.Hub), dest...), o.mirrorProjects()+"/", o.Hub.rsyncPath(o.hubProjects()))
	if err := runRsync(args, nil); err != nil {
		return st, err
	}
	st.Sent = true
	if err := os.Remove(pending); err != nil {
		return st, err
	}

	mark := filepath.Join(o.Mirror, pruneMark)
	if fi, err := os.Stat(mark); err == nil && time.Since(fi.ModTime()) < pruneEvery {
		return st, nil
	}
	if err := o.Hub.prune(o.hubProjects(), o.KeepDays); err != nil {
		return st, err
	}
	if err := pruneLocal(o.mirrorProjects(), o.KeepDays); err != nil {
		return st, err
	}
	st.Pruned = true
	return st, os.WriteFile(mark, nil, 0o644)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// lock lets only one push or pull use the mirror. Returns ErrBusy without waiting,
// so a picker opened during the first push, which takes minutes, is not kept waiting.
func lock(mirror string) (func(), error) {
	if err := os.MkdirAll(mirror, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(mirror, ".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

// Pull fetches the last PullDays days from the hub into mirror and restores them into the local config dir.
func Pull(o Options) (Stats, error) {
	var st Stats
	unlock, err := lock(o.Mirror)
	if err != nil {
		return st, err
	}
	defer unlock()
	remote, err := o.Hub.listRecent(o.hubProjects(), o.PullDays)
	if err != nil || len(remote) == 0 {
		return st, err
	}
	if err := os.MkdirAll(o.mirrorProjects(), 0o755); err != nil {
		return st, err
	}
	// Pass rsync only what is newer on the hub. For a session in progress locally the copy is newer, and rsync --update would just skip it.
	// With nothing to fetch, rsync is not started
	var fetch, all []string
	for _, f := range remote {
		all = append(all, f.Path)
		mi, err := os.Stat(filepath.Join(o.mirrorProjects(), f.Path))
		if err != nil || mi.ModTime().Unix() < f.MTime {
			fetch = append(fetch, f.Path)
		}
	}
	if len(fetch) > 0 {
		args := append(rsyncArgs(o.Hub), "--files-from=-", o.Hub.rsyncPath(o.hubProjects()), o.mirrorProjects()+"/")
		if err := runRsync(args, strings.NewReader(strings.Join(fetch, "\n")+"\n")); err != nil {
			return st, err
		}
	}
	st.Fetched = len(fetch)
	m := pathmap.New(o.Home)
	for _, rel := range all {
		n, err := materialize(o, m, rel)
		st.Materialize += n
		if err != nil {
			return st, err
		}
	}
	return st, nil
}

// stage converts sessions newer locally to the hub form and writes them to mirror.
// Attachments (subagents, tool-results, workflows under <uuid>/) are not carried. resume needs only the main jsonl,
// and attachments take about as much space as the main files.
func stage(o Options, m pathmap.Mapper) (int, error) {
	root := o.localProjects()
	n := 0
	// Carrying ones old enough to be pruned from hub and mirror would mean deleting and resending them every day
	cutoff := time.Now().Add(-time.Duration(o.KeepDays) * 24 * time.Hour)
	projects, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	for _, p := range projects {
		if !p.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, p.Name()))
		if err != nil {
			return n, err
		}
		hubProject := o.projectToHub(m, p.Name())
		for _, e := range entries {
			if !e.Type().IsRegular() || !isSessionFile(p.Name()+"/"+e.Name()) {
				continue
			}
			if fi, err := e.Info(); err != nil || fi.ModTime().Before(cutoff) {
				continue
			}
			src := filepath.Join(root, p.Name(), e.Name())
			dst := filepath.Join(o.mirrorProjects(), hubProject, e.Name())
			c, err := copyTree(src, dst, m.ContentToHub)
			n += c
			if err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// materialize converts one session in mirror back to the local form and writes it to the config dir.
func materialize(o Options, m pathmap.Mapper, rel string) (int, error) {
	hubProject, rest, _ := strings.Cut(rel, "/")
	src := filepath.Join(o.mirrorProjects(), hubProject, rest)
	dst := filepath.Join(o.localProjects(), o.projectFromHub(m, hubProject), rest)
	return copyTree(src, dst, m.ContentFromHub)
}

// copyTree copies src to dst. Files where dst is newer or has the same mtime are skipped.
// .jsonl goes through conv; others are copied as is. Written files get src's mtime.
func copyTree(src, dst string, conv func([]byte) []byte) (int, error) {
	n := 0
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		si, err := d.Info()
		if err != nil {
			return err
		}
		if ti, err := os.Stat(target); err == nil && !si.ModTime().After(ti.ModTime()) {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".jsonl") {
			b = conv(b)
		}
		if err := writeAtomic(target, b, si.ModTime()); err != nil {
			return err
		}
		n++
		return nil
	})
	return n, err
}

// Rename from a temp file so a session Claude Code has open is never seen half-written.
func writeAtomic(path string, b []byte, mtime time.Time) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ccreel-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chtimes(tmp.Name(), mtime, mtime); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// pruneLocal deletes from mirror by the same rule as Hub.prune.
func pruneLocal(projects string, days int) error {
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	dirs, err := os.ReadDir(projects)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, p := range dirs {
		if !p.IsDir() {
			continue
		}
		dir := filepath.Join(projects, p.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !isSessionFile(p.Name() + "/" + e.Name()) {
				continue
			}
			fi, err := e.Info()
			if err != nil || fi.ModTime().After(cutoff) {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if err := os.Remove(path); err != nil {
				return err
			}
		}
		// removed only once empty
		os.Remove(dir)
	}
	return nil
}
