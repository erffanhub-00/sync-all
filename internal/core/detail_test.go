package core

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/erffanhub-00/sync-all/internal/gitx"
)

// aheadRepo clones name and adds one unpushed commit.
func (f *fixture) aheadRepo(name string) (bare, dest string) {
	f.t.Helper()
	bare = f.makeBare(name)
	dest = f.cloneInto(bare, name, name)
	os.WriteFile(filepath.Join(dest, "file.txt"), []byte("mine\n"), 0o644)
	f.git(dest, "add", ".")
	f.git(dest, "commit", "-m", "mine")
	return bare, dest
}

func (f *fixture) scanOne(name string) *Entry {
	f.t.Helper()
	rep, err := f.scanner(ghRepo(name)).Scan(context.Background(), f.ws)
	if err != nil {
		f.t.Fatal(err)
	}
	return findEntry(f.t, rep, name)
}

func (f *fixture) setIdentity(dir string) {
	f.t.Helper()
	f.git(dir, "config", "user.name", "Test User")
	f.git(dir, "config", "user.email", "test@example.com")
}

func TestPushSuccessAndVerify(t *testing.T) {
	f := newFixture(t)
	bare, dest := f.aheadRepo("alpha")
	e := f.scanOne("alpha")
	if e.Status != StatusReadyPush || e.Facts.Ahead != 1 {
		t.Fatalf("want ready to push ahead 1, got %v ahead %d (%s)", e.Status, e.Facts.Ahead, e.Reason)
	}
	if len(e.Facts.Unpushed) != 1 || !strings.Contains(e.Facts.Unpushed[0], "mine") {
		t.Fatalf("unpushed list wrong: %v", e.Facts.Unpushed)
	}
	res := (&Engine{Git: gitx.New()}).Push(context.Background(), e)
	if !res.OK {
		t.Fatalf("push failed: %s", res.Detail)
	}
	local := f.git(dest, "rev-parse", "HEAD")
	remote := f.git(bare, "rev-parse", "main")
	if local != remote {
		t.Errorf("remote %s != local %s after push", remote, local)
	}
	if e2 := f.scanOne("alpha"); e2.Status != StatusUpToDate {
		t.Errorf("after push want up to date, got %v (%s)", e2.Status, e2.Reason)
	}
}

func TestPushCancelsWhenRemoteMoved(t *testing.T) {
	f := newFixture(t)
	bare, _ := f.aheadRepo("alpha")
	e := f.scanOne("alpha")
	f.advance(bare, "alpha", "theirs") // remote moves after confirmation
	remoteBefore := f.git(bare, "rev-parse", "main")
	res := (&Engine{Git: gitx.New()}).Push(context.Background(), e)
	if res.OK || !strings.Contains(res.Detail, "moved after you confirmed") {
		t.Fatalf("want cancelled remote-moved, got %+v", res)
	}
	if got := f.git(bare, "rev-parse", "main"); got != remoteBefore {
		t.Error("remote changed despite cancellation")
	}
}

func TestPushCancelsWhenLocalMoved(t *testing.T) {
	f := newFixture(t)
	bare, dest := f.aheadRepo("alpha")
	e := f.scanOne("alpha")
	remoteBefore := f.git(bare, "rev-parse", "main")
	os.WriteFile(filepath.Join(dest, "file.txt"), []byte("more\n"), 0o644)
	f.git(dest, "add", ".")
	f.git(dest, "commit", "-m", "more") // local moves after confirmation
	res := (&Engine{Git: gitx.New()}).Push(context.Background(), e)
	if res.OK || !strings.Contains(res.Detail, "new commits since the scan") {
		t.Fatalf("want cancelled local-moved, got %+v", res)
	}
	if got := f.git(bare, "rev-parse", "main"); got != remoteBefore {
		t.Error("remote changed despite cancellation")
	}
}

