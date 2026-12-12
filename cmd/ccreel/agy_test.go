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

func TestResumeSpecAgyAndClaude(t *testing.T) {
	t.Setenv("CCREEL_CLAUDE", "")
	t.Setenv("CCREEL_AGY", "")

	bin, args, _ := resumeSpec(session.Meta{ID: "11111111-aaaa", Agent: session.AgentAgy}, "/tmp/agy", []string{"--model", "x"})
	if bin != "agy" || !slices.Equal(args, []string{"--conversation", "11111111-aaaa", "--model", "x"}) {
		t.Errorf("agy resumeSpec = (%q, %q)", bin, args)
	}

	bin, args, _ = resumeSpec(session.Meta{ID: "22222222-bbbb"}, "/tmp/claude", []string{"--verbose"})
	if bin != "claude" || !slices.Equal(args, []string{"--resume", "22222222-bbbb", "--verbose"}) {
		t.Errorf("claude resumeSpec = (%q, %q)", bin, args)
	}
}

func TestPushPullRejectAgyDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "brain"), 0o755); err != nil {
		t.Fatal(err)
	}
	hub := t.TempDir()
	var out, errBuf bytes.Buffer
	if err := runPush([]string{"--config-dir", dir, "--hub", hub}, &out, &errBuf); err == nil || !strings.Contains(err.Error(), "local-only") {
		t.Errorf("runPush on agy dir = %v, want local-only error", err)
	}
	if err := runPull([]string{"--config-dir", dir, "--hub", hub}, &out, &errBuf); err == nil || !strings.Contains(err.Error(), "local-only") {
		t.Errorf("runPull on agy dir = %v, want local-only error", err)
	}
}
