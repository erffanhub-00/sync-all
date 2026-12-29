package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/erffanhub-00/sync-all/internal/gitx"
)

// File-size guards for committing. GitHub rejects files over 100 MB;
// sync-all warns well before that and refuses to tick near the limit.
const (
	LargeFileWarn  = 50 << 20
	LargeFileBlock = 95 << 20
	commitTimeout  = 5 * time.Minute
)

// FileChange is one changed file in the repo details screen.
type FileChange struct {
	Path      string
	OrigPath  string // rename/copy source, "" otherwise
	Index     byte   // staged status letter from git ('.', 'M', 'A', ...)
	Worktree  byte   // unstaged status letter
	Letter    string // display letter: M A D R C T U ?
	Added     int
	Deleted   int
	Binary    bool
	Untracked bool
	Unmerged  bool
	Submodule bool
	Sensitive bool // looks like a secret; never ticked by default
	Size      int64
	LargeWarn bool // > 50 MB
	TooLarge  bool // > 95 MB: cannot be ticked
	// LineEndingOnly: git reports the file changed but the diff is
	// empty (usually CRLF/LF normalization).
	LineEndingOnly bool
	ModeChange     bool // permission/mode change only
	Ticked         bool
	Tickable       bool
	Note           string // why not tickable / warnings, plain words
}

// Staged reports whether any part of the change is already in the index.
func (f *FileChange) Staged() bool { return f.Index != '.' && f.Index != '?' }

// BranchInfo is one local branch.
type BranchInfo struct {
	Name     string
	ShortSHA string
	Upstream string
	Current  bool
}

// CommitInfo is one history row.
type CommitInfo struct {
	SHA        string
	ShortSHA   string
	Subject    string
	Author     string
	When       string // relative, e.g. "2 hours ago"
	Unpushed   bool
	NoUpstream bool // unpushed because there is no upstream at all
}

// RepoDetail is everything the details screen shows for one repo.
type RepoDetail struct {
	Entry         *Entry // freshly gathered + classified
	Files         []FileChange
	Branches      []BranchInfo
	Snapshot      string // hash of HEAD/branch/status/index/untracked content
	GitHubChecked bool
	IdentityOK    bool   // user.name and user.email are configured
	LoadErr       string // plain explanation when files could not be read
}

// ReadOnlyReason is non-empty when the repo may only be viewed, never
// acted on (structural problems, fork/archived/disabled, own repo).
// Dirty/ahead/behind are NOT read-only: committing and pushing are the
// remedy, gated per action below.
func (d *RepoDetail) ReadOnlyReason() string {
	f := d.Entry.Facts
	switch {
	case f == nil:
		return "this repository is not on this computer yet"
	case f.TempLeftover, f.Symlink, f.NonGit, f.Bare, f.Worktree, f.CorruptGit, f.OwnRepo:
		return d.Entry.Reason
	case d.Entry.GH != nil && d.Entry.GH.Fork:
		return "this is a fork (your copy of someone else's repository); sync-all shows it but does not change it"
	case d.Entry.GH != nil && d.Entry.GH.Archived:
		return "this repository is archived on GitHub (read-only there)"
	case d.Entry.GH != nil && d.Entry.GH.Disabled:
		return "this repository is disabled on GitHub"
	}
	return ""
}

// CommitBlock explains why committing is disabled, or "" when allowed.
// Message/tick checks live in the UI and are rechecked at execution.
func (d *RepoDetail) CommitBlock() string {
	if r := d.ReadOnlyReason(); r != "" {
		return r
	}
	f := d.Entry.Facts
	switch {
	case f.InProgress != "":
		return "an unfinished git operation (" + f.InProgress + ") is still open; finish or cancel it yourself first"
	case f.Detached:
		return "this project is not on any branch right now (detached HEAD); switch to a branch first"
	case f.Unmerged > 0:
		return "there are unresolved conflicts; resolve them yourself first — sync-all never resolves conflicts"
	case !d.IdentityOK:
		return "git does not know your name/email yet, so it cannot sign commits; set them once yourself: git config --global user.name \"Your Name\" and git config --global user.email \"you@example.com\""
	}
	return ""
}