func TestPushBlockedStatesNeverUpload(t *testing.T) {
	f := newFixture(t)

	// dirty + ahead
	bare, dest := f.aheadRepo("dirty")
	os.WriteFile(filepath.Join(dest, "file.txt"), []byte("dirty\n"), 0o644)
	e := f.scanOne("dirty")
	if e.Status == StatusReadyPush {
		t.Fatal("dirty repo must not be ready to push")
	}
	remoteBefore := f.git(bare, "rev-parse", "main")
	if res := (&Engine{Git: gitx.New()}).Push(context.Background(), e); res.OK {
		t.Fatalf("dirty push must refuse: %+v", res)
	}
	if got := f.git(bare, "rev-parse", "main"); got != remoteBefore {
		t.Error("dirty push uploaded something")
	}

	// diverged
	f2 := newFixture(t)
	bare2, _ := f2.aheadRepo("diverged")
	f2.advance(bare2, "diverged", "theirs")
	e2 := f2.scanOne("diverged")
	if e2.Status != StatusBlocked {
		t.Fatalf("diverged want blocked, got %v", e2.Status)
	}
	if res := (&Engine{Git: gitx.New()}).Push(context.Background(), e2); res.OK {
		t.Fatalf("diverged push must refuse: %+v", res)
	}

	// no upstream
	f3 := newFixture(t)
	_, dest3 := f3.aheadRepo("noup")
	f3.git(dest3, "branch", "--unset-upstream")
	e3 := f3.scanOne("noup")
	if e3.Status != StatusBlocked || !strings.Contains(e3.Reason, "not linked") {
		t.Fatalf("no-upstream want blocked, got %v %q", e3.Status, e3.Reason)
	}
	if res := (&Engine{Git: gitx.New()}).Push(context.Background(), e3); res.OK {
		t.Fatalf("no-upstream push must refuse: %+v", res)
	}
}

// NOTE: this VM's git wrapper forces core.hooksPath=/dev/null, so real
// hooks cannot run here. Hook/protection failures are therefore tested
// with a fake git that fails exactly like git does; on real machines
// sync-all simply never passes --no-verify and never forces a push.

func writeFakeGit(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake git script is POSIX")
	}
	path := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPushProtectedBranchRejection(t *testing.T) {
	fake := writeFakeGit(t, `#!/bin/sh
case "$*" in
  "fetch --progress origin") exit 0 ;;
  "rev-parse @{upstream}") echo remote123 ;;
  "rev-parse HEAD") echo head123 ;;
  "rev-parse --git-dir") echo .git ;;
  "remote") echo origin ;;
  "config --get remote.origin.url") echo https://github.com/user/alpha.git ;;
  "symbolic-ref --quiet --short HEAD") echo main ;;
  "rev-parse --abbrev-ref --symbolic-full-name @{upstream}") echo origin/main ;;
  "rev-parse --verify @{upstream}") echo remote123 ;;
  "config --get branch.main.remote") echo origin ;;
  "config --get branch.main.merge") echo refs/heads/main ;;
  "status --porcelain=v2 --untracked-files=normal -z") printf '' ;;
  "stash list") printf '' ;;
  "config --get core.hooksPath") exit 1 ;;
  "config --get-regexp ^filter\\.") exit 1 ;;
  "rev-list --left-right --count HEAD...@{upstream}") echo "1 0" ;;
  "log --pretty=format:%h %s @{upstream}..HEAD") echo "head123 mine" ;;
  "push --porcelain origin HEAD:refs/heads/main")
    echo "! [remote rejected] HEAD -> main (protected branch hook declined)" >&2
    echo "error: failed to push some refs" >&2
    exit 1 ;;
  *) echo "unexpected fake git call: $*" >&2; exit 1 ;;
esac
`)
	dir := t.TempDir()
	entry := &Entry{
		GH:     ghRepo("alpha"),
		Status: StatusReadyPush,
		Facts: &Facts{
			Name: "alpha", Path: filepath.Join(dir, "alpha"),
			Remotes: []string{"origin"}, RemoteHost: "github.com",
			RemoteScheme: "https", Owner: "user", Repo: "alpha",
			Branch: "main", Upstream: "origin/main", UpstreamBranch: "main",
			RemoteName: "origin", HeadSHA: "head123", RemoteSHA: "remote123",
			Ahead: 1, FetchOK: true,
		},
	}
	os.MkdirAll(filepath.Join(entry.Facts.Path, ".git"), 0o755)
	res := (&Engine{Git: &gitx.Runner{Bin: fake}}).Push(context.Background(), entry)
	if res.OK || !strings.Contains(res.Detail, "branch protection") {
		t.Fatalf("want plain protected-branch refusal, got %+v", res)
	}
	if !strings.Contains(res.Raw, "remote rejected") {
		t.Errorf("raw output must be kept for the d view, got %q", res.Raw)
	}
}

