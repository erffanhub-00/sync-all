package core

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/erffanhub-00/sync-all/internal/gitx"
)

// Hook detection is unit-tested with a fake git (config lookups fail
// quietly) because this VM quarantines real .git/hooks directories.
func TestCustomHookDetection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake git script is POSIX")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "git")
	os.WriteFile(fake, []byte("#!/bin/sh\nexit 1\n"), 0o755)
	scanner := &Scanner{Git: &gitx.Runner{Bin: fake}}

	repo := filepath.Join(dir, "repo")
	hooks := filepath.Join(repo, ".git", "hooks")
	os.MkdirAll(hooks, 0o755)
	f := &Facts{Name: "repo", Path: repo}

	// Only default samples: not custom.
	for _, name := range []string{"pre-commit.sample", "commit-msg.sample", "pre-push.sample"} {
		os.WriteFile(filepath.Join(hooks, name), []byte("sample"), 0o755)
	}
	if custom, detail := scanner.customHooks(context.Background(), f, filepath.Join(repo, ".git")); custom {
		t.Errorf("sample hooks flagged as custom: %s", detail)
	}
	// A real hook next to the samples: custom.
	os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("hook"), 0o755)
	custom, detail := scanner.customHooks(context.Background(), f, filepath.Join(repo, ".git"))
	if !custom || detail != "pre-commit" {
		t.Errorf("custom hook not detected: %v %q", custom, detail)
	}
}
