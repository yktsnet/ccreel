package hubsync

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	idA   = "aaaaaaaa-0000-4000-8000-000000000001"
	idOld = "aaaaaaaa-0000-4000-8000-000000000002"
)

type machine struct {
	opt Options
}

func newMachine(t *testing.T, base, home string, hub Hub) machine {
	t.Helper()
	return machine{Options{
		ConfigDir: filepath.Join(base, "cfg", ".claude"),
		Home:      home,
		Mirror:    filepath.Join(base, "mirror"),
		Hub:       hub,
		PullDays:  30,
		KeepDays:  40,
	}}
}

func (m machine) write(t *testing.T, rel, body string, mtime time.Time) string {
	t.Helper()
	p := filepath.Join(m.opt.ConfigDir, "projects", rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func setup(t *testing.T) (linux, mac machine, hubRoot string) {
	t.Helper()
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync not found")
	}
	tmp := t.TempDir()
	hubRoot = filepath.Join(tmp, "hub")
	hub := Hub{Root: hubRoot}
	linux = newMachine(t, filepath.Join(tmp, "linux"), "/home/alice", hub)
	mac = newMachine(t, filepath.Join(tmp, "mac"), "/Users/alice", hub)
	return
}

// Guarantee: Push sends the session body jsonl to the hub.
// Guarantee: Push does not send the <uuid>/ attachments or memory/.
// Guarantee: On the hub, Push replaces the home in the project name and in "cwd" with ~.
// Guarantee: Pushing a pulled session again changes neither its contents nor its modification time on the hub.
// Guarantee: Pull turns a session sent by another device back into the local form (its own home) and writes it into the config dir.
// Guarantee: Pull keeps the original modification time of the sessions it writes.
// Guarantee: When the hub has nothing newer than the local copy, Pull takes nothing from the hub.
func TestPushThenPullAcrossMachines(t *testing.T) {
	linux, mac, hubRoot := setup(t)
	now := time.Now().Add(-time.Hour).Truncate(time.Second)

	mac.write(t, "-Users-alice-src-demo/"+idA+".jsonl", `{"cwd":"/Users/alice/src/demo"}`+"\n", now)
	mac.write(t, "-Users-alice-src-demo/"+idA+"/subagents/agent-1.jsonl", `{"cwd":"/Users/alice/src/demo"}`+"\n", now)
	// Nothing but the session's main file (attachments, memory/) is carried
	mac.write(t, "-Users-alice-src-demo/memory/note.md", "x", now)

	if _, err := Push(mac.opt); err != nil {
		t.Fatal(err)
	}
	onHub := filepath.Join(hubRoot, ".claude", "projects", "~-src-demo", idA+".jsonl")
	if got := read(t, onHub); got != `{"cwd":"~/src/demo"}`+"\n" {
		t.Errorf("hub content = %q", got)
	}
	for _, name := range []string{"memory", idA} {
		if exists(filepath.Join(hubRoot, ".claude", "projects", "~-src-demo", name)) {
			t.Errorf("%s/ was pushed", name)
		}
	}

	st, err := Pull(linux.opt)
	if err != nil {
		t.Fatal(err)
	}
	if st.Materialize != 1 {
		t.Errorf("materialized %d files, want 1", st.Materialize)
	}
	local := filepath.Join(linux.opt.ConfigDir, "projects", "-home-alice-src-demo", idA+".jsonl")
	if got := read(t, local); got != `{"cwd":"/home/alice/src/demo"}`+"\n" {
		t.Errorf("local content = %q", got)
	}
	if fi, _ := os.Stat(local); !fi.ModTime().Equal(now) {
		t.Errorf("mtime = %v, want %v (kept from the source)", fi.ModTime(), now)
	}

	// With no changes, nothing is fetched from the hub
	if st, err := Pull(linux.opt); err != nil || st.Fetched != 0 {
		t.Errorf("second pull: %+v, %v", st, err)
	}

	// Pushing back what was pulled changes neither the hub's content nor mtimes
	before, _ := os.Stat(onHub)
	if _, err := Push(linux.opt); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(onHub)
	if got := read(t, onHub); got != `{"cwd":"~/src/demo"}`+"\n" || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("re-push changed the hub: %q %v → %v", got, before.ModTime(), after.ModTime())
	}
}

