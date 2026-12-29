package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListFoldersSkipsWindowsSystemFolders(t *testing.T) {
	ws := t.TempDir()
	for _, name := range []string{
		"$RECYCLE.BIN", "System Volume Information", "RECYCLER",
		"my-repo", ".hidden",
	} {
		if err := os.Mkdir(filepath.Join(ws, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	folders, _, err := listFolders(ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 1 || folders[0] != "my-repo" {
		t.Fatalf("folders = %v, want [my-repo]", folders)
	}
}