func (f *fixture) detailFor(name string) (*Scanner, *RepoDetail) {
	f.t.Helper()
	e := f.scanOne(name)
	scanner := f.scanner(ghRepo(name))
	return scanner, scanner.LoadDetail(context.Background(), e, true)
}

func findFile(t *testing.T, d *RepoDetail, path string) *FileChange {
	t.Helper()
	for i := range d.Files {
		if d.Files[i].Path == path {
			return &d.Files[i]
		}
	}
	t.Fatalf("file %s not in detail: %+v", path, d.Files)
	return nil
}

func TestCommitTickSubsetSensitiveUnicode(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	f.setIdentity(dest)
	os.WriteFile(filepath.Join(dest, "file.txt"), []byte("changed\n"), 0o644)
	os.WriteFile(filepath.Join(dest, "notes.txt"), []byte("hello\n"), 0o644)
	os.WriteFile(filepath.Join(dest, ".env"), []byte("SECRET=1\n"), 0o644)
	unicodeName := "فایل جدید.txt"
	os.WriteFile(filepath.Join(dest, unicodeName), []byte("salam\n"), 0o644)

	_, d := f.detailFor("alpha")
	if fc := findFile(t, d, ".env"); !fc.Sensitive || fc.Ticked {
		t.Errorf(".env must be sensitive and unticked: %+v", fc)
	}
	if fc := findFile(t, d, unicodeName); !fc.Ticked || fc.Added != 1 {
		t.Errorf("unicode file must be ticked with +1: %+v", fc)
	}
	// Tick only notes + unicode; leave tracked change and .env out.
	var ticked []FileChange
	for _, fc := range d.Files {
		if fc.Path == "notes.txt" || fc.Path == unicodeName {
			ticked = append(ticked, fc)
		}
	}
	eng := &Engine{Git: gitx.New()}
	res := eng.Commit(context.Background(), d.Entry, d.Snapshot, ticked, "add notes")
	if !res.OK {
		t.Fatalf("commit failed: %s", res.Detail)
	}
	committed := f.git(dest, "-c", "core.quotePath=false", "show", "--name-only", "--pretty=format:", "HEAD")
	if !strings.Contains(committed, "notes.txt") || !strings.Contains(committed, unicodeName) {
		t.Errorf("committed set wrong: %q", committed)
	}
	if strings.Contains(committed, ".env") || strings.Contains(committed, "file.txt") {
		t.Errorf("unticked file was committed: %q", committed)
	}
	status := f.git(dest, "status", "--porcelain")
	if !strings.Contains(status, "file.txt") || !strings.Contains(status, ".env") {
		t.Errorf("unticked changes must remain: %q", status)
	}
}