// Guarantee: Push and Pull carry the sessions of a Pi data directory between devices, turning the home in the project name and in "cwd" into the local one.
// Guarantee: Push does not send the sessions of Pi subagents.
func TestPiSessionsAcrossMachines(t *testing.T) {
	linux, mac, hubRoot := setup(t)
	now := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, m := range []*machine{&linux, &mac} {
		m.opt.ConfigDir = filepath.Join(filepath.Dir(m.opt.ConfigDir), "agent")
		if err := os.MkdirAll(filepath.Join(m.opt.ConfigDir, "sessions"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	name := "2026-03-01T10-00-00-000Z_" + idA + ".jsonl"
	put := func(rel string) {
		p := filepath.Join(mac.opt.ConfigDir, "sessions", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{"type":"session","cwd":"/Users/alice/src/my demo"}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, now, now); err != nil {
			t.Fatal(err)
		}
	}
	put("--Users-alice-src-my demo--/" + name)
	put("--Users-alice-src-my demo--/" + idA + "/" + name)

	if _, err := Push(mac.opt); err != nil {
		t.Fatal(err)
	}
	onHub := filepath.Join(hubRoot, "agent", "sessions", "--~-src-my demo--")
	if got := read(t, filepath.Join(onHub, name)); got != `{"type":"session","cwd":"~/src/my demo"}`+"\n" {
		t.Errorf("hub content = %q", got)
	}
	if exists(filepath.Join(onHub, idA)) {
		t.Error("the subagent session was pushed")
	}
	if _, err := Pull(linux.opt); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(linux.opt.ConfigDir, "sessions", "--home-alice-src-my demo--", name)
	if got := read(t, local); got != `{"type":"session","cwd":"/home/alice/src/my demo"}`+"\n" {
		t.Errorf("local content = %q", got)
	}
}

// Guarantee: Pull does not overwrite a session whose local copy is newer.
// Guarantee: Lines appended to a session locally reach the other device through Pull after a Push.
func TestNewerSideWins(t *testing.T) {
	linux, mac, _ := setup(t)
	t0 := time.Now().Add(-2 * time.Hour).Truncate(time.Second)

	mac.write(t, "-Users-alice-src-demo/"+idA+".jsonl", `{"cwd":"/Users/alice/src/demo","n":1}`+"\n", t0)
	if _, err := Push(mac.opt); err != nil {
		t.Fatal(err)
	}
	if _, err := Pull(linux.opt); err != nil {
		t.Fatal(err)
	}
	// resumed and appended on linux
	local := linux.write(t, "-home-alice-src-demo/"+idA+".jsonl",
		`{"cwd":"/home/alice/src/demo","n":1}`+"\n"+`{"cwd":"/home/alice/src/demo","n":2}`+"\n", t0.Add(time.Hour))
	// A pull on the older side does not overwrite the newer local one
	if _, err := Pull(linux.opt); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, local), `"n":2`) {
		t.Fatal("pull overwrote a newer local session")
	}
	if _, err := Push(linux.opt); err != nil {
		t.Fatal(err)
	}
	st, err := Pull(mac.opt)
	if err != nil {
		t.Fatal(err)
	}
	if st.Fetched != 1 {
		t.Errorf("fetched %d, want 1 (the session appended on linux)", st.Fetched)
	}
	got := read(t, filepath.Join(mac.opt.ConfigDir, "projects", "-Users-alice-src-demo", idA+".jsonl"))
	if got != `{"cwd":"/Users/alice/src/demo","n":1}`+"\n"+`{"cwd":"/Users/alice/src/demo","n":2}`+"\n" {
		t.Errorf("mac did not get the newer session: %q", got)
	}
}

// Guarantee: Push does not send a local session whose last update is older than KeepDays.
// Guarantee: Pull takes only sessions updated on the hub within PullDays (default 30 days).
// Guarantee: Push deletes sessions on the hub whose last update is older than KeepDays (default 40 days).
// Guarantee: Push also deletes sessions older than KeepDays from the mirror (the local copy kept in the same shape as the hub).
func TestPullWindowAndPrune(t *testing.T) {
	linux, mac, hubRoot := setup(t)
	now := time.Now().Truncate(time.Second)
	hubDir := filepath.Join(hubRoot, ".claude", "projects", "~-src-demo")

	mac.write(t, "-Users-alice-src-demo/"+idA+".jsonl", `{}`+"\n", now.Add(-35*24*time.Hour))
	// Local ones past 40 days are not sent (they would be deleted on the hub and resent every day)
	mac.write(t, "-Users-alice-src-demo/"+idOld+".jsonl", `{}`+"\n", now.Add(-45*24*time.Hour))
	// Ones past 40 days on the hub are deleted
	stale := filepath.Join(hubRoot, ".claude", "projects", "~-src-other", idOld+".jsonl")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-45 * 24 * time.Hour)
	os.Chtimes(stale, old, old)
	// Ones past 40 days in mirror are deleted too
	staleMirror := filepath.Join(mac.opt.Mirror, "projects", "~-src-other", idOld+".jsonl")
	if err := os.MkdirAll(filepath.Dir(staleMirror), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staleMirror, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(staleMirror, old, old)

	st, err := Push(mac.opt)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Pruned {
		t.Error("first push did not prune")
	}
	if st.Staged != 1 {
		t.Errorf("staged %d files, want 1 (the 45-day-old one is skipped)", st.Staged)
	}
	if !exists(filepath.Join(hubDir, idA+".jsonl")) {
		t.Error("35-day-old session is missing from the hub")
	}
	if exists(filepath.Join(hubDir, idOld+".jsonl")) {
		t.Error("45-day-old local session was pushed")
	}
	if exists(stale) || exists(filepath.Dir(stale)) {
		t.Error("45-day-old session on the hub was not pruned")
	}
	if exists(staleMirror) {
		t.Error("45-day-old session in the mirror was not pruned")
	}

	// Ones older than 30 days are not pulled
	if _, err := Pull(linux.opt); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(linux.opt.ConfigDir, "projects", "-home-alice-src-demo", idA+".jsonl")) {
		t.Error("35-day-old session was pulled")
	}
}

