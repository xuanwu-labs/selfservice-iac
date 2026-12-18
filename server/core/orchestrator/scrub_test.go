package orchestrator

import (
	"strings"
	"testing"
)

func TestScrubPaths(t *testing.T) {
	in := "running D:" + "\\" + "develop tools" + "\\" + "terramate" + "\\" + "terraform.exe apply (in /application/ecs-dev): worktree E:" + "\\" + "Iac" + "\\" + "tmp" + "\\" + "plan.tfplan"
	out := ScrubPaths(in)
	if !strings.Contains(out, "terraform.exe") || !strings.Contains(out, "plan.tfplan") {
		t.Fatalf("basenames must survive, got: %s", out)
	}
	if strings.Contains(out, "E:"+chr(92)) || strings.Contains(out, "D:"+chr(92)) || strings.Contains(out, chr(92)+"Iac") || strings.Contains(out, "terramate"+chr(92)) {
		t.Fatalf("absolute path fragments must be scrubbed, got: %s", out)
	}
	// W30 regression: git error text formats paths with a trailing colon
	// ("E:\repo: exec: ...") — the old basename guard returned those
	// unchanged (agent-found R3).
	in2 := "shared clone req-1 <- E:" + chr(92) + "repo: exec: " + chr(34) + "git" + chr(34) + ": not found"
	out2 := ScrubPaths(in2)
	if strings.Contains(out2, "E:"+chr(92)) {
		t.Fatalf("trailing-colon path must be scrubbed, got: %s", out2)
	}
}

func chr(b byte) string { return string(rune(b)) }