// PushBlock explains why pushing is disabled, or "" when allowed.
func (d *RepoDetail) PushBlock() string {
	if d.Entry.Status == StatusReadyPush && d.GitHubChecked && d.Entry.GH != nil {
		return ""
	}
	f := d.Entry.Facts
	switch {
	case !d.GitHubChecked:
		return "GitHub could not be checked, so sync-all cannot confirm this is your repository; fix the sign-in and scan again"
	case d.Entry.GH == nil:
		return "this repository is not one your GitHub account owns, so sync-all will not upload to it"
	case f.Dirty():
		return "you have unsaved local work here (" + f.LocalChanges() + "); commit the files you choose first — pushing never commits for you"
	case f.Ahead > 0 && f.Behind > 0:
		return "this project and GitHub have both moved on separately; sort it out manually — sync-all never merges or forces"
	case f.Behind > 0:
		return "GitHub has newer commits; pull first, then push"
	case f.Ahead == 0:
		return "nothing to upload: every commit here is already on GitHub"
	default:
		if d.Entry.Reason != "" {
			return d.Entry.Reason
		}
		return "this project is not in a state sync-all may push"
	}
}

// PullBlock explains why pulling is disabled, or "" when allowed.
func (d *RepoDetail) PullBlock() string {
	if d.Entry.Status == StatusReady && d.GitHubChecked && d.Entry.GH != nil {
		return ""
	}
	f := d.Entry.Facts
	switch {
	case !d.GitHubChecked:
		return "GitHub could not be checked, so sync-all cannot confirm this is your repository; fix the sign-in and scan again"
	case d.Entry.GH == nil:
		return "this repository is not one your GitHub account owns, so sync-all will not update it from GitHub"
	case f.Dirty():
		return "you have unsaved local work here (" + f.LocalChanges() + "); commit it first — pulling never overwrites local work"
	case f.Behind == 0 && f.Ahead > 0:
		return "nothing to download: this computer is ahead of GitHub; push instead"
	case f.Behind == 0:
		return "already up to date — nothing to download"
	default:
		if d.Entry.Reason != "" {
			return d.Entry.Reason
		}
		return "this project is not in a state sync-all may pull"
	}
}

// SwitchBlock explains why switching branches is disabled, or "".
func (d *RepoDetail) SwitchBlock() string {
	if r := d.ReadOnlyReason(); r != "" {
		return r
	}
	f := d.Entry.Facts
	switch {
	case f.InProgress != "":
		return "an unfinished git operation (" + f.InProgress + ") is still open; finish or cancel it yourself first"
	case f.Modified+f.Staged+f.Unmerged > 0:
		return "you have unsaved changes to tracked files; commit them first — sync-all never stashes or carries changes across branches"
	case len(d.Branches) < 2:
		return "there is no other local branch to switch to"
	}
	return ""
}

// SensitivePath reports whether a path looks like a secret that must
// never be committed by default.
func SensitivePath(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	switch {
	case strings.HasPrefix(base, ".env"):
		return true
	case strings.HasSuffix(base, ".pem"), strings.HasSuffix(base, ".key"):
		return true
	case strings.HasPrefix(base, "id_rsa"), strings.HasPrefix(base, "id_ed25519"),
		strings.HasPrefix(base, "id_ecdsa"), strings.HasPrefix(base, "id_dsa"):
		return true
	case strings.Contains(base, "credential"), strings.Contains(base, "secret"),
		strings.Contains(base, "token"):
		return true
	}
	return false
}

// LoadDetail gathers a fresh picture of one local repo for the details
// screen. It changes nothing except fetch updating remote-tracking refs
// (same rule as the scan).
func (s *Scanner) LoadDetail(ctx context.Context, entry *Entry, githubChecked bool) *RepoDetail {
	d := &RepoDetail{GitHubChecked: githubChecked}
	if entry.Facts == nil {
		d.Entry = entry
		d.LoadErr = "this repository is not on this computer yet; download it first"
		return d
	}
	fresh := s.gather(ctx, filepath.Dir(entry.Facts.Path), entry.Facts.Name)
	d.Entry = Classify(fresh, entry.GH, githubChecked, s.LFSInstalled)
	d.Entry.Duplicate = entry.Duplicate
	d.Entry.EligibleAll = entry.EligibleAll
	f := d.Entry.Facts
	if f.NonGit || f.Bare || f.CorruptGit || f.Symlink || f.TempLeftover {
		d.LoadErr = d.Entry.Reason
		return d
	}
	eng := &Engine{Git: s.Git}
	files, err := eng.changedFiles(ctx, f)
	if err != nil {
		d.LoadErr = "sync-all could not read the changed files (" + err.Error() + "). Nothing was changed."
	} else {
		d.Files = files
	}
	d.Branches = eng.branches(ctx, f)
	d.IdentityOK = eng.identityOK(ctx, f.Path)
	if snap, err := eng.snapshot(ctx, f); err == nil {
		d.Snapshot = snap
	}
	return d
}

