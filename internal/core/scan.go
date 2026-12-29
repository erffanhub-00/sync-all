package core

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/erffanhub-00/sync-all/internal/gitx"
)

const (
	scanWorkers  = 8
	fetchTimeout = 60 * time.Second
	fetchStall   = 30 * time.Second
	gitTimeout   = 30 * time.Second
)

// Scanner gathers Facts for a workspace and joins them with GitHub data.
type Scanner struct {
	Git          *gitx.Runner
	ExePath      string // to exclude sync-all's own repo
	LFSInstalled bool
	// GitHubSource, when set, supplies account + owned repos. Tests
	// inject a mock; production uses credential fill + API.
	GitHubSource func(ctx context.Context) (account string, repos []*GHRepo, err error)
}

func NewScanner() *Scanner {
	exe, _ := os.Executable()
	_, lfsErr := lookPath("git-lfs")
	return &Scanner{Git: gitx.New(), ExePath: exe, LFSInstalled: lfsErr == nil}
}

func lookPath(name string) (string, error) {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
		if st, err := os.Stat(p + ".exe"); err == nil && !st.IsDir() {
			return p + ".exe", nil
		}
	}
	return "", os.ErrNotExist
}

// Scan runs the local scan and the GitHub lookup in parallel, then
// classifies everything. It changes nothing except fetch updating
// remote-tracking refs.
func (s *Scanner) Scan(ctx context.Context, workspace string) (*Report, error) {
	type ghResult struct {
		account string
		repos   []*GHRepo
		err     error
	}
	ghCh := make(chan ghResult, 1)
	go func() {
		if s.GitHubSource == nil {
			ghCh <- ghResult{err: errNoGitHub}
			return
		}
		a, r, err := s.GitHubSource(ctx)
		ghCh <- ghResult{a, r, err}
	}()

	folders, leftovers, err := listFolders(workspace)
	if err != nil {
		return nil, err
	}
	facts := make([]*Facts, len(folders))
	sem := make(chan struct{}, scanWorkers)
	var wg sync.WaitGroup
	for i, name := range folders {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			facts[i] = s.gather(ctx, workspace, name)
		}(i, name)
	}
	wg.Wait()

	gh := <-ghCh
	rep := &Report{Workspace: workspace, Leftovers: leftovers}
	byKey := map[string]*GHRepo{}
	if gh.err == nil {
		rep.GitHubOK = true
		rep.Account = gh.account
		for _, r := range gh.repos {
			byKey[strings.ToLower(r.Owner)+"/"+strings.ToLower(r.Name)] = r
		}
	} else {
		rep.GitHubNote = gh.err.Error()
	}

	localKeys := map[string][]*Entry{}
	folderNames := map[string]bool{}
	for _, f := range facts {
		folderNames[strings.ToLower(f.Name)] = true
		var g *GHRepo
		if f.Owner != "" {
			g = byKey[f.Owner+"/"+f.Repo]
		}
		e := Classify(f, g, rep.GitHubOK, s.LFSInstalled)
		rep.Entries = append(rep.Entries, e)
		if k := e.Key(); k != "" && !f.NonGit {
			localKeys[k] = append(localKeys[k], e)
		}
	}
	// Duplicates: same repo in two folders. Both shown, neither joins
	// Sync all / Pull all; Pull one stays possible with the warning.
	for _, group := range localKeys {
		if len(group) > 1 {
			for _, e := range group {
				e.Duplicate = true
				e.EligibleAll = false
			}
		}
	}
	if rep.GitHubOK {
		for _, r := range gh.repos {
			key := strings.ToLower(r.Owner) + "/" + strings.ToLower(r.Name)
			if _, present := localKeys[key]; present {
				continue
			}
			rep.Entries = append(rep.Entries,
				ClassifyMissing(r, folderNames[strings.ToLower(r.Name)]))
		}
	}
	sort.SliceStable(rep.Entries, func(i, j int) bool {
		return strings.ToLower(rep.Entries[i].Name()) < strings.ToLower(rep.Entries[j].Name())
	})
	return rep, nil
}

var errNoGitHub = &plainError{"GitHub was not checked in this run."}

type plainError struct{ s string }

func (e *plainError) Error() string { return e.s }

// ProductionGitHubSource is the real credential + API path. The
// credential is zeroed before returning.
func ProductionGitHubSource(git *gitx.Runner) func(ctx context.Context) (string, []*GHRepo, error) {
	return func(ctx context.Context) (string, []*GHRepo, error) {
		cred, err := FillCredential(ctx, git)
		if err != nil {
			return "", nil, err
		}
		defer cred.Zero()
		api := NewGitHub(cred)
		account, err := api.Account(ctx)
		if err != nil {
			return "", nil, err
		}
		repos, err := api.OwnedRepos(ctx)
		if err != nil {
			return "", nil, err
		}
		return account, repos, nil
	}
}

