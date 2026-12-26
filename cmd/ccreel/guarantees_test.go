package main

import (
	"os/exec"
	"testing"
)

func TestGuaranteeListIsUpToDate(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not found")
	}
	if b, err := exec.Command("python3", "../../.claude/scripts/guarantees.py", "list", "--check").CombinedOutput(); err != nil {
		t.Errorf("list --check: %v\n%s", err, b)
	}
}