func (e *Engine) git(ctx context.Context, dir string, args ...string) (string, error) {
	return e.Git.Run(ctx, gitx.Options{Dir: dir, Timeout: gitTimeout}, args...)
}

func (e *Engine) identityOK(ctx context.Context, dir string) bool {
	name, err1 := e.git(ctx, dir, "config", "--get", "user.name")
	mail, err2 := e.git(ctx, dir, "config", "--get", "user.email")
	return err1 == nil && err2 == nil &&
		strings.TrimSpace(name) != "" && strings.TrimSpace(mail) != ""
}

// changedFiles parses porcelain v2 -z status plus numstat. All path
// handling is NUL-separated, so spaces and unicode are safe.
func (e *Engine) changedFiles(ctx context.Context, f *Facts) ([]FileChange, error) {
	out, err := e.git(ctx, f.Path,
		"status", "--porcelain=v2", "--untracked-files=all", "-z")
	if err != nil {
		return nil, err
	}
	submodules := submodulePaths(f.Path)
	var files []FileChange
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		line := entries[i]
		if len(line) < 2 {
			continue
		}
		var fc FileChange
		switch line[0] {
		case '1':
			parts := strings.SplitN(line, " ", 9)
			if len(parts) < 9 {
				continue
			}
			fc.Index, fc.Worktree = parts[1][0], parts[1][1]
			fc.Submodule = strings.HasPrefix(parts[2], "S")
			fc.ModeChange = parts[3] != parts[5]
			fc.Path = parts[8]
		case '2':
			parts := strings.SplitN(line, " ", 10)
			if len(parts) < 10 {
				continue
			}
			fc.Index, fc.Worktree = parts[1][0], parts[1][1]
			fc.Submodule = strings.HasPrefix(parts[2], "S")
			fc.ModeChange = parts[3] != parts[5]
			fc.Path = parts[9]
			if i+1 < len(entries) {
				i++
				fc.OrigPath = entries[i]
			}
		case 'u':
			parts := strings.SplitN(line, " ", 11)
			if len(parts) < 11 {
				continue
			}
			fc.Index, fc.Worktree = parts[1][0], parts[1][1]
			fc.Submodule = strings.HasPrefix(parts[2], "S")
			fc.Path = parts[10]
			fc.Unmerged = true
		case '?':
			fc.Index, fc.Worktree = '?', '?'
			fc.Path = strings.TrimPrefix(line, "? ")
			fc.Untracked = true
		default:
			continue
		}
		if submodules[fc.Path] {
			fc.Submodule = true
		}
		files = append(files, fc)
	}

	stats := e.numstat(ctx, f)
	for i := range files {
		fc := &files[i]
		if st, ok := stats[fc.Path]; ok {
			fc.Added, fc.Deleted, fc.Binary = st.added, st.deleted, st.binary
		}
		if info, err := os.Lstat(filepath.Join(f.Path, filepath.FromSlash(fc.Path))); err == nil && !info.IsDir() {
			fc.Size = info.Size()
		}
		if fc.Untracked && !fc.Submodule {
			fc.Added, fc.Binary = countUntrackedLines(filepath.Join(f.Path, filepath.FromSlash(fc.Path)), fc.Size)
		}
		fc.Sensitive = SensitivePath(fc.Path)
		fc.LargeWarn = fc.Size > LargeFileWarn
		fc.TooLarge = fc.Size > LargeFileBlock
		fc.Letter = displayLetter(fc)
		// A tracked modification with an empty diff (no numstat row,
		// or 0/0) and no mode change is a line-ending-only change:
		// git normalized CRLF/LF, the content itself did not change.
		if !fc.Untracked && !fc.Binary && !fc.ModeChange &&
			fc.Added == 0 && fc.Deleted == 0 &&
			(fc.Index == 'M' || fc.Worktree == 'M') {
			fc.LineEndingOnly = true
		}
		// Tick rules: default tick everything committable except
		// sensitive files; never tick unmerged/submodule/too-large.
		switch {
		case fc.Unmerged:
			fc.Note = "unresolved conflict — resolve it yourself first"
		case fc.Submodule:
			fc.Note = "submodule — update it inside its own project; sync-all does not commit submodules"
		case fc.TooLarge:
			fc.Note = fmt.Sprintf("too large to commit safely (%.0f MB; GitHub rejects files over 100 MB)", float64(fc.Size)/(1<<20))
		default:
			fc.Tickable = true
			fc.Ticked = !fc.Sensitive
		}
		var notes []string
		if fc.Note != "" {
			notes = append(notes, fc.Note)
		}
		if fc.Sensitive {
			notes = append(notes, "looks like a secret — left unticked; tick it yourself only if you are sure")
		}
		if fc.LargeWarn && !fc.TooLarge {
			notes = append(notes, fmt.Sprintf("large file (%.0f MB)", float64(fc.Size)/(1<<20)))
		}
		if fc.LineEndingOnly {
			notes = append(notes, "line endings only — the content did not change")
		}
		if fc.ModeChange && fc.Added == 0 && fc.Deleted == 0 && !fc.Binary {
			notes = append(notes, "file permission/mode change only")
		}
		if fc.Binary {
			notes = append(notes, "binary file")
		}
		fc.Note = strings.Join(notes, "; ")
	}
	sort.SliceStable(files, func(i, j int) bool {
		return strings.ToLower(files[i].Path) < strings.ToLower(files[j].Path)
	})
	return files, nil
}