// isSystemFolder reports Windows system folders that live on every drive
// root and must never be reported as blocked project folders.
func isSystemFolder(name string) bool {
	switch strings.ToLower(name) {
	case "$recycle.bin", "system volume information", "recycler",
		"recovery", "$winreagent", "config.msi", "msocache":
		return true
	}
	return false
}

func listFolders(workspace string) (folders, leftovers []string, err error) {
	entries, err := os.ReadDir(workspace)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		name := e.Name()
		if isSystemFolder(name) {
			continue // Windows system folders are not project folders
		}
		if strings.HasPrefix(name, ".sync-all-tmp-") {
			leftovers = append(leftovers, name)
			continue
		}
		if strings.HasPrefix(name, ".") {
			continue // hidden folders are not project folders
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			folders = append(folders, name)
		}
	}
	sort.Strings(folders)
	return folders, leftovers, nil
}

func (s *Scanner) git(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	return s.Git.Run(ctx, gitx.Options{Dir: dir, Timeout: timeout}, args...)
}

func (s *Scanner) gather(ctx context.Context, workspace, name string) *Facts {
	f := &Facts{Name: name, Path: filepath.Join(workspace, name), IsDir: true}
	if s.ExePath != "" {
		if rel, err := filepath.Rel(f.Path, s.ExePath); err == nil &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." {
			f.OwnRepo = true
		}
	}
	info, err := os.Lstat(f.Path)
	if err != nil {
		f.CorruptGit = true
		return f
	}
	if info.Mode()&os.ModeSymlink != 0 {
		f.Symlink = true
		return f
	}
	gitPath := filepath.Join(f.Path, ".git")
	gi, err := os.Lstat(gitPath)
	if err != nil {
		if isBare(f.Path) {
			f.Bare = true
		} else {
			f.NonGit = true
		}
		return f
	}
	if !gi.IsDir() {
		f.Worktree = true
		return f
	}
	if _, err := s.git(ctx, f.Path, gitTimeout, "rev-parse", "--git-dir"); err != nil {
		f.CorruptGit = true
		return f
	}

	if out, err := s.git(ctx, f.Path, gitTimeout, "remote"); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				f.Remotes = append(f.Remotes, line)
			}
		}
	}
	remote := "origin"
	if len(f.Remotes) == 1 {
		remote = f.Remotes[0]
	}
	if len(f.Remotes) >= 1 {
		if out, err := s.git(ctx, f.Path, gitTimeout, "config", "--get", "remote."+remote+".url"); err == nil {
			f.RemoteURL = strings.TrimSpace(out)
			f.RemoteHost, f.RemoteScheme, f.Owner, f.Repo, _ = NormalizeRemote(f.RemoteURL)
		}
	}

	if out, err := s.git(ctx, f.Path, gitTimeout, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		f.Branch = strings.TrimSpace(out)
	} else {
		f.Detached = true
	}
	if out, err := s.git(ctx, f.Path, gitTimeout, "rev-parse", "HEAD"); err == nil {
		f.HeadSHA = strings.TrimSpace(out)
	}
	if out, err := s.git(ctx, f.Path, gitTimeout,
		"rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); err == nil {
		f.Upstream = strings.TrimSpace(out)
		if _, err := s.git(ctx, f.Path, gitTimeout, "rev-parse", "--verify", "@{upstream}"); err != nil {
			f.UpstreamGone = true
		}
	}
	if f.Branch != "" {
		if out, err := s.git(ctx, f.Path, gitTimeout,
			"config", "--get", "branch."+f.Branch+".remote"); err == nil {
			f.RemoteName = strings.TrimSpace(out)
		}
		if out, err := s.git(ctx, f.Path, gitTimeout,
			"config", "--get", "branch."+f.Branch+".merge"); err == nil {
			f.UpstreamBranch = strings.TrimPrefix(strings.TrimSpace(out), "refs/heads/")
		}
	}

	s.readStatus(ctx, f)
	if out, err := s.git(ctx, f.Path, gitTimeout, "stash", "list"); err == nil {
		f.Stash = countLines(out)
	}
	f.InProgress = inProgress(gitPath)
	f.CustomHook, f.HookDetail = s.customHooks(ctx, f, gitPath)
	f.CustomFilter, f.FilterDetail = s.customFilters(ctx, f)
	f.NeedsLFS = needsLFS(f.Path)

	// Fetch only where identity is already trusted: single HTTPS
	// github.com remote with an upstream. Fetch updates remote refs
	// only; working files are never touched by a scan.
	if len(f.Remotes) == 1 && f.RemoteHost == "github.com" &&
		f.RemoteScheme == "https" && f.Upstream != "" && !f.UpstreamGone {
		_, err := s.Git.Run(ctx, gitx.Options{
			Dir: f.Path, Timeout: fetchTimeout, Stall: fetchStall,
		}, "fetch", "--progress", remote)
		if err != nil {
			f.FetchErr = err.Error()
		} else {
			f.FetchOK = true
		}
	}
	if f.Upstream != "" && !f.UpstreamGone && f.HeadSHA != "" {
		if out, err := s.git(ctx, f.Path, gitTimeout, "rev-parse", "@{upstream}"); err == nil {
			f.RemoteSHA = strings.TrimSpace(out)
		}
		if out, err := s.git(ctx, f.Path, gitTimeout,
			"rev-list", "--left-right", "--count", "HEAD...@{upstream}"); err == nil {
			fields := strings.Fields(out)
			if len(fields) == 2 {
				f.Ahead, _ = strconv.Atoi(fields[0])
				f.Behind, _ = strconv.Atoi(fields[1])
			}
		}
		if f.Ahead > 0 {
			if out, err := s.git(ctx, f.Path, gitTimeout,
				"log", "--pretty=format:%h %s", "@{upstream}..HEAD"); err == nil {
				for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
					if line = strings.TrimSpace(line); line != "" && len(f.Unpushed) < 20 {
						f.Unpushed = append(f.Unpushed, line)
					}
				}
			}
		}
		if f.Behind > 0 {
			if out, err := s.git(ctx, f.Path, gitTimeout,
				"diff", "--name-only", "-z", "HEAD..@{upstream}"); err == nil {
				f.IncomingFiles = splitNul(out)
			}
			if out, err := s.git(ctx, f.Path, gitTimeout,
				"ls-files", "--others", "--ignored", "--exclude-standard", "-z"); err == nil {
				f.IgnoredFiles = splitNul(out)
				if len(f.IgnoredFiles) > 5000 {
					f.IgnoredFiles = f.IgnoredFiles[:5000]
				}
			}
		}
	}
	return f
}