func TestCommitCancelsOnExternalChange(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	f.setIdentity(dest)
	os.WriteFile(filepath.Join(dest, "notes.txt"), []byte("hello\n"), 0o644)
	_, d := f.detailFor("alpha")
	headBefore := f.git(dest, "rev-parse", "HEAD")
	// External change after the plan was shown: stage another file.
	os.WriteFile(filepath.Join(dest, "sneaky.txt"), []byte("x\n"), 0o644)
	f.git(dest, "add", "sneaky.txt")
	res := (&Engine{Git: gitx.New()}).Commit(context.Background(), d.Entry, d.Snapshot,
		[]FileChange{*findFile(t, d, "notes.txt")}, "notes")
	if res.OK || !strings.Contains(res.Detail, "changed outside sync-all") {
		t.Fatalf("want external-change cancel, got %+v", res)
	}
	if got := f.git(dest, "rev-parse", "HEAD"); got != headBefore {
		t.Error("commit happened despite cancellation")
	}
}

func TestCommitHookFailure(t *testing.T) {
	state := filepath.Join(t.TempDir(), "staged")
	fake := writeFakeGit(t, `#!/bin/sh
case "$*" in
  "config --get user.name") echo "Test User" ;;
  "config --get user.email") echo "test@example.com" ;;
  "status --porcelain=v2 --untracked-files=all -z") printf '? notes.txt\0' ;;
  "ls-files -s -z") printf '' ;;
  "diff --binary HEAD --") printf '' ;;
  "diff --cached --name-only -z HEAD --")
    if [ -f "`+state+`" ]; then printf 'notes.txt\0'; fi ;;
  "add -A -- notes.txt") touch "`+state+`" ;;
  "commit -m notes")
    echo "pre-commit hook failed: lint errors" >&2
    exit 1 ;;
  *) echo "unexpected fake git call: $*" >&2; exit 1 ;;
esac
`)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello\n"), 0o644)
	entry := &Entry{Facts: &Facts{Name: "alpha", Path: dir, Branch: "main", HeadSHA: "abc123"}}
	eng := &Engine{Git: &gitx.Runner{Bin: fake}}
	snap, err := eng.snapshot(context.Background(), entry.Facts)
	if err != nil {
		t.Fatal(err)
	}
	ticked := []FileChange{{Path: "notes.txt", Letter: "?", Untracked: true, Ticked: true, Tickable: true}}
	res := eng.Commit(context.Background(), entry, snap, ticked, "notes")
	if res.OK || !strings.Contains(res.Detail, "hook") ||
		!strings.Contains(res.Detail, "never bypasses") {
		t.Fatalf("want plain hook failure, got %+v", res)
	}
	if !strings.Contains(res.Raw, "pre-commit hook failed") {
		t.Errorf("raw output must be kept for the d view, got %q", res.Raw)
	}
}

func TestCommitMissingIdentityEmptyMessageZeroTicked(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	// No identity configured (fixture global config is empty).
	os.WriteFile(filepath.Join(dest, "notes.txt"), []byte("hello\n"), 0o644)
	_, d := f.detailFor("alpha")
	if d.IdentityOK {
		t.Fatal("identity must be missing in fixture")
	}
	if block := d.CommitBlock(); !strings.Contains(block, "user.name") {
		t.Errorf("commit block must explain identity, got %q", block)
	}
	eng := &Engine{Git: gitx.New()}
	ticked := []FileChange{*findFile(t, d, "notes.txt")}
	if res := eng.Commit(context.Background(), d.Entry, d.Snapshot, ticked, "notes"); res.OK ||
		!strings.Contains(res.Detail, "never invents an identity") {
		t.Fatalf("want identity refusal, got %+v", res)
	}
	f.setIdentity(dest)
	if res := eng.Commit(context.Background(), d.Entry, d.Snapshot, ticked, "  "); res.OK ||
		!strings.Contains(res.Detail, "message is empty") {
		t.Fatalf("want empty-message refusal, got %+v", res)
	}
	if res := eng.Commit(context.Background(), d.Entry, d.Snapshot, nil, "notes"); res.OK ||
		!strings.Contains(res.Detail, "No files are ticked") {
		t.Fatalf("want zero-ticked refusal, got %+v", res)
	}
}

