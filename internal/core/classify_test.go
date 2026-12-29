package core

import "testing"

func TestNormalizeRemote(t *testing.T) {
	cases := []struct {
		url, host, scheme, owner, repo string
		ok                             bool
	}{
		{"https://github.com/User/Repo.git", "github.com", "https", "user", "repo", true},
		{"https://github.com/user/repo", "github.com", "https", "user", "repo", true},
		{"https://token@github.com/user/repo.git", "github.com", "https", "user", "repo", true},
		{"git@github.com:user/repo.git", "github.com", "ssh", "user", "repo", true},
		{"ssh://git@github.com/user/repo.git", "github.com", "ssh", "user", "repo", true},
		{"ssh://git@github.com:22/user/repo.git", "github.com", "ssh", "user", "repo", true},
		{"https://github.example.com/user/repo.git", "github.example.com", "https", "user", "repo", true},
		{"https://github.com/user/repo/extra", "github.com", "https", "", "", false},
		{"https://github.com/user", "github.com", "https", "", "", false},
		{"/local/path/repo.git", "", "", "", "", false},
		{"", "", "", "", "", false},
		{"https://github.com/../repo.git", "github.com", "https", "", "", false},
	}
	for _, c := range cases {
		host, scheme, owner, repo, ok := NormalizeRemote(c.url)
		if host != c.host || scheme != c.scheme || owner != c.owner || repo != c.repo || ok != c.ok {
			t.Errorf("NormalizeRemote(%q) = %q %q %q %q %v, want %q %q %q %q %v",
				c.url, host, scheme, owner, repo, ok, c.host, c.scheme, c.owner, c.repo, c.ok)
		}
	}
}

func baseFacts() *Facts {
	return &Facts{
		Name: "repo", Path: "/ws/repo", IsDir: true,
		Remotes: []string{"origin"}, RemoteHost: "github.com",
		RemoteScheme: "https", Owner: "user", Repo: "repo",
		Branch: "main", Upstream: "origin/main",
		HeadSHA: "aaa", RemoteSHA: "bbb", FetchOK: true, Behind: 2,
	}
}

