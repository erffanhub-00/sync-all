package core

import (
	"fmt"
	"regexp"
	"strings"
)

// NormalizeRemote parses a git remote URL in https, ssh:// or scp-like
// form and returns host, scheme and lower-case owner/repo identity.
// ok is false when the URL cannot be understood — callers must block,
// never guess.
func NormalizeRemote(raw string) (host, scheme, owner, repo string, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", "", "", false
	}
	var path string
	if i := strings.Index(s, "://"); i >= 0 {
		scheme = strings.ToLower(s[:i])
		rest := s[i+3:]
		// Strip userinfo (may contain a credential; never keep it).
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			rest = rest[at+1:]
		}
		slash := strings.Index(rest, "/")
		if slash < 0 {
			return "", "", "", "", false
		}
		host = strings.ToLower(rest[:slash])
		if colon := strings.Index(host, ":"); colon >= 0 {
			host = host[:colon] // drop port
		}
		path = rest[slash+1:]
	} else if m := scpRe.FindStringSubmatch(s); m != nil {
		scheme = "ssh"
		host = strings.ToLower(m[1])
		path = m[2]
	} else {
		return "", "", "", "", false
	}
	if scheme == "git+ssh" {
		scheme = "ssh"
	}
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return host, scheme, "", "", false
	}
	if !plainName(parts[0]) || !plainName(parts[1]) {
		return host, scheme, "", "", false
	}
	return host, scheme, strings.ToLower(parts[0]), strings.ToLower(parts[1]), true
}