// Guarantee: When no session has changed and the previous send has completed, Push does not connect to the hub.
// Guarantee: Push resends changes it could not send on the next Push, even if nothing has changed since.
// Guarantee: Push runs the deletion of old sessions only once a day.
// Guarantee: Push with Force set sends even when nothing has changed.
func TestPushOnlyWhenChanged(t *testing.T) {
	_, mac, _ := setup(t)
	now := time.Now().Add(-time.Hour).Truncate(time.Second)
	p := mac.write(t, "-Users-alice-src-demo/"+idA+".jsonl", `{"n":1}`+"\n", now)

	st, err := Push(mac.opt)
	if err != nil || !st.Sent || !st.Pruned {
		t.Fatalf("first push: %+v, %v", st, err)
	}

	// With no changes the hub is not contacted. Contacting it would fail on the unreachable destination
	good := mac.opt.Hub
	mac.opt.Hub = Hub{Host: "ccreel-test.invalid", Root: "hub"}
	if st, err := Push(mac.opt); err != nil || st.Sent {
		t.Fatalf("unchanged push: %+v, %v", st, err)
	}

	// A change that could not be sent is resent next time even with no new changes
	os.WriteFile(p, []byte(`{"n":1}`+"\n"+`{"n":2}`+"\n"), 0o644)
	os.Chtimes(p, now.Add(time.Minute), now.Add(time.Minute))
	if _, err := Push(mac.opt); err == nil {
		t.Fatal("push to an unreachable hub succeeded")
	}
	mac.opt.Hub = good
	st, err = Push(mac.opt)
	if err != nil || st.Staged != 0 || !st.Sent {
		t.Fatalf("retry push: %+v, %v", st, err)
	}
	// Old ones are deleted once a day
	if st.Pruned {
		t.Error("pruned twice within a day")
	}

	mac.opt.Force = true
	if st, err := Push(mac.opt); err != nil || !st.Sent {
		t.Errorf("forced push: %+v, %v", st, err)
	}
}

// Guarantee: While another Push or Pull is using the same mirror, Push and Pull return ErrBusy without waiting.
func TestLockedMirror(t *testing.T) {
	linux, _, _ := setup(t)
	unlock, err := lock(linux.opt.Mirror)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := Push(linux.opt); err != ErrBusy {
		t.Errorf("Push = %v, want ErrBusy", err)
	}
	if _, err := Pull(linux.opt); err != ErrBusy {
		t.Errorf("Pull = %v, want ErrBusy", err)
	}
}

// Guarantee: ParseHub reads a spec as host:path (an ssh destination) if there is a : before the first /.
// Guarantee: ParseHub reads a spec as a local directory if there is no : before the first /.
// Guarantee: ParseHub rejects an empty spec with an error.
func TestParseHub(t *testing.T) {
	cases := []struct{ spec, host, root string }{
		{"vps:ccreel", "vps", "ccreel"},
		{"vps:/srv/hub", "vps", "/srv/hub"},
		{"vps:", "vps", "."},
		{"/srv/hub", "", "/srv/hub"},
		{"./a:b", "", "./a:b"},
	}
	for _, c := range cases {
		h, err := ParseHub(c.spec)
		if err != nil || h.Host != c.host || h.Root != c.root {
			t.Errorf("ParseHub(%q) = %+v, %v", c.spec, h, err)
		}
	}
	if _, err := ParseHub(""); err == nil {
		t.Error("empty hub accepted")
	}
}

// Guarantee: Push and Pull connect to a hub at an ssh destination without using the multiplexing in ~/.ssh/config.
// Guarantee: Push and Pull time out a stalled connection or transfer.
func TestRemoteHubDoesNotWaitForever(t *testing.T) {
	sh := strings.Join(sshOpts, " ")
	for _, want := range []string{"ControlPath=none", "ServerAliveInterval=", "ConnectTimeout="} {
		if !strings.Contains(sh, want) {
			t.Errorf("sshOpts = %q, missing %s", sh, want)
		}
	}
	args := strings.Join(rsyncArgs(Hub{Host: "vps", Root: "hub"}), " ")
	if !strings.Contains(args, "--timeout=") || !strings.Contains(args, "ssh "+sh) {
		t.Errorf("rsyncArgs = %q", args)
	}
}

func TestIsSessionFile(t *testing.T) {
	for rel, want := range map[string]bool{
		"~-src/" + idA + ".jsonl":             true,
		"~-src/memory.jsonl":                  false,
		idA + ".jsonl":                        false,
		"~-src/" + idA + "/subagents/x.jsonl": false,
	} {
		if got := isSessionFile(rel); got != want {
			t.Errorf("isSessionFile(%q) = %v", rel, got)
		}
	}
}