func displayLetter(fc *FileChange) string {
	switch {
	case fc.Unmerged:
		return "U"
	case fc.Untracked:
		return "?"
	case fc.Index != '.':
		return string(fc.Index)
	default:
		return string(fc.Worktree)
	}
}

type numstatEntry struct {
	added, deleted int
	binary         bool
}

// numstat returns per-path +/- counts against HEAD (or, before the
// first commit, staged + unstaged combined).
func (e *Engine) numstat(ctx context.Context, f *Facts) map[string]numstatEntry {
	out := map[string]numstatEntry{}
	merge := func(args ...string) {
		s, err := e.git(ctx, f.Path, args...)
		if err != nil {
			return
		}
		for path, st := range parseNumstat(s) {
			cur := out[path]
			cur.added += st.added
			cur.deleted += st.deleted
			cur.binary = cur.binary || st.binary
			out[path] = cur
		}
	}
	if f.HeadSHA != "" {
		merge("diff", "--numstat", "-z", "HEAD", "--")
	} else {
		merge("diff", "--numstat", "-z", "--cached", "--")
		merge("diff", "--numstat", "-z", "--")
	}
	return out
}

// parseNumstat parses `git diff --numstat -z` output. Rename records
// are "added<TAB>deleted<TAB>" NUL orig NUL new NUL.
func parseNumstat(s string) map[string]numstatEntry {
	out := map[string]numstatEntry{}
	tokens := strings.Split(s, "\x00")
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "" {
			continue
		}
		parts := strings.SplitN(tok, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		var st numstatEntry
		if parts[0] == "-" || parts[1] == "-" {
			st.binary = true
		} else {
			st.added, _ = strconv.Atoi(parts[0])
			st.deleted, _ = strconv.Atoi(parts[1])
		}
		path := parts[2]
		if path == "" { // rename: next two tokens are orig and new
			if i+2 >= len(tokens) {
				break
			}
			path = tokens[i+2]
			i += 2
		}
		out[path] = st
	}
	return out
}