func isBare(path string) bool {
	for _, p := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Lstat(filepath.Join(path, p)); err != nil {
			return false
		}
	}
	return true
}

func inProgress(gitDir string) string {
	for _, c := range []struct{ file, label string }{
		{"MERGE_HEAD", "merge"},
		{"rebase-merge", "rebase"},
		{"rebase-apply", "rebase"},
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"index.lock", "a git lock file (another git program may be running, or an old lock was left behind)"},
	} {
		if _, err := os.Lstat(filepath.Join(gitDir, c.file)); err == nil {
			return c.label
		}
	}
	return ""
}

// customHooks checks the effective hooks path (local + global + system
// config) and .git/hooks. Default *.sample hooks never count.
func (s *Scanner) customHooks(ctx context.Context, f *Facts, gitDir string) (bool, string) {
	dirs := []string{filepath.Join(gitDir, "hooks")}
	if out, err := s.git(ctx, f.Path, gitTimeout, "config", "--get", "core.hooksPath"); err == nil {
		if p := strings.TrimSpace(out); p != "" {
			if !filepath.IsAbs(p) {
				p = filepath.Join(f.Path, p)
			}
			dirs = append(dirs, p)
		}
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || strings.HasSuffix(e.Name(), ".sample") {
				continue
			}
			return true, e.Name()
		}
	}
	return false, ""
}

// customFilters checks effective config for filter drivers. The lfs
// driver is expected when git-lfs is installed and is not "custom".
func (s *Scanner) customFilters(ctx context.Context, f *Facts) (bool, string) {
	out, err := s.git(ctx, f.Path, gitTimeout, "config", "--get-regexp", `^filter\.`)
	if err != nil {
		return false, ""
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		key, _, _ := strings.Cut(line, " ")
		parts := strings.Split(key, ".")
		if len(parts) >= 3 && parts[1] != "lfs" {
			return true, parts[1]
		}
		if len(parts) >= 3 && parts[1] == "lfs" && !s.LFSInstalled {
			f.NeedsLFS = true
		}
	}
	return false, ""
}

func needsLFS(repoPath string) bool {
	data, err := os.ReadFile(filepath.Join(repoPath, ".gitattributes"))
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "filter=lfs")
}

func (s *Scanner) readStatus(ctx context.Context, f *Facts) {
	out, err := s.git(ctx, f.Path, gitTimeout,
		"status", "--porcelain=v2", "--untracked-files=normal", "-z")
	if err != nil {
		return
	}
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		line := entries[i]
		if line == "" {
			continue
		}
		switch line[0] {
		case '1', '2':
			// "1 XY ..." / "2 XY ... path" + extra NUL field for rename source
			fields := strings.SplitN(line, " ", 3)
			if len(fields) >= 2 && len(fields[1]) == 2 {
				if fields[1][0] != '.' {
					f.Staged++
				}
				if fields[1][1] != '.' {
					f.Modified++
				}
			}
			if line[0] == '2' {
				i++ // skip original path field
			}
		case 'u':
			f.Unmerged++
		case '?':
			f.Untracked++
			f.UntrackedFiles = append(f.UntrackedFiles, strings.TrimPrefix(line, "? "))
		}
	}
}

func countLines(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func splitNul(s string) []string {
	var out []string
	for _, p := range strings.Split(s, "\x00") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
