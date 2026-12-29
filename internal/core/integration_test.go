package core

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erffanhub-00/sync-all/internal/gitx"
)

// Integration tests use real local bare remotes. The origin URL stays
// https://github.com/user/<repo>.git; a git insteadOf rule rewrites it
// to the local bare repo, so fetch/pull/clone run for real, offline.

type fixture struct {
	t    *testing.T
	root string
	ws   string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	ws := filepath.Join(root, "ws")
	os.MkdirAll(ws, 0o755)
	cfg := filepath.Join(root, "gitconfig")
	os.WriteFile(cfg, nil, 0o644)
	t.Setenv("HOME", root)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	return &fixture{t: t, root: root, ws: ws}
}

func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// makeBare creates a bare remote with one commit and maps its GitHub URL.
func (f *fixture) makeBare(name string) string {
	f.t.Helper()
	bare := filepath.Join(f.root, "remotes", name+".git")
	os.MkdirAll(filepath.Dir(bare), 0o755)
	f.git(f.root, "init", "--bare", "-b", "main", bare)
	seed := filepath.Join(f.root, "seed-"+name)
	f.git(f.root, "clone", bare, seed)
	os.WriteFile(filepath.Join(seed, "file.txt"), []byte("one\n"), 0o644)
	f.git(seed, "add", ".")
	f.git(seed, "commit", "-m", "one")
	f.git(seed, "push", "origin", "main")
	f.git(f.root, "config", "--global", "--add",
		"url."+bare+".insteadOf", "https://github.com/user/"+name+".git")
	return bare
}

func (f *fixture) advance(bare, name, content string) {
	f.t.Helper()
	dir := filepath.Join(f.root, "advance-"+name+"-"+content)
	f.git(f.root, "clone", bare, dir)
	os.WriteFile(filepath.Join(dir, "file.txt"), []byte(content+"\n"), 0o644)
	f.git(dir, "add", ".")
	f.git(dir, "commit", "-m", content)
	f.git(dir, "push", "origin", "main")
}

// cloneInto clones bare into the workspace under folder, with the
// GitHub HTTPS origin URL configured.
func (f *fixture) cloneInto(bare, folder, repo string) string {
	f.t.Helper()
	dest := filepath.Join(f.ws, folder)
	f.git(f.root, "clone", bare, dest)
	f.git(dest, "remote", "set-url", "origin", "https://github.com/user/"+repo+".git")
	return dest
}

func (f *fixture) scanner(repos ...*GHRepo) *Scanner {
	return &Scanner{
		Git: gitx.New(), LFSInstalled: false,
		GitHubSource: func(ctx context.Context) (string, []*GHRepo, error) {
			return "user", repos, nil
		},
	}
}

func ghRepo(name string) *GHRepo {
	return &GHRepo{Name: name, Owner: "user", DefaultBranch: "main", SizeKB: 10}
}

func findEntry(t *testing.T, rep *Report, name string) *Entry {
	t.Helper()
	for _, e := range rep.Entries {
		if e.Name() == name {
			return e
		}
	}
	t.Fatalf("entry %s not in report:\n%s", name, RenderReport(rep))
	return nil
}

