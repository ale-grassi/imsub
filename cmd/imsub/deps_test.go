package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestProductionBinaryExcludesSandboxPackages(t *testing.T) {
	t.Parallel()

	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps . failed: %v\n%s", err, string(out))
	}
	for pkg := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if strings.Contains(pkg, "/internal/sandbox") || strings.HasSuffix(pkg, "/sandbox") {
			t.Errorf("production binary ./cmd/imsub unexpectedly imports sandbox package %q", pkg)
		}
	}
}
