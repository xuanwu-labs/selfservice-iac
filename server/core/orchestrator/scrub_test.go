package orchestrator

import (
	"strings"
	"testing"
)

func TestScrubPaths(t *testing.T) {
	in := "running D:" + "\\" + "develop tools" + "\\" + "terramate" + "\\" + "terraform.exe apply (in /application/ecs-dev): worktree E:" + "\\" + "Iac" + "\\" + "tmp" + "\\" + "plan.tfplan"
	out := scrubPaths(in)
	if !strings.Contains(out, "terraform.exe") || !strings.Contains(out, "plan.tfplan") {
		t.Fatalf("basenames must survive, got: %s", out)
	}
	if strings.Contains(out, "E:"+chr(92)) || strings.Contains(out, "D:"+chr(92)) || strings.Contains(out, chr(92)+"Iac") || strings.Contains(out, "terramate"+chr(92)) {
		t.Fatalf("absolute path fragments must be scrubbed, got: %s", out)
	}
}

func chr(b byte) string { return string(rune(b)) }