func TestScanReadyAndPull(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	f.advance(bare, "alpha", "two")

	rep, err := f.scanner(ghRepo("alpha")).Scan(context.Background(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	e := findEntry(t, rep, "alpha")
	if e.Status != StatusReady || e.Facts.Behind != 1 {
		t.Fatalf("want ready behind 1, got %v behind %d (%s)", e.Status, e.Facts.Behind, e.Reason)
	}
	eng := &Engine{Git: gitx.New()}
	res := eng.Pull(context.Background(), e)
	if !res.OK {
		t.Fatalf("pull failed: %s", res.Detail)
	}
	if res.Before == res.After || res.Commits != 1 {
		t.Errorf("bad result: %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dest, "file.txt"))
	if string(data) != "two\n" {
		t.Errorf("file not updated: %q", data)
	}
	rep, _ = f.scanner(ghRepo("alpha")).Scan(context.Background(), f.ws)
	if e := findEntry(t, rep, "alpha"); e.Status != StatusUpToDate {
		t.Errorf("after pull want up to date, got %v (%s)", e.Status, e.Reason)
	}
}

func TestPullCancelsWhenRemoteMoved(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	f.advance(bare, "alpha", "two")
	rep, _ := f.scanner(ghRepo("alpha")).Scan(context.Background(), f.ws)
	e := findEntry(t, rep, "alpha")
	headBefore := f.git(dest, "rev-parse", "HEAD")

	f.advance(bare, "alpha", "three") // remote moves after confirmation
	res := (&Engine{Git: gitx.New()}).Pull(context.Background(), e)
	if res.OK || !strings.Contains(res.Detail, "New commits arrived on GitHub after you confirmed") {
		t.Fatalf("want cancelled remote-moved, got %+v", res)
	}
	if head := f.git(dest, "rev-parse", "HEAD"); head != headBefore {
		t.Error("HEAD changed despite cancellation")
	}
}

func TestPullCancelsWhenFinalFetchFails(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	f.advance(bare, "alpha", "two")
	rep, _ := f.scanner(ghRepo("alpha")).Scan(context.Background(), f.ws)
	e := findEntry(t, rep, "alpha")
	headBefore := f.git(dest, "rev-parse", "HEAD")

	os.RemoveAll(bare) // network/remote gone
	res := (&Engine{Git: gitx.New()}).Pull(context.Background(), e)
	if res.OK || !strings.Contains(res.Detail, "final check with GitHub (fetch) failed") {
		t.Fatalf("want cancelled final-fetch, got %+v", res)
	}
	if head := f.git(dest, "rev-parse", "HEAD"); head != headBefore {
		t.Error("HEAD changed despite cancellation")
	}
}

func TestScanStates(t *testing.T) {
	f := newFixture(t)

	// dirty
	bare := f.makeBare("dirty")
	d := f.cloneInto(bare, "dirty", "dirty")
	os.WriteFile(filepath.Join(d, "file.txt"), []byte("local\n"), 0o644)
	os.WriteFile(filepath.Join(d, "untracked.txt"), []byte("x"), 0o644)

	// ahead only
	bare = f.makeBare("ahead")
	d = f.cloneInto(bare, "ahead", "ahead")
	os.WriteFile(filepath.Join(d, "file.txt"), []byte("mine\n"), 0o644)
	f.git(d, "add", ".")
	f.git(d, "commit", "-m", "mine")

	// diverged
	bare = f.makeBare("diverged")
	d = f.cloneInto(bare, "diverged", "diverged")
	os.WriteFile(filepath.Join(d, "file.txt"), []byte("mine\n"), 0o644)
	f.git(d, "add", ".")
	f.git(d, "commit", "-m", "mine")
	f.advance(bare, "diverged", "theirs")

	// detached
	bare = f.makeBare("detached")
	d = f.cloneInto(bare, "detached", "detached")
	f.git(d, "checkout", "--detach", "HEAD")

	// no upstream
	bare = f.makeBare("noupstream")
	d = f.cloneInto(bare, "noupstream", "noupstream")
	f.git(d, "branch", "--unset-upstream")

	// ssh remote
	bare = f.makeBare("sshrepo")
	d = f.cloneInto(bare, "sshrepo", "sshrepo")
	f.git(d, "remote", "set-url", "origin", "git@github.com:user/sshrepo.git")

	// renamed / wrong remote identity
	bare = f.makeBare("realname")
	d = f.cloneInto(bare, "foldername", "othername")

	// duplicate folders for one repo
	bare = f.makeBare("dup")
	f.cloneInto(bare, "dup", "dup")
	f.cloneInto(bare, "dup-copy", "dup")
	f.advance(bare, "dup", "two")

	// non-git folder
	os.MkdirAll(filepath.Join(f.ws, "plainfolder"), 0o755)
	os.WriteFile(filepath.Join(f.ws, "plainfolder", "x.txt"), []byte("x"), 0o644)

	// sample hooks only: must stay ready (custom-hook detection is
	// unit-tested; this VM quarantines .git/hooks, so an integration
	// custom-hook case cannot run here)
	bare = f.makeBare("samplehooks")
	f.cloneInto(bare, "samplehooks", "samplehooks")
	f.advance(bare, "samplehooks", "two")

	repos := []*GHRepo{
		ghRepo("dirty"), ghRepo("ahead"), ghRepo("diverged"), ghRepo("detached"),
		ghRepo("noupstream"), ghRepo("sshrepo"), ghRepo("realname"),
		ghRepo("dup"), ghRepo("samplehooks"),
		ghRepo("missing"), // not cloned
		{Name: "oldfork", Owner: "user", Fork: true, DefaultBranch: "main", SizeKB: 5},
		{Name: "archivedone", Owner: "user", Archived: true, DefaultBranch: "main", SizeKB: 5},
	}
	rep, err := f.scanner(repos...).Scan(context.Background(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		status Status
		reason string
	}{
		"dirty":       {StatusBlocked, "unsaved local work here: 1 changed file(s) not committed yet; 1 new file(s) git does not track yet"},
		"ahead":       {StatusReadyPush, ""},
		"diverged":    {StatusBlocked, "both moved on separately (1 commit(s) only here, 1 only on GitHub)"},
		"detached":    {StatusBlocked, "not on any branch"},
		"noupstream":  {StatusBlocked, "not linked to a branch on GitHub"},
		"sshrepo":     {StatusBlocked, "instead of HTTPS"},
		"foldername":  {StatusLocalOnly, "not one of the repositories your GitHub account owns"},
		"plainfolder": {StatusBlocked, "not a git project"},
		"samplehooks": {StatusReady, ""},
		"missing":     {StatusNotCloned, ""},
		"oldfork":     {StatusBlocked, "fork"},
		"archivedone": {StatusBlocked, "archived"},
	}
	for name, w := range want {
		e := findEntry(t, rep, name)
		if e.Status != w.status {
			t.Errorf("%s: got %v (%s), want %v", name, e.Status, e.Reason, w.status)
		}
		if w.reason != "" && !strings.Contains(e.Reason, w.reason) {
			t.Errorf("%s: reason %q does not contain %q", name, e.Reason, w.reason)
		}
	}
	for _, name := range []string{"dup", "dup-copy"} {
		e := findEntry(t, rep, name)
		if !e.Duplicate || e.EligibleAll {
			t.Errorf("%s: duplicate must be flagged and excluded from all", name)
		}
	}
	// Report must name exact repos and never leak a credential.
	text := RenderReport(rep)
	if !strings.Contains(text, "Ready to push") {
		t.Errorf("report missing Ready to push section:\n%s", text)
	}
	for _, name := range []string{"missing", "dirty", "plainfolder"} {
		if !strings.Contains(text, name) {
			t.Errorf("report missing %s", name)
		}
	}
}

func TestUntrackedCollision(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	dest := f.cloneInto(bare, "alpha", "alpha")
	// Remote adds new.txt; locally an untracked new.txt exists.
	dir := filepath.Join(f.root, "advance-collide")
	f.git(f.root, "clone", bare, dir)
	os.WriteFile(filepath.Join(dir, "new.txt"), []byte("remote\n"), 0o644)
	f.git(dir, "add", ".")
	f.git(dir, "commit", "-m", "add new")
	f.git(dir, "push", "origin", "main")
	os.WriteFile(filepath.Join(dest, "new.txt"), []byte("local\n"), 0o644)

	rep, _ := f.scanner(ghRepo("alpha")).Scan(context.Background(), f.ws)
	e := findEntry(t, rep, "alpha")
	if e.Status != StatusBlocked || !strings.Contains(e.Reason, "new.txt") {
		t.Fatalf("want blocked naming new.txt, got %v %q", e.Status, e.Reason)
	}
}

func TestCloneEngine(t *testing.T) {
	f := newFixture(t)
	f.makeBare("alpha")
	eng := &Engine{Git: gitx.New()}
	entry := &Entry{GH: ghRepo("alpha"), Status: StatusNotCloned}

	res := eng.Clone(context.Background(), f.ws, entry)
	if !res.OK {
		t.Fatalf("clone failed: %s", res.Detail)
	}
	if _, err := os.Stat(filepath.Join(f.ws, "alpha", "file.txt")); err != nil {
		t.Errorf("cloned files missing: %v", err)
	}
	// Destination now exists: must refuse, never overwrite.
	res = eng.Clone(context.Background(), f.ws, entry)
	if res.OK || !strings.Contains(res.Detail, "already exists") && !strings.Contains(res.Detail, "now exists") {
		t.Fatalf("want refusal, got %+v", res)
	}
	// Nonexistent repo: fails and leaves no temp folder behind.
	ghost := &Entry{GH: ghRepo("ghost"), Status: StatusNotCloned}
	res = eng.Clone(context.Background(), f.ws, ghost)
	if res.OK {
		t.Fatalf("ghost clone should fail: %+v", res)
	}
	entries, _ := os.ReadDir(f.ws)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".sync-all-tmp-") {
			t.Errorf("temp leftover after failed clone: %s", e.Name())
		}
	}
}

func TestOfflineReport(t *testing.T) {
	f := newFixture(t)
	bare := f.makeBare("alpha")
	f.cloneInto(bare, "alpha", "alpha")
	scanner := &Scanner{Git: gitx.New(), GitHubSource: func(ctx context.Context) (string, []*GHRepo, error) {
		return "", nil, &plainError{"no stored GitHub sign-in found"}
	}}
	rep, err := scanner.Scan(context.Background(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	if rep.GitHubOK {
		t.Fatal("GitHub must be marked unchecked")
	}
	text := RenderReport(rep)
	if !strings.Contains(text, "GitHub could not be checked") || !strings.Contains(text, "alpha") {
		t.Errorf("offline report incomplete:\n%s", text)
	}
}