// countUntrackedLines counts lines of a new file for the +/- display.
// Large files are not read; binary files report no line count.
func countUntrackedLines(path string, size int64) (int, bool) {
	if size > LargeFileWarn {
		return 0, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	probe := data
	if len(probe) > 8192 {
		probe = probe[:8192]
	}
	for _, b := range probe {
		if b == 0 {
			return 0, true
		}
	}
	if len(data) == 0 {
		return 0, false
	}
	n := strings.Count(string(data), "\n")
	if data[len(data)-1] != '\n' {
		n++
	}
	return n, false
}

// submodulePaths reads .gitmodules for declared submodule paths.
func submodulePaths(repoPath string) map[string]bool {
	out := map[string]bool{}
	data, err := os.ReadFile(filepath.Join(repoPath, ".gitmodules"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "path") {
			if _, v, ok := strings.Cut(line, "="); ok {
				out[strings.TrimSpace(v)] = true
			}
		}
	}
	return out
}

func (e *Engine) branches(ctx context.Context, f *Facts) []BranchInfo {
	out, err := e.git(ctx, f.Path, "for-each-ref",
		"--format=%(refname:short)%09%(objectname:short)%09%(upstream:short)",
		"refs/heads")
	if err != nil {
		return nil
	}
	var branches []BranchInfo
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		b := BranchInfo{Name: parts[0], Current: parts[0] == f.Branch}
		if len(parts) > 1 {
			b.ShortSHA = parts[1]
		}
		if len(parts) > 2 {
			b.Upstream = parts[2]
		}
		branches = append(branches, b)
	}
	return branches
}

// History returns the last 50 commits, marking unpushed ones.
func (e *Engine) History(ctx context.Context, f *Facts) ([]CommitInfo, error) {
	if f.HeadSHA == "" {
		return nil, nil // no commits yet
	}
	out, err := e.git(ctx, f.Path, "log", "-n", "50", "--date=relative",
		"--pretty=format:%H%x1f%h%x1f%s%x1f%an%x1f%ar%x1e")
	if err != nil {
		return nil, err
	}
	unpushed := map[string]bool{}
	noUpstream := f.Upstream == "" || f.UpstreamGone
	if !noUpstream {
		if s, err := e.git(ctx, f.Path, "rev-list", "@{upstream}..HEAD"); err == nil {
			for _, sha := range strings.Split(strings.TrimSpace(s), "\n") {
				if sha = strings.TrimSpace(sha); sha != "" {
					unpushed[sha] = true
				}
			}
		}
	}
	var commits []CommitInfo
	for _, rec := range strings.Split(out, "\x1e") {
		rec = strings.Trim(rec, "\n")
		if rec == "" {
			continue
		}
		parts := strings.Split(rec, "\x1f")
		if len(parts) < 5 {
			continue
		}
		c := CommitInfo{SHA: parts[0], ShortSHA: parts[1], Subject: parts[2],
			Author: parts[3], When: parts[4]}
		if noUpstream {
			c.Unpushed, c.NoUpstream = true, true
		} else if unpushed[c.SHA] {
			c.Unpushed = true
		}
		commits = append(commits, c)
	}
	return commits, nil
}

// Diff returns a capped, plain-text diff preview for one changed file.
func (e *Engine) Diff(ctx context.Context, f *Facts, fc FileChange) string {
	var b strings.Builder
	if fc.Sensitive {
		b.WriteString("⚠ This file looks like a secret. Its content is shown only here, on your screen.\n\n")
	}
	if fc.Submodule {
		b.WriteString("Submodule: sync-all does not show or commit submodule changes.\nUpdate it inside its own project folder.")
		return b.String()
	}
	if fc.Binary {
		b.WriteString("Binary file — no text diff to show.")
		return b.String()
	}
	if fc.Untracked {
		data, err := os.ReadFile(filepath.Join(f.Path, filepath.FromSlash(fc.Path)))
		if err != nil {
			return "Could not read this new file: " + err.Error()
		}
		if int64(len(data)) > 64<<10 {
			data = data[:64<<10]
			defer func() { b.WriteString("\n… preview cut off (file is large)") }()
		}
		for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
			b.WriteString("+ " + line + "\n")
		}
		return capLines(b.String(), 300)
	}
	paths := []string{fc.Path}
	if fc.OrigPath != "" {
		paths = []string{fc.OrigPath, fc.Path}
	}
	var diff string
	if f.HeadSHA != "" {
		diff, _ = e.git(ctx, f.Path, append([]string{"diff", "--no-color", "HEAD", "--"}, paths...)...)
	} else {
		staged, _ := e.git(ctx, f.Path, append([]string{"diff", "--no-color", "--cached", "--"}, paths...)...)
		work, _ := e.git(ctx, f.Path, append([]string{"diff", "--no-color", "--"}, paths...)...)
		diff = staged + work
	}
	if strings.TrimSpace(diff) == "" {
		if fc.LineEndingOnly {
			b.WriteString("No content difference — only line endings changed (for example CRLF vs LF).")
		} else {
			b.WriteString("No text difference to show for this file.")
		}
		return b.String()
	}
	b.WriteString(diff)
	return capLines(b.String(), 300)
}

