package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yktsnet/ccreel/internal/session"
)

const piID = "eeeeeeee-1111-7222-8333-444444444444"

// The model is switched twice: once before the first prompt and once after the first answer
const piBody = `{"type":"session","version":3,"id":"` + piID + `","timestamp":"2026-03-01T10:00:00Z","cwd":"/work/demo"}
{"type":"model_change","id":"1","timestamp":"2026-03-01T10:00:00Z","provider":"p1","modelId":"model-default"}
{"type":"model_change","id":"2","timestamp":"2026-03-01T10:00:10Z","provider":"p2","modelId":"model-first"}
{"type":"message","id":"3","timestamp":"2026-03-01T10:01:00Z","message":{"role":"user","content":[{"type":"text","text":"Check the tunnel"}]}}
{"type":"session_info","id":"4","timestamp":"2026-03-01T10:01:01Z","name":"Wireguard setup"}
{"type":"message","id":"5","timestamp":"2026-03-01T10:01:10Z","message":{"role":"assistant","model":"model-first","content":[{"type":"thinking","thinking":"hm"},{"type":"toolCall","id":"c","name":"bash","arguments":{"command":"wg show"}}]}}
{"type":"message","id":"6","timestamp":"2026-03-01T10:01:20Z","message":{"role":"toolResult","toolName":"bash","content":[{"type":"text","text":"peer output"}]}}
{"type":"model_change","id":"7","timestamp":"2026-03-01T10:02:00Z","provider":"p1","modelId":"model-later"}
{"type":"message","id":"8","timestamp":"2026-03-01T10:03:00Z","message":{"role":"user","content":[{"type":"text","text":"<skill name=\"ship\" location=\"/s\">\nlong body\n</skill>\n\nnow"}]}}
{"type":"message","id":"9","timestamp":"2026-03-01T10:04:00Z","message":{"role":"assistant","model":"model-later","content":[{"type":"text","text":"Handshake confirmed."}]}}
`

func TestPiSessions(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "sessions", "--work-demo--", "2026-03-01T10-00-00-000Z_"+piID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(piBody), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CCREEL_CONFIG_DIRS", "")
	t.Setenv("CCREEL_HUB", "")
	t.Setenv("CCREEL_META_CACHE", "off")
	t.Setenv("CCREEL_PI", "")

	m, err := session.Scan(p)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != piID || m.Repo != "demo" || m.Prompts != 2 || m.Tag() != "pi:model-first" {
		t.Errorf("Scan = %+v", m)
	}
	bin, args, _ := resumeSpec(m, root, []string{"--verbose"})
	if bin != "pi" || !slices.Equal(args, []string{"--session", p, "--verbose"}) {
		t.Errorf("resumeSpec = (%q, %q)", bin, args)
	}

	for _, c := range []struct {
		run  func([]string, *bytes.Buffer) error
		args []string
		want []string
	}{
		{func(a []string, w *bytes.Buffer) error { return runList(a, w, w) }, nil, []string{"[pi:model-first] Wireguard setup"}},
		{func(a []string, w *bytes.Buffer) error { return runShow(a, w, w) }, []string{"eeeeeeee", "--tools"},
			[]string{"> /skill:ship now", "Handshake confirmed.", "[tool_use bash] wg show", "[tool_result bash] peer output"}},
		{func(a []string, w *bytes.Buffer) error { return runSearch(a, w, w) }, []string{"handshake"}, []string{"turn 2"}},
		{func(a []string, w *bytes.Buffer) error { return runFind(a, w, w) }, []string{"@demo", "wireguard"}, []string{"[pi:model-first]", "title:wireguard"}},
	} {
		var out bytes.Buffer
		if err := c.run(append(c.args, "--config-dir", root), &out); err != nil {
			t.Errorf("%v: %v", c.args, err)
		}
		for _, w := range c.want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("%v: output lacks %q:\n%s", c.args, w, out.String())
			}
		}
	}

	hub := t.TempDir()
	var out bytes.Buffer
	if err := runPush([]string{"--config-dir", root, "--hub", hub}, &out, &out); err == nil || !strings.Contains(err.Error(), "local-only") {
		t.Errorf("runPush = %v, want local-only error", err)
	}
}

// Guarantee: list, find and search leave out a session of another agent that is only the copy of a listed Pi session, and keep one continued after it.
func TestPiCopiesAreHidden(t *testing.T) {
	root, claude := t.TempDir(), t.TempDir()
	write := func(p, body string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	line := func(ts, text string) string {
		return `{"type":"user","cwd":"/work/demo","timestamp":"` + ts + `","message":{"role":"user","content":"` + text + `"}}` + "\n"
	}
	write(filepath.Join(root, "sessions", "--work-demo--", "x_"+piID+".jsonl"), piBody)
	write(filepath.Join(claude, "projects", "-work-demo", "aaaaaaaa-1.jsonl"),
		line("2026-03-01T10:01:00Z", "Check the tunnel plus context")+line("2026-03-01T10:03:00Z", "now"))
	write(filepath.Join(claude, "projects", "-work-demo", "bbbbbbbb-1.jsonl"),
		line("2026-03-01T10:01:00Z", "Check the tunnel plus context")+line("2026-03-02T10:00:00Z", "continued"))
	t.Setenv("CCREEL_CONFIG_DIRS", claude)
	t.Setenv("CCREEL_HUB", "")
	t.Setenv("CCREEL_META_CACHE", "off")
	for name, run := range map[string]func(*bytes.Buffer) error{
		"list":   func(w *bytes.Buffer) error { return runList([]string{"--config-dir", root}, w, w) },
		"find":   func(w *bytes.Buffer) error { return runFind([]string{"tunnel", "--config-dir", root}, w, w) },
		"search": func(w *bytes.Buffer) error { return runSearch([]string{"tunnel", "--config-dir", root}, w, w) },
	} {
		var out bytes.Buffer
		if err := run(&out); err != nil {
			t.Fatal(err)
		}
		if s := out.String(); strings.Contains(s, "aaaaaaaa") || !strings.Contains(s, "bbbbbbbb") || !strings.Contains(s, "eeeeeeee") {
			t.Errorf("%s:\n%s", name, s)
		}
	}
}
