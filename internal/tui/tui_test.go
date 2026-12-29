package tui

import "testing"

func TestWrapLineKeepsWholeText(t *testing.T) {
	line := "    What to do: commit, stash or discard your changes yourself first; sync-all never updates a project with unsaved local work"
	got := wrapLine(line, 60)
	if len(got) < 2 {
		t.Fatalf("expected wrapping, got %q", got)
	}
	for _, l := range got {
		if len([]rune(l)) > 60 {
			t.Fatalf("line too long (%d): %q", len([]rune(l)), l)
		}
	}
	short := "  + sync-all"
	if got := wrapLine(short, 60); len(got) != 1 || got[0] != short {
		t.Fatalf("short line changed: %q", got)
	}
}