func TestInitialCommit(t *testing.T) {
	f := newFixture(t)
	dest := filepath.Join(f.ws, "fresh")
	os.MkdirAll(dest, 0o755)
	f.git(dest, "init", "-b", "main", ".")
	f.setIdentity(dest)
	os.WriteFile(filepath.Join(dest, "readme.txt"), []byte("hi\n"), 0o644)
	os.WriteFile(filepath.Join(dest, ".env"), []byte("SECRET=1\n"), 0o644)
	f.git(dest, "add", ".env") // staged sensitive file must be unstageable
	scanner := f.scanner()
	entry := &Entry{Facts: &Facts{Name: "fresh", Path: dest}}
	d := scanner.LoadDetail(context.Background(), entry, true)
	if d.Entry.Facts.HeadSHA != "" {
		t.Fatalf("fresh repo must have no HEAD, got %s", d.Entry.Facts.HeadSHA)
	}
	var ticked []FileChange
	for _, fc := range d.Files {
		if fc.Ticked {
			ticked = append(ticked, fc)
		}
	}
	res := (&Engine{Git: gitx.New()}).Commit(context.Background(), d.Entry, d.Snapshot, ticked, "first")
	if !res.OK {
		t.Fatalf("initial commit failed: %s", res.Detail)
	}
	committed := f.git(dest, "show", "--name-only", "--pretty=format:", "HEAD")
	if !strings.Contains(committed, "readme.txt") || strings.Contains(committed, ".env") {
		t.Errorf("initial commit set wrong: %q", committed)
	}
}

func TestLineEndingOnlyMarking(t *testing.T) {
	f := newFixture(t)
	dest := filepath.Join(f.ws, "eol")
	os.MkdirAll(dest, 0o755)
	f.git(dest, "init", "-b", "main", ".")
	f.setIdentity(dest)
	os.WriteFile(filepath.Join(dest, ".gitattributes"), []byte("* text eol=lf\n"), 0o644)
	os.WriteFile(filepath.Join(dest, "file.txt"), []byte("one\ntwo\n"), 0o644)
	f.git(dest, "add", ".")
	f.git(dest, "commit", "-m", "one")
	os.WriteFile(filepath.Join(dest, "file.txt"), []byte("one\r\ntwo\r\n"), 0o644)
	scanner := f.scanner()
	d := scanner.LoadDetail(context.Background(),
		&Entry{Facts: &Facts{Name: "eol", Path: dest}}, true)
	fc := findFile(t, d, "file.txt")
	if !fc.LineEndingOnly {
		t.Errorf("CRLF-only change must be marked line-ending-only: %+v", fc)
	}
}

func TestHistoryUnpushedMarking(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	for _, msg := range []string{"second", "third"} {
		os.WriteFile(filepath.Join(dest, "file.txt"), []byte(msg+"\n"), 0o644)
		f.git(dest, "add", ".")
		f.git(dest, "commit", "-m", msg)
	}
	e := f.scanOne("alpha")
	history, err := (&Engine{Git: gitx.New()}).History(context.Background(), e.Facts)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 {
		t.Fatalf("want 3 commits, got %d", len(history))
	}
	if !history[0].Unpushed || !history[1].Unpushed || history[2].Unpushed {
		t.Errorf("unpushed marking wrong: %+v", history)
	}
}