func capLines(s string, max int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > max {
		lines = append(lines[:max], fmt.Sprintf("… preview cut off (%d more lines)", len(lines)-max))
	}
	return strings.Join(lines, "\n")
}

// snapshot hashes everything an action depends on: HEAD, branch,
// status, index contents, tracked diff and untracked file contents.
// If anything changed externally since the plan was shown, the hash
// differs and execution cancels instead of acting on stale facts.
func (e *Engine) snapshot(ctx context.Context, f *Facts) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "head=%s\nbranch=%s\nupstream=%s\n", f.HeadSHA, f.Branch, f.Upstream)
	status, err := e.git(ctx, f.Path, "status", "--porcelain=v2", "--untracked-files=all", "-z")
	if err != nil {
		return "", err
	}
	h.Write([]byte(status))
	if idx, err := e.git(ctx, f.Path, "ls-files", "-s", "-z"); err == nil {
		h.Write([]byte(idx))
	}
	if f.HeadSHA != "" {
		if diff, err := e.git(ctx, f.Path, "diff", "--binary", "HEAD", "--"); err == nil {
			h.Write([]byte(diff))
		}
	}
	// Untracked contents: a same-status content swap must be caught.
	for _, entry := range strings.Split(status, "\x00") {
		if !strings.HasPrefix(entry, "? ") {
			continue
		}
		p := strings.TrimPrefix(entry, "? ")
		full := filepath.Join(f.Path, filepath.FromSlash(p))
		info, err := os.Lstat(full)
		if err != nil {
			fmt.Fprintf(h, "untracked %s missing\n", p)
			continue
		}
		fmt.Fprintf(h, "untracked %s %d %d\n", p, info.Size(), info.ModTime().UnixNano())
		if info.Mode().IsRegular() && info.Size() <= LargeFileBlock {
			if fh, err := os.Open(full); err == nil {
				io.Copy(h, fh)
				fh.Close()
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// stagedPaths returns the set of paths currently in the index that
// differ from HEAD (or all staged paths before the first commit).
func (e *Engine) stagedPaths(ctx context.Context, f *Facts) (map[string]bool, error) {
	args := []string{"diff", "--cached", "--name-only", "-z"}
	if f.HeadSHA != "" {
		args = append(args, "HEAD")
	}
	args = append(args, "--")
	out, err := e.git(ctx, f.Path, args...)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, p := range splitNul(out) {
		set[p] = true
	}
	return set, nil
}

// Commit stages exactly the ticked files and commits them with the
// user's message. Hooks and signing config are respected, never
// bypassed. Commit and push are always separate confirmations.
func (e *Engine) Commit(ctx context.Context, entry *Entry, snapshot string,
	ticked []FileChange, message string) Result {

	f := entry.Facts
	res := Result{Name: f.Name, Action: "commit", Before: shortSHA(f.HeadSHA)}
	fail := func(format string, args ...any) Result {
		res.Detail = fmt.Sprintf(format, args...)
		return res
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return fail("Cancelled — nothing was committed. The commit message is empty; write a short message first.")
	}
	if len(ticked) == 0 {
		return fail("Cancelled — nothing was committed. No files are ticked; tick at least one file first.")
	}
	for _, fc := range ticked {
		if !fc.Tickable || fc.Unmerged || fc.Submodule || fc.TooLarge {
			return fail("Cancelled — nothing was committed. %s cannot be committed by sync-all (%s). Untick it and try again.", fc.Path, fc.Note)
		}
	}
	if f.Detached || f.InProgress != "" || f.Unmerged > 0 {
		return fail("Cancelled — nothing was committed. This project is not in a state where sync-all may commit (detached HEAD, unfinished operation or unresolved conflicts). Fix that yourself first, then scan again.")
	}
	if !e.identityOK(ctx, f.Path) {
		return fail("Cancelled — nothing was committed. Git does not know your name/email yet, so it cannot sign commits, and sync-all never invents an identity. What to do: run git config --global user.name \"Your Name\" and git config --global user.email \"you@example.com\" once yourself, then try again.")
	}
	// External-change guard: the repo must match the confirmed plan.
	if snapshot != "" {
		now, err := e.snapshot(ctx, f)
		if err != nil || now != snapshot {
			return fail("Cancelled — nothing was committed. This project changed outside sync-all after you saw the plan, so the plan is out of date. Open Repo details again to see the fresh state.")
		}
	}

	want := map[string]bool{}
	var stagePaths []string
	for _, fc := range ticked {
		want[fc.Path] = true
		stagePaths = append(stagePaths, fc.Path)
		if fc.OrigPath != "" {
			stagePaths = append(stagePaths, fc.OrigPath)
		}
	}
	// Unstage anything staged that is not ticked, so the index becomes
	// exactly the ticked set. Worktree files are never touched.
	staged, err := e.stagedPaths(ctx, f)
	if err != nil {
		res.Raw = rawOf(err)
		return fail("Cancelled — nothing was committed. Sync-all could not read which files are ready to commit (%s). Scan again to see the fresh state.", err)
	}
	var unstage []string
	for p := range staged {
		if !want[p] {
			unstage = append(unstage, p)
		}
	}
	sort.Strings(unstage)
	if len(unstage) > 0 {
		if err := e.unstage(ctx, f, unstage); err != nil {
			res.Raw = rawOf(err)
			return fail("Cancelled — nothing was committed. Sync-all could not unstage the unticked files (%s), so it stopped instead of committing the wrong set. Open Repo details to see the real state.", err)
		}
	}
	if err := e.runChunked(ctx, f.Path, []string{"add", "-A", "--"}, stagePaths); err != nil {
		res.Raw = rawOf(err)
		return fail("Cancelled — nothing was committed. Staging the ticked files failed (%s), so sync-all stopped instead of committing a partial set. Open Repo details to see the real state; no files were deleted.", err)
	}
	// Verify the index is exactly the confirmed set before committing.
	nowStaged, err := e.stagedPaths(ctx, f)
	if err != nil || !sameSet(nowStaged, want) {
		return fail("Cancelled — nothing was committed. The set of files ready to commit does not match the plan you confirmed (something changed in between), so sync-all stopped. Open Repo details to see the real state.")
	}

	if _, err := e.Git.Run(ctx, gitx.Options{Dir: f.Path, Timeout: commitTimeout},
		"commit", "-m", message); err != nil {
		res.Raw = rawOf(err)
		return fail("%s", plainCommitError(err))
	}

	head, err := e.git(ctx, f.Path, "rev-parse", "HEAD")
	head = strings.TrimSpace(head)
	if err != nil || head == "" || head == f.HeadSHA {
		return fail("The commit command ran, but the safety check afterwards could not confirm a new commit. Nothing was undone automatically — open Repo details and History to see the real state.")
	}
	committed, err := e.committedPaths(ctx, f.Path, head)
	if err != nil || !sameSet(committed, want) {
		res.After = shortSHA(head)
		return fail("Committed as %s, but the safety check found the committed file set differs from the plan. Nothing was undone automatically — check History to see exactly what was committed.", res.After)
	}
	res.OK = true
	res.After = shortSHA(head)
	res.Commits = 1
	res.Detail = fmt.Sprintf("committed and verified: %s (%d file(s), message %q). Pushing is a separate step — use Push when you are ready.",
		res.After, len(ticked), firstLine(message))
	return res
}

func firstLine(s string) string {
	if i := strings.Index(s, "\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// plainCommitError translates commit failures: hooks, signing, identity.
func plainCommitError(err error) string {
	raw := strings.ToLower(rawOf(err) + " " + err.Error())
	switch {
	case strings.Contains(raw, "gpg") || strings.Contains(raw, "signing") ||
		strings.Contains(raw, "secret key"):
		return fmt.Sprintf("Commit failed: git could not sign the commit (%s). Nothing was committed, and sync-all never disables signing for you. What to do: check your signing setup (commit.gpgsign / user.signingkey), then try again. The ticked files are still staged.", err)
	case strings.Contains(raw, "hook") || strings.Contains(raw, "pre-commit") ||
		strings.Contains(raw, "commit-msg"):
		return fmt.Sprintf("Commit stopped by a git hook in this project (%s). Nothing was committed — hooks always run and sync-all never bypasses them. What to do: fix what the hook reported (see raw output), then try again. The ticked files are still staged.", err)
	case strings.Contains(raw, "nothing to commit") || strings.Contains(raw, "no changes added"):
		return "Commit cancelled: git says there is nothing to commit — the ticked files may have become identical to the last commit (for example line endings normalized). Nothing was committed. Open Repo details to see the fresh state."
	default:
		return fmt.Sprintf("Commit failed (%s). Nothing was committed and no files were deleted. Open Repo details to see the real state; the ticked files may still be staged.", err)
	}
}

func (e *Engine) unstage(ctx context.Context, f *Facts, paths []string) error {
	if f.HeadSHA == "" {
		// Before the first commit there is no HEAD to restore from;
		// removing from the index keeps the worktree file untouched.
		return e.runChunked(ctx, f.Path, []string{"rm", "--cached", "-q", "--"}, paths)
	}
	return e.runChunked(ctx, f.Path, []string{"restore", "--staged", "--"}, paths)
}

// runChunked runs a git command over many paths in bounded chunks.
func (e *Engine) runChunked(ctx context.Context, dir string, base, paths []string) error {
	const chunk = 200
	for i := 0; i < len(paths); i += chunk {
		end := min(i+chunk, len(paths))
		args := append(append([]string{}, base...), paths[i:end]...)
		if _, err := e.git(ctx, dir, args...); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) committedPaths(ctx context.Context, dir, sha string) (map[string]bool, error) {
	out, err := e.git(ctx, dir, "diff-tree", "--no-commit-id", "--name-only", "-z", "-r", "--root", sha)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, p := range splitNul(out) {
		set[p] = true
	}
	return set, nil
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// SwitchBranch switches to an existing local branch. Only with a clean
// tracked tree; untracked files stay, and git itself refuses safely if
// one would be overwritten. Never stashes, never creates/deletes.
func (e *Engine) SwitchBranch(ctx context.Context, entry *Entry, snapshot, target string) Result {
	f := entry.Facts
	res := Result{Name: f.Name, Action: "switch", Before: shortSHA(f.HeadSHA)}
	fail := func(format string, args ...any) Result {
		res.Detail = fmt.Sprintf(format, args...)
		return res
	}
	if target == "" || target == f.Branch {
		return fail("Cancelled — nothing was changed. That is already the current branch.")
	}
	if f.InProgress != "" || f.Modified+f.Staged+f.Unmerged > 0 {
		return fail("Cancelled — nothing was changed. You have unsaved changes to tracked files (or an unfinished operation); commit them first. Sync-all never stashes or carries changes across branches.")
	}
	// Target must be an existing local branch.
	found := false
	for _, b := range e.branches(ctx, f) {
		if b.Name == target {
			found = true
		}
	}
	if !found {
		return fail("Cancelled — nothing was changed. Branch %s does not exist locally anymore. Scan again to see the fresh branch list.", target)
	}
	if snapshot != "" {
		now, err := e.snapshot(ctx, f)
		if err != nil || now != snapshot {
			return fail("Cancelled — nothing was changed. This project changed outside sync-all after you saw the plan, so the plan is out of date. Open Repo details again to see the fresh state.")
		}
	}
	if _, err := e.git(ctx, f.Path, "switch", target); err != nil {
		res.Raw = rawOf(err)
		raw := strings.ToLower(rawOf(err) + " " + err.Error())
		if strings.Contains(raw, "untracked") || strings.Contains(raw, "would be overwritten") {
			return fail("Switch refused by git: an untracked file here would be overwritten by branch %s. Nothing was changed and no file was deleted. What to do: move or rename that untracked file yourself, then try again.", target)
		}
		return fail("Switch failed (%s). Nothing was changed and no files were deleted. Open Repo details to see the real state.", err)
	}
	out, err := e.git(ctx, f.Path, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || strings.TrimSpace(out) != target {
		return fail("The switch ran, but the safety check afterwards could not confirm branch %s is current. Nothing was undone automatically — open Repo details to see the real state.", target)
	}
	if head, err := e.git(ctx, f.Path, "rev-parse", "HEAD"); err == nil {
		res.After = shortSHA(strings.TrimSpace(head))
	}
	res.OK = true
	res.Detail = fmt.Sprintf("switched and verified: now on branch %s (%s)", target, res.After)
	return res
}