func TestClassify(t *testing.T) {
	gh := &GHRepo{Name: "repo", Owner: "user", DefaultBranch: "main", SizeKB: 10}
	cases := []struct {
		name   string
		mutate func(f *Facts, g *GHRepo)
		want   Status
	}{
		{"clean behind is ready", func(f *Facts, g *GHRepo) {}, StatusReady},
		{"up to date", func(f *Facts, g *GHRepo) { f.Behind = 0 }, StatusUpToDate},
		{"dirty blocked", func(f *Facts, g *GHRepo) { f.Modified = 1 }, StatusBlocked},
		{"untracked blocked", func(f *Facts, g *GHRepo) { f.Untracked = 1 }, StatusBlocked},
		{"ahead only ready to push", func(f *Facts, g *GHRepo) { f.Behind, f.Ahead = 0, 1 }, StatusReadyPush},
		{"ahead upstream branch mismatch blocked", func(f *Facts, g *GHRepo) {
			f.Behind, f.Ahead, f.UpstreamBranch = 0, 1, "dev"
		}, StatusBlocked},
		{"dirty and ahead blocked", func(f *Facts, g *GHRepo) { f.Behind, f.Ahead, f.Modified = 0, 1, 1 }, StatusBlocked},
		{"ahead with custom hook blocked", func(f *Facts, g *GHRepo) {
			f.Behind, f.Ahead, f.CustomHook, f.HookDetail = 0, 1, true, "pre-push"
		}, StatusBlocked},
		{"diverged blocked", func(f *Facts, g *GHRepo) { f.Ahead = 1 }, StatusBlocked},
		{"detached blocked", func(f *Facts, g *GHRepo) { f.Detached = true }, StatusBlocked},
		{"no upstream blocked", func(f *Facts, g *GHRepo) { f.Upstream = "" }, StatusBlocked},
		{"upstream gone blocked", func(f *Facts, g *GHRepo) { f.UpstreamGone = true }, StatusBlocked},
		{"merge in progress blocked", func(f *Facts, g *GHRepo) { f.InProgress = "merge" }, StatusBlocked},
		{"fetch failed unknown", func(f *Facts, g *GHRepo) { f.FetchOK, f.FetchErr = false, "network" }, StatusUnknown},
		{"ssh blocked", func(f *Facts, g *GHRepo) { f.RemoteScheme = "ssh" }, StatusBlocked},
		{"enterprise blocked", func(f *Facts, g *GHRepo) { f.RemoteHost = "github.example.com" }, StatusBlocked},
		{"multi remote blocked", func(f *Facts, g *GHRepo) { f.Remotes = []string{"origin", "up"} }, StatusBlocked},
		{"no remote blocked", func(f *Facts, g *GHRepo) { f.Remotes = nil }, StatusBlocked},
		{"non-git blocked", func(f *Facts, g *GHRepo) { f.NonGit = true }, StatusBlocked},
		{"symlink blocked", func(f *Facts, g *GHRepo) { f.Symlink = true }, StatusBlocked},
		{"bare blocked", func(f *Facts, g *GHRepo) { f.Bare = true }, StatusBlocked},
		{"worktree blocked", func(f *Facts, g *GHRepo) { f.Worktree = true }, StatusBlocked},
		{"custom hook blocked", func(f *Facts, g *GHRepo) { f.CustomHook, f.HookDetail = true, "pre-commit" }, StatusBlocked},
		{"custom filter blocked", func(f *Facts, g *GHRepo) { f.CustomFilter, f.FilterDetail = true, "mine" }, StatusBlocked},
		{"lfs without support blocked", func(f *Facts, g *GHRepo) { f.NeedsLFS = true }, StatusBlocked},
		{"own repo blocked", func(f *Facts, g *GHRepo) { f.OwnRepo = true }, StatusBlocked},
		{"archived blocked", func(f *Facts, g *GHRepo) { g.Archived = true }, StatusBlocked},
		{"fork blocked", func(f *Facts, g *GHRepo) { g.Fork = true }, StatusBlocked},
		{"disabled unknown", func(f *Facts, g *GHRepo) { g.Disabled = true }, StatusUnknown},
		{"empty unknown", func(f *Facts, g *GHRepo) { g.SizeKB, g.DefaultBranch = 0, "" }, StatusUnknown},
	}
	for _, c := range cases {
		f := baseFacts()
		g := *gh
		c.mutate(f, &g)
		e := Classify(f, &g, true, false)
		if e.Status != c.want {
			t.Errorf("%s: got %v (%s), want %v", c.name, e.Status, e.Reason, c.want)
		}
		if e.Status == StatusBlocked || e.Status == StatusUnknown {
			if e.Reason == "" || e.Hint == "" {
				t.Errorf("%s: blocked/unknown must carry reason and hint", c.name)
			}
		}
	}
	// LFS with support installed is fine.
	f := baseFacts()
	f.NeedsLFS = true
	if e := Classify(f, gh, true, true); e.Status != StatusReady {
		t.Errorf("lfs with support: got %v, want ready", e.Status)
	}
	// Not owned + GitHub checked = local only; not checked = still ready.
	if e := Classify(baseFacts(), nil, true, true); e.Status != StatusLocalOnly {
		t.Errorf("not owned: got %v, want local only", e.Status)
	}
	if e := Classify(baseFacts(), nil, false, true); e.Status != StatusReady {
		t.Errorf("github unchecked: got %v, want ready", e.Status)
	}
}

func TestClassifyMissing(t *testing.T) {
	gh := &GHRepo{Name: "new", Owner: "user", DefaultBranch: "main", SizeKB: 5}
	if e := ClassifyMissing(gh, false); e.Status != StatusNotCloned {
		t.Errorf("missing: got %v", e.Status)
	}
	if e := ClassifyMissing(gh, true); e.Status != StatusBlocked {
		t.Errorf("folder taken: got %v", e.Status)
	}
	gh.Archived = true
	if e := ClassifyMissing(gh, false); e.Status != StatusBlocked {
		t.Errorf("archived missing: got %v", e.Status)
	}
}

func TestUntrackedCollisionReason(t *testing.T) {
	f := baseFacts()
	f.Untracked = 1
	f.UntrackedFiles = []string{"new.txt"}
	f.IncomingFiles = []string{"new.txt", "other.txt"}
	e := Classify(f, &GHRepo{Name: "repo", Owner: "user", DefaultBranch: "main", SizeKB: 1}, true, true)
	if e.Status != StatusBlocked {
		t.Fatalf("got %v", e.Status)
	}
	if got := e.Reason; !contains(got, "new.txt") {
		t.Errorf("reason should name colliding file, got %q", got)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		func() bool {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		}())
}
