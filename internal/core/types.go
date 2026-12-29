// Package core holds sync-all's scanner, classifier, GitHub client and
// sync engine. The rule everywhere: when in doubt, block and report —
// never guess, never force.
package core

import "strings"

// Status is the final classification of one entry.
type Status int

const (
	StatusReady     Status = iota // clean, behind only: safe to pull
	StatusUpToDate                // nothing to do
	StatusBlocked                 // known problem; never touched automatically
	StatusUnknown                 // could not determine; treated as blocked
	StatusNotCloned               // on GitHub, not on disk; clone candidate
	StatusLocalOnly               // on disk, not among owned GitHub repos
	StatusReadyPush               // clean, ahead only: safe to push
)

func (s Status) String() string {
	switch s {
	case StatusReady:
		return "ready"
	case StatusUpToDate:
		return "up to date"
	case StatusBlocked:
		return "blocked"
	case StatusUnknown:
		return "unknown"
	case StatusNotCloned:
		return "not cloned"
	case StatusLocalOnly:
		return "local only"
	case StatusReadyPush:
		return "ready to push"
	}
	return "?"
}

// Facts are everything the scanner learned about one folder, before any
// judgement. Classification is a pure function of Facts + GitHub info.
type Facts struct {
	Name string // folder name
	Path string

	IsDir        bool
	Symlink      bool // symlink / junction / reparse point
	NonGit       bool // folder exists, no .git
	Bare         bool
	Worktree     bool // .git is a file (worktree or submodule)
	CorruptGit   bool
	TempLeftover bool // .sync-all-tmp-* from an interrupted clone

	Remotes      []string
	RemoteURL    string // origin URL as configured
	RemoteHost   string
	RemoteScheme string // https, ssh, other
	Owner        string // normalized, lower case
	Repo         string // normalized, lower case

	Branch         string
	Detached       bool
	Upstream       string // e.g. origin/main
	UpstreamBranch string // branch name on the remote, e.g. main
	RemoteName     string // remote the upstream belongs to, e.g. origin
	UpstreamGone   bool
	Unpushed       []string // "abc1234 subject" lines, newest first, capped
	HeadSHA        string
	RemoteSHA      string // upstream SHA after fetch
	Ahead          int
	Behind         int
	FetchOK        bool
	FetchErr       string

	Modified  int
	Staged    int
	Untracked int
	Unmerged  int
	Stash     int

	InProgress   string // "merge", "rebase", "cherry-pick", "index.lock"
	CustomHook   bool
	HookDetail   string
	CustomFilter bool
	FilterDetail string
	NeedsLFS     bool
	OwnRepo      bool // the tool itself lives in this repo

	UntrackedFiles []string
	IncomingFiles  []string // files the pull would touch
	IgnoredFiles   []string
}

func (f *Facts) Dirty() bool {
	return f.Modified+f.Staged+f.Untracked+f.Unmerged > 0
}

// LocalChanges renders the dirty counts, e.g. "3 modified, 1 staged".
func (f *Facts) LocalChanges() string {
	var parts []string
	add := func(n int, label string) {
		if n > 0 {
			parts = append(parts, itoa(n)+" "+label)
		}
	}
	add(f.Modified, "changed file(s) not committed yet")
	add(f.Staged, "file(s) ready to commit (staged)")
	add(f.Untracked, "new file(s) git does not track yet")
	add(f.Unmerged, "unresolved conflict(s)")
	return strings.Join(parts, "; ")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// GHRepo is one owned repository from the GitHub API.
type GHRepo struct {
	Name          string
	Owner         string
	Private       bool
	Fork          bool
	Archived      bool
	Disabled      bool
	SizeKB        int64
	DefaultBranch string
}

// Empty reports a repository with no commits yet.
func (g *GHRepo) Empty() bool { return g.SizeKB == 0 && g.DefaultBranch == "" }

// Entry is one row of the report: a local folder, a missing repo, or both.
type Entry struct {
	Facts  *Facts  // nil for not-cloned repos
	GH     *GHRepo // nil when GitHub was not checked / not owned
	Status Status
	Reason string // why blocked/unknown, exact and plain
	Hint   string // how the user can fix it
	// EligibleAll is false for entries that may be pulled one-by-one but
	// must not join Sync all / Pull all (duplicates).
	EligibleAll bool
	Duplicate   bool
}

func (e *Entry) Name() string {
	if e.Facts != nil {
		return e.Facts.Name
	}
	return e.GH.Name
}

// Key is the normalized owner/repo identity, or "" when unknown.
func (e *Entry) Key() string {
	if e.Facts != nil && e.Facts.Owner != "" {
		return e.Facts.Owner + "/" + e.Facts.Repo
	}
	if e.GH != nil {
		return strings.ToLower(e.GH.Owner) + "/" + strings.ToLower(e.GH.Name)
	}
	return ""
}

// Report is the full result of one scan.
type Report struct {
	Workspace  string
	Account    string // GitHub login, "" when not checked
	GitHubOK   bool
	GitHubNote string // why GitHub was not checked, when applicable
	Entries    []*Entry
	Leftovers  []string // interrupted clone temp folders
}

func (r *Report) ByStatus(s Status) []*Entry {
	var out []*Entry
	for _, e := range r.Entries {
		if e.Status == s {
			out = append(out, e)
		}
	}
	return out
}

func (r *Report) Ready() []*Entry     { return r.ByStatus(StatusReady) }
func (r *Report) ReadyPush() []*Entry { return r.ByStatus(StatusReadyPush) }
func (r *Report) NotCloned() []*Entry { return r.ByStatus(StatusNotCloned) }