var scpRe = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.+)$`)
var nameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func plainName(s string) bool {
	return nameRe.MatchString(s) && s != "." && s != ".."
}

// Classify decides the status of one local folder. gh may be nil (GitHub
// not checked, or repo not owned). lfsInstalled reflects git-lfs presence.
// The order matters: structural problems first, then identity, then
// working-tree state, then ahead/behind. Only clean + behind-only is Ready.
func Classify(f *Facts, gh *GHRepo, githubChecked, lfsInstalled bool) *Entry {
	e := &Entry{Facts: f, GH: gh, EligibleAll: true}
	block := func(reason, hint string) *Entry {
		e.Status, e.Reason, e.Hint = StatusBlocked, reason, hint
		return e
	}
	unknown := func(reason, hint string) *Entry {
		e.Status, e.Reason, e.Hint = StatusUnknown, reason, hint
		return e
	}

	switch {
	case f.TempLeftover:
		return block("leftover temp folder from an interrupted clone",
			"check it, then delete it yourself if nothing is needed")
	case f.Symlink:
		return block("symlink / junction; not followed",
			"sync the real folder instead")
	case f.NonGit:
		return block("folder exists but is not a git repository",
			"move or rename it yourself if a clone should go here")
	case f.Bare:
		return block("bare repository", "bare repos are not synced")
	case f.Worktree:
		return block("worktree or submodule (.git is a file)",
			"sync it through its main repository")
	case f.CorruptGit:
		return block("git repository is unreadable / corrupt",
			"inspect it manually; nothing was touched")
	case f.OwnRepo:
		return block("this is sync-all itself",
			"update it manually; a running exe cannot replace itself on Windows")
	case len(f.Remotes) == 0:
		return block("no git remote configured", "add an origin remote yourself")
	case len(f.Remotes) > 1:
		return block(fmt.Sprintf("multiple remotes (%s)", strings.Join(f.Remotes, ", ")),
			"v1 syncs single-remote repos only")
	case f.Owner == "":
		return unknown("remote URL could not be identified",
			"check the origin URL; it was not guessed")
	case f.RemoteHost != "github.com":
		return block("remote is not github.com ("+f.RemoteHost+")",
			"v1 syncs GitHub HTTPS repos only")
	case f.RemoteScheme != "https":
		return block("remote uses "+f.RemoteScheme+", not HTTPS",
			"switch origin to the HTTPS URL to sync it here")
	}

	if gh != nil {
		switch {
		case gh.Archived:
			return block("archived on GitHub (display only)", "unarchive it on GitHub to sync")
		case gh.Fork:
			return block("fork (display only in v1)", "sync forks manually")
		case gh.Disabled:
			return unknown("repository is disabled on GitHub", "check it on GitHub")
		case gh.Empty():
			return unknown("repository is empty on GitHub (no commits)", "push a first commit")
		}
	} else if githubChecked {
		// On disk, https github.com, but not among owned repos.
		e.Status = StatusLocalOnly
		e.Reason = "not among your owned GitHub repositories"
		return e
	}

	switch {
	case f.InProgress != "":
		return block(f.InProgress+" in progress",
			"finish or abort it yourself, then rescan")
	case f.CustomHook:
		return block("custom git hook ("+f.HookDetail+")",
			"repos with custom hooks are not auto-synced")
	case f.CustomFilter:
		return block("custom git filter ("+f.FilterDetail+")",
			"repos with custom filters are not auto-synced")
	case f.NeedsLFS && !lfsInstalled:
		return block("needs Git LFS but git-lfs is not installed",
			"install git-lfs, then rescan")
	case f.Detached:
		return block("detached HEAD (not on a branch)",
			"check out a branch yourself")
	case f.Upstream == "":
		return block("branch "+f.Branch+" has no upstream",
			"set an upstream yourself (git branch --set-upstream-to)")
	case f.UpstreamGone:
		return block("upstream branch "+f.Upstream+" no longer exists",
			"check whether the branch was deleted or renamed")
	case f.Dirty():
		reason := "local changes: " + f.LocalChanges()
		if c := collision(f); c != "" {
			reason += "; untracked file would be overwritten: " + c
		}
		return block(reason, "commit, stash or discard them yourself; never auto-pulled")
	case !f.FetchOK:
		return unknown("could not fetch; state is unknown, not up to date ("+f.FetchErr+")",
			"check network / sign-in, then rescan")
	case f.Ahead > 0 && f.Behind > 0:
		return block(fmt.Sprintf("diverged: %d ahead, %d behind", f.Ahead, f.Behind),
			"resolve it manually; sync-all never merges or rebases")
	case f.Ahead > 0:
		return block(fmt.Sprintf("%d unpushed commit(s) on %s", f.Ahead, f.Branch),
			"push them yourself; ahead repos are not auto-synced")
	case f.Behind > 0:
		e.Status = StatusReady
		return e
	default:
		e.Status = StatusUpToDate
		return e
	}
}

// collision returns an untracked/ignored path that the incoming pull
// would also write, or "".
func collision(f *Facts) string {
	incoming := map[string]bool{}
	for _, p := range f.IncomingFiles {
		incoming[p] = true
	}
	for _, p := range append(append([]string{}, f.UntrackedFiles...), f.IgnoredFiles...) {
		if incoming[p] {
			return p
		}
	}
	return ""
}

// ClassifyMissing decides a GitHub repo with no local folder. folderTaken
// means a folder with that name exists but is not this repo.
func ClassifyMissing(gh *GHRepo, folderTaken bool) *Entry {
	e := &Entry{GH: gh, EligibleAll: true}
	switch {
	case folderTaken:
		e.Status = StatusBlocked
		e.Reason = "a folder with this name already exists and is not this repo"
		e.Hint = "move or rename that folder yourself; clone never overwrites"
	case gh.Archived:
		e.Status = StatusBlocked
		e.Reason = "archived on GitHub (display only)"
		e.Hint = "unarchive it on GitHub to clone it here"
	case gh.Fork:
		e.Status = StatusBlocked
		e.Reason = "fork (display only in v1)"
		e.Hint = "clone forks manually"
	case gh.Disabled:
		e.Status = StatusUnknown
		e.Reason = "repository is disabled on GitHub"
		e.Hint = "check it on GitHub"
	case gh.Empty():
		e.Status = StatusUnknown
		e.Reason = "repository is empty on GitHub (no commits)"
		e.Hint = "push a first commit, then clone"
	default:
		e.Status = StatusNotCloned
	}
	return e
}
