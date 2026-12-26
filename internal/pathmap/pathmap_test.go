package pathmap

import "testing"

func TestEncodeDir(t *testing.T) {
	if got := EncodeDir("/home/alice/src/my_app/.claude/worktrees/fix"); got != "-home-alice-src-my-app--claude-worktrees-fix" {
		t.Errorf("EncodeDir = %q", got)
	}
}

// Guarantee: The leading home of a project name (-home-alice, -Users-alice) is replaced with ~, and the reverse conversion restores it.
// Guarantee: The project name of the home itself becomes ~.
// Guarantee: The project name of a different directory that merely starts with the home's name (-home-alice2-…) is not changed.
// Guarantee: The project name of a path outside the home is not changed.
// Guarantee: What was sent on macOS takes the form of the Linux home when restored on Linux.
func TestProjectRoundTrip(t *testing.T) {
	linux := New("/home/alice/")
	mac := New("/Users/alice")
	cases := []struct{ local, hub string }{
		{"-home-alice-src-demo", "~-src-demo"},
		{"-home-alice", "~"},
		{"-home-alice--claude-worktrees-x", "~--claude-worktrees-x"},
		// Outside home, or a different directory that merely starts with the home's name: unchanged
		{"-home-alice2-src", "-home-alice2-src"},
		{"-tmp-scratch", "-tmp-scratch"},
	}
	for _, c := range cases {
		if got := linux.ProjectToHub(c.local); got != c.hub {
			t.Errorf("ProjectToHub(%q) = %q, want %q", c.local, got, c.hub)
		}
		if got := linux.ProjectFromHub(c.hub); got != c.local {
			t.Errorf("ProjectFromHub(%q) = %q, want %q", c.hub, got, c.local)
		}
	}
	// Pushed on macOS, pulled on Linux
	if got := linux.ProjectFromHub(mac.ProjectToHub("-Users-alice-src-demo")); got != "-home-alice-src-demo" {
		t.Errorf("mac → linux = %q", got)
	}
}

// Guarantee: The leading home of "cwd" in the jsonl is replaced with ~, and the reverse conversion restores it.
// Guarantee: Paths in the jsonl outside "cwd" are not changed.
// Guarantee: The "cwd" of a different path that merely starts with the home's name is not changed.
// Guarantee: What was sent on macOS takes the form of the Linux home when restored on Linux.
// Guarantee: Sending restored content again produces the same bytes as the contents on the hub.
func TestContentRoundTrip(t *testing.T) {
	linux := New("/home/alice")
	mac := New("/Users/alice")
	src := `{"type":"user","cwd":"/Users/alice/src/demo","message":{"content":"see /Users/alice/src/demo/a.go"}}
{"type":"user","cwd":"/Users/alice"}
{"type":"user","cwd":"/Users/alice2/x"}
{"type":"user","cwd":"/opt/x"}
`
	hub := `{"type":"user","cwd":"~/src/demo","message":{"content":"see /Users/alice/src/demo/a.go"}}
{"type":"user","cwd":"~"}
{"type":"user","cwd":"/Users/alice2/x"}
{"type":"user","cwd":"/opt/x"}
`
	onLinux := `{"type":"user","cwd":"/home/alice/src/demo","message":{"content":"see /Users/alice/src/demo/a.go"}}
{"type":"user","cwd":"/home/alice"}
{"type":"user","cwd":"/Users/alice2/x"}
{"type":"user","cwd":"/opt/x"}
`
	if got := string(mac.ContentToHub([]byte(src))); got != hub {
		t.Errorf("ContentToHub:\n%s\nwant\n%s", got, hub)
	}
	if got := string(linux.ContentFromHub([]byte(hub))); got != onLinux {
		t.Errorf("ContentFromHub:\n%s\nwant\n%s", got, onLinux)
	}
	// Pushing back what was pulled returns the same bytes as on the hub
	if got := string(linux.ContentToHub([]byte(onLinux))); got != hub {
		t.Errorf("re-push differs from hub:\n%s", got)
	}
}