func TestBranchSwitchCleanDirtyCollision(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	f.setIdentity(dest)
	f.git(dest, "switch", "-c", "feature")
	os.WriteFile(filepath.Join(dest, "collide.txt"), []byte("branch version\n"), 0o644)
	f.git(dest, "add", ".")
	f.git(dest, "commit", "-m", "feature file")
	f.git(dest, "switch", "main")

	eng := &Engine{Git: gitx.New()}
	// Collision: untracked file would be overwritten.
	os.WriteFile(filepath.Join(dest, "collide.txt"), []byte("my untracked\n"), 0o644)
	_, d := f.detailFor("alpha")
	if block := d.SwitchBlock(); block != "" {
		t.Fatalf("untracked-only must allow switch attempt, blocked: %s", block)
	}
	res := eng.SwitchBranch(context.Background(), d.Entry, d.Snapshot, "feature")
	if res.OK || !strings.Contains(res.Detail, "untracked") {
		t.Fatalf("want collision refusal, got %+v", res)
	}
	if branch := f.git(dest, "branch", "--show-current"); branch != "main" {
		t.Errorf("branch changed despite refusal: %s", branch)
	}
	data, _ := os.ReadFile(filepath.Join(dest, "collide.txt"))
	if string(data) != "my untracked\n" {
		t.Error("untracked file was overwritten")
	}

	// Clean switch succeeds.
	os.Remove(filepath.Join(dest, "collide.txt"))
	_, d = f.detailFor("alpha")
	res = eng.SwitchBranch(context.Background(), d.Entry, d.Snapshot, "feature")
	if !res.OK {
		t.Fatalf("clean switch failed: %s", res.Detail)
	}
	if branch := f.git(dest, "branch", "--show-current"); branch != "feature" {
		t.Errorf("want feature branch, got %s", branch)
	}
	f.git(dest, "switch", "main")

	// Dirty tracked tree blocks.
	os.WriteFile(filepath.Join(dest, "file.txt"), []byte("dirty\n"), 0o644)
	_, d = f.detailFor("alpha")
	if block := d.SwitchBlock(); block == "" {
		t.Error("dirty tracked tree must block switching")
	}
	res = eng.SwitchBranch(context.Background(), d.Entry, d.Snapshot, "feature")
	if res.OK {
		t.Fatalf("dirty switch must refuse: %+v", res)
	}
}

func TestSensitiveAndTooLargeGuards(t *testing.T) {
	for _, p := range []string{".env", ".env.local", "key.pem", "cert.key",
		"id_rsa", "id_rsa.pub", "my-credentials.json", "client_secret.txt", "api-token.txt"} {
		if !SensitivePath(p) {
			t.Errorf("%s must be sensitive", p)
		}
	}
	for _, p := range []string{"main.go", "README.md", "environment.go", "keyboard.txt"} {
		if SensitivePath(p) {
			t.Errorf("%s must not be sensitive", p)
		}
	}

	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	big := filepath.Join(dest, "big.bin")
	fh, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	fh.Truncate(LargeFileBlock + 1)
	fh.Close()
	_, d := f.detailFor("alpha")
	fc := findFile(t, d, "big.bin")
	if fc.Tickable || fc.Ticked || !fc.TooLarge {
		t.Errorf("too-large file must not be tickable: %+v", fc)
	}
}

func TestSubmoduleNotTickable(t *testing.T) {
	f := newFixture(t)
	sub := filepath.Join(f.root, "subsrc")
	os.MkdirAll(sub, 0o755)
	f.git(sub, "init", "-b", "main", ".")
	os.WriteFile(filepath.Join(sub, "a.txt"), []byte("x\n"), 0o644)
	f.git(sub, "add", ".")
	f.git(sub, "commit", "-m", "one")

	dest := filepath.Join(f.ws, "withsub")
	os.MkdirAll(dest, 0o755)
	f.git(dest, "init", "-b", "main", ".")
	f.setIdentity(dest)
	os.WriteFile(filepath.Join(dest, "b.txt"), []byte("y\n"), 0o644)
	f.git(dest, "add", ".")
	f.git(dest, "commit", "-m", "one")
	f.git(dest, "-c", "protocol.file.allow=always", "submodule", "add", sub, "sub")
	f.git(dest, "commit", "-m", "add sub")
	os.WriteFile(filepath.Join(dest, "sub", "a.txt"), []byte("changed\n"), 0o644)

	d := f.scanner().LoadDetail(context.Background(),
		&Entry{Facts: &Facts{Name: "withsub", Path: dest}}, true)
	fc := findFile(t, d, "sub")
	if !fc.Submodule || fc.Tickable || fc.Ticked {
		t.Errorf("submodule must be shown but not tickable: %+v", fc)
	}
}
