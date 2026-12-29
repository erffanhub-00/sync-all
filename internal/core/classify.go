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
// working-tree state, then ahead/behind. Only clean + behind-only is
// Ready (pull) and only clean + ahead-only on a same-named upstream
// branch is ReadyPush.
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
		return block("a leftover temporary folder from a download that was interrupted",
			"look inside it; if you do not need anything in it, delete the folder yourself, then scan again")
	case f.Symlink:
		return block("this is a shortcut link (symlink/junction), not the real folder",
			"sync-all does not follow links; put the real project folder here instead")
	case f.NonGit:
		return block("a folder with this name exists, but it is not a git project",
			"if a downloaded copy should go here, move or rename this folder yourself first; sync-all never overwrites it")
	case f.Bare:
		return block("this is a bare git repository (storage only, no working files)",
			"nothing to do: sync-all only updates normal project folders")
	case f.Worktree:
		return block("this folder belongs to another project (worktree or submodule)",
			"update it through its main project folder instead")
	case f.CorruptGit:
		return block("git cannot read this project; its data may be damaged",
			"open it yourself and check it; sync-all did not change anything in it")
	case f.OwnRepo:
		return block("this is sync-all itself",
			"update it manually; on Windows a running program cannot replace its own file")
	case len(f.Remotes) == 0:
		return block("this project is not connected to any online copy (no git remote)",
			"connect it to its GitHub repository yourself first, then scan again")
	case len(f.Remotes) > 1:
		return block(fmt.Sprintf("this project is connected to more than one online copy (%s)", strings.Join(f.Remotes, ", ")),
			"sync-all only updates projects with a single connection, so it cannot pick the wrong one; update this one manually")
	case f.Owner == "":
		return unknown("sync-all could not understand this project's online address",
			"check the project's origin address yourself; sync-all does not guess")
	case f.RemoteHost != "github.com":
		return block("this project's online copy is on "+f.RemoteHost+", not on github.com",
			"this version of sync-all only updates GitHub projects; update this one manually")
	case f.RemoteScheme != "https":
		return block("this project connects with "+f.RemoteScheme+" instead of HTTPS",
			"change its origin address to the HTTPS address from GitHub if you want sync-all to update it")
	}

	if gh != nil {
		switch {
		case gh.Archived:
			return block("this repository is archived on GitHub (read-only there)",
				"nothing to do; unarchive it on GitHub first if you want it updated again")
		case gh.Fork:
			return block("this is a fork (your copy of someone else's repository)",
				"sync-all shows forks but does not update them; update this one manually")
		case gh.Disabled:
			return unknown("this repository is disabled on GitHub",
				"open it on GitHub to see why; sync-all cannot check or update it")
		case gh.Empty():
			return unknown("this repository is empty on GitHub (no commits yet)",
				"push a first commit to it, then scan again")
		}
	} else if githubChecked {
		// On disk, https github.com, but not among owned repos.
		e.Status = StatusLocalOnly
		e.Reason = "on this computer only; it is not one of the repositories your GitHub account owns"
		return e
	}

	switch {
	case f.InProgress != "":
		return block("an unfinished git operation ("+f.InProgress+") is still open in this project",
			"finish it or cancel it yourself first, then scan again; sync-all will not touch it meanwhile")
	case f.CustomHook:
		return block("this project has a custom git hook ("+f.HookDetail+"), a script git runs automatically",
			"sync-all does not auto-update such projects, so no script runs unexpectedly; update it manually")
	case f.CustomFilter:
		return block("this project has a custom git filter ("+f.FilterDetail+"), a program that transforms files",
			"sync-all does not auto-update such projects; update it manually")
	case f.NeedsLFS && !lfsInstalled:
		return block("this project stores large files with Git LFS, but git-lfs is not installed",
			"install git-lfs, then scan again; without it the large files would not download correctly")
	case f.Detached:
		return block("this project is not on any branch right now (detached HEAD)",
			"switch back to a branch yourself first, then scan again")
	case f.Upstream == "":
		return block("branch "+f.Branch+" is not linked to a branch on GitHub (no upstream)",
			"link it yourself first (git branch --set-upstream-to), then scan again")
	case f.UpstreamGone:
		return block("the GitHub branch this project follows ("+f.Upstream+") no longer exists",
			"check on GitHub whether it was deleted or renamed, then fix the link yourself")
	case f.Dirty():
		reason := "you have unsaved local work here: " + f.LocalChanges()
		if c := collision(f); c != "" {
			reason += "; downloading would overwrite your new file: " + c
		}
		return block(reason, "open Repo details to review and commit the files you choose, or stash/discard them yourself; sync-all never pulls or pushes a project with unsaved local work")
	case !f.FetchOK:
		return unknown("sync-all could not reach GitHub for this project, so its state is unknown ("+f.FetchErr+")",
			"this does NOT mean it is up to date; check your internet and GitHub sign-in, then press r to scan again")
	case f.Ahead > 0 && f.Behind > 0:
		return block(fmt.Sprintf("this project and GitHub have both moved on separately (%d commit(s) only here, %d only on GitHub)", f.Ahead, f.Behind),
			"sort this out manually; sync-all never merges the two sides for you")
	case f.Ahead > 0 && f.UpstreamBranch != "" && f.UpstreamBranch != f.Branch:
		return block(fmt.Sprintf("branch %s follows a differently named branch on GitHub (%s), so sync-all will not push it", f.Branch, f.Upstream),
			"push this one manually, or link it to a same-named GitHub branch yourself, then scan again")
	case f.Ahead > 0:
		e.Status = StatusReadyPush
		return e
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
		e.Reason = "a folder with this name already exists here, but it is not this repository"
		e.Hint = "move or rename that folder yourself, then scan again; downloading never overwrites an existing folder"
	case gh.Archived:
		e.Status = StatusBlocked
		e.Reason = "this repository is archived on GitHub (read-only there)"
		e.Hint = "nothing to do; unarchive it on GitHub first if you want to download it here"
	case gh.Fork:
		e.Status = StatusBlocked
		e.Reason = "this is a fork (your copy of someone else's repository)"
		e.Hint = "sync-all shows forks but does not download them; download this one manually if you need it"
	case gh.Disabled:
		e.Status = StatusUnknown
		e.Reason = "this repository is disabled on GitHub"
		e.Hint = "open it on GitHub to see why; sync-all cannot download it"
	case gh.Empty():
		e.Status = StatusUnknown
		e.Reason = "this repository is empty on GitHub (no commits yet)"
		e.Hint = "push a first commit to it, then scan again"
	default:
		e.Status = StatusNotCloned
	}
	return e
}
