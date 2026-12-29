package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/erffanhub-00/sync-all/internal/gitx"
)

const (
	pullTimeout  = 10 * time.Minute
	pullStall    = 90 * time.Second
	pushTimeout  = 10 * time.Minute
	pushStall    = 90 * time.Second
	cloneTimeout = 60 * time.Minute
	cloneStall   = 120 * time.Second
	execWorkers  = 4
)

// Result is the outcome of one pull, clone, push, commit or switch.
type Result struct {
	Name    string
	Action  string // "pull", "clone", "push", "commit" or "switch"
	OK      bool
	Before  string // short SHA
	After   string // short SHA
	Commits int
	Detail  string // plain explanation, success or failure
	Raw     string // sanitized raw git output, shown on request
}

// Engine executes confirmed plans. It re-validates everything at run
// time; a stale plan cancels items instead of forcing them.
type Engine struct {
	Git *gitx.Runner
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

// Pull runs the full safe sequence for one ready repo:
// final fetch (failure cancels) -> remote SHA must equal the confirmed
// SHA -> local state rechecked -> pull --ff-only -> verify HEAD, clean
// status and no in-progress operation. No rollback on failure.
func (e *Engine) Pull(ctx context.Context, entry *Entry) Result {
	f := entry.Facts
	res := Result{Name: f.Name, Action: "pull", Before: shortSHA(f.HeadSHA)}
	fail := func(format string, args ...any) Result {
		res.Detail = fmt.Sprintf(format, args...)
		return res
	}
	remote := f.Remotes[0]

	if _, err := e.Git.Run(ctx, gitx.Options{
		Dir: f.Path, Timeout: fetchTimeout, Stall: fetchStall,
	}, "fetch", "--progress", remote); err != nil {
		return fail("Cancelled — nothing was changed. The final check with GitHub (fetch) failed (%s), so sync-all did not trust the older scan. Check your internet/sign-in, then scan again.", err)
	}
	out, err := e.Git.Run(ctx, gitx.Options{Dir: f.Path, Timeout: gitTimeout},
		"rev-parse", "@{upstream}")
	if err != nil {
		return fail("Cancelled — nothing was changed. After checking GitHub, sync-all could not read which commit to download (%s). Scan again; if it keeps happening, check this project manually.", err)
	}
	target := strings.TrimSpace(out)
	if target != f.RemoteSHA {
		return fail("Cancelled — nothing was changed. New commits arrived on GitHub after you confirmed (%s -> %s), so the plan you approved is out of date. Scan again and confirm the new plan.",
			shortSHA(f.RemoteSHA), shortSHA(target))
	}

	// Recheck local state: the world may have changed since the scan.
	fresh := (&Scanner{Git: e.Git, LFSInstalled: true}).gather(ctx, filepath.Dir(f.Path), f.Name)
	// gather() refetches; require the same clean, behind-only picture.
	if fresh.Dirty() {
		return fail("Cancelled — nothing was changed. Unsaved local work appeared in this project after the scan (%s). Commit, stash or discard it yourself, then scan again.", fresh.LocalChanges())
	}
	if fresh.Branch != f.Branch || fresh.Detached || fresh.InProgress != "" ||
		fresh.Ahead > 0 || fresh.UpstreamGone || fresh.CustomHook || fresh.CustomFilter {
		return fail("Cancelled — nothing was changed. This project changed since the scan (branch, unuploaded commits or an unfinished operation). Scan again to see the fresh state.")
	}
	if fresh.HeadSHA != f.HeadSHA {
		return fail("Cancelled — nothing was changed. This project received new commits since the scan. Scan again and confirm a fresh plan.")
	}

	if _, err := e.Git.Run(ctx, gitx.Options{
		Dir: f.Path, Timeout: pullTimeout, Stall: pullStall,
	}, "pull", "--ff-only", "--progress"); err != nil {
		return fail("Update failed (%s). The project was left exactly as it is — sync-all does not undo or force anything. Scan again to see its real state.", err)
	}

	head, err := e.Git.Run(ctx, gitx.Options{Dir: f.Path, Timeout: gitTimeout},
		"rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(head) != target {
		return fail("The update ran, but the safety check afterwards failed: the project is at commit %s, expected %s. Nothing was undone automatically — please inspect this project manually.",
			shortSHA(strings.TrimSpace(head)), shortSHA(target))
	}
	status, err := e.Git.Run(ctx, gitx.Options{Dir: f.Path, Timeout: gitTimeout},
		"status", "--porcelain=v2", "--untracked-files=normal")
	if err != nil || strings.TrimSpace(status) != "" {
		return fail("The update ran, but the project files are not clean afterwards. Nothing was undone automatically — please inspect this project manually.")
	}
	if op := inProgress(filepath.Join(f.Path, ".git")); op != "" {
		return fail("The update ran, but an unfinished git operation (%s) is open afterwards. Nothing was undone automatically — please inspect this project manually.", op)
	}
	res.OK = true
	res.After = shortSHA(target)
	res.Commits = f.Behind
	res.Detail = fmt.Sprintf("updated and verified: %s -> %s (%d new commit(s) downloaded)", res.Before, res.After, res.Commits)
	return res
}

// Push uploads the confirmed commits of one ready-to-push repo:
// final fetch (failure cancels) -> local HEAD and remote SHA must equal
// exactly what was confirmed -> local state rechecked -> push of the
// exact refspec, never forced, no tags -> verify the remote branch now
// points at local HEAD. The tool never commits as part of a push.
func (e *Engine) Push(ctx context.Context, entry *Entry) Result {
	f := entry.Facts
	res := Result{Name: f.Name, Action: "push", Before: shortSHA(f.RemoteSHA)}
	fail := func(format string, args ...any) Result {
		res.Detail = fmt.Sprintf(format, args...)
		return res
	}
	if entry.GH == nil || entry.GH.Fork || entry.GH.Archived || entry.Status != StatusReadyPush ||
		len(f.Remotes) != 1 || f.RemoteHost != "github.com" || f.RemoteScheme != "https" ||
		f.Branch == "" || f.UpstreamBranch != f.Branch || f.Dirty() || f.Behind > 0 {
		return fail("Cancelled — nothing was uploaded. This project is not in a state sync-all may push (see the report for the exact reason). Scan again to see the fresh state.")
	}
	remote := f.Remotes[0]
	if f.RemoteName != "" && f.RemoteName != remote {
		return fail("Cancelled — nothing was uploaded. This branch follows a different connection than the project's only remote, so sync-all will not guess. Fix the branch link yourself, then scan again.")
	}

	if _, err := e.Git.Run(ctx, gitx.Options{
		Dir: f.Path, Timeout: fetchTimeout, Stall: fetchStall,
	}, "fetch", "--progress", remote); err != nil {
		res.Raw = rawOf(err)
		return fail("Cancelled — nothing was uploaded. The final check with GitHub (fetch) failed (%s), so sync-all did not trust the older scan. Check your internet/sign-in, then scan again.", err)
	}
	out, err := e.Git.Run(ctx, gitx.Options{Dir: f.Path, Timeout: gitTimeout},
		"rev-parse", "@{upstream}")
	if err != nil {
		res.Raw = rawOf(err)
		return fail("Cancelled — nothing was uploaded. After checking GitHub, sync-all could not read the GitHub branch state (%s). Scan again; if it keeps happening, check this project manually.", err)
	}
	if remoteSHA := strings.TrimSpace(out); remoteSHA != f.RemoteSHA {
		return fail("Cancelled — nothing was uploaded. The GitHub branch moved after you confirmed (%s -> %s), so the plan you approved is out of date. Scan again and confirm the new plan.",
			shortSHA(f.RemoteSHA), shortSHA(remoteSHA))
	}
	head, err := e.Git.Run(ctx, gitx.Options{Dir: f.Path, Timeout: gitTimeout},
		"rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(head) != f.HeadSHA {
		return fail("Cancelled — nothing was uploaded. This project received new commits since the scan, so it no longer matches the plan you confirmed. Scan again and confirm a fresh plan.")
	}

	// Recheck local state: the world may have changed since the scan.
	fresh := (&Scanner{Git: e.Git, LFSInstalled: true}).gather(ctx, filepath.Dir(f.Path), f.Name)
	switch {
	case fresh.Dirty():
		return fail("Cancelled — nothing was uploaded. Unsaved local work appeared in this project after the scan (%s). Commit it in Repo details (a separate step), then scan and push again.", fresh.LocalChanges())
	case fresh.Branch != f.Branch || fresh.Detached || fresh.InProgress != "" ||
		fresh.Behind > 0 || fresh.UpstreamGone || fresh.CustomHook || fresh.CustomFilter ||
		fresh.UpstreamBranch != f.Branch || len(fresh.Remotes) != 1 ||
		fresh.RemoteHost != "github.com" || fresh.RemoteScheme != "https" ||
		fresh.Owner != f.Owner || fresh.Repo != f.Repo:
		return fail("Cancelled — nothing was uploaded. This project changed since the scan (branch, connection or an unfinished operation). Scan again to see the fresh state.")
	case fresh.HeadSHA != f.HeadSHA || fresh.RemoteSHA != f.RemoteSHA:
		return fail("Cancelled — nothing was uploaded. This project or its GitHub branch moved since the scan. Scan again and confirm a fresh plan.")
	}

	if _, err := e.Git.Run(ctx, gitx.Options{
		Dir: f.Path, Timeout: pushTimeout, Stall: pushStall,
	}, "push", "--porcelain", remote, "HEAD:refs/heads/"+f.Branch); err != nil {
		res.Raw = rawOf(err)
		return fail("%s", plainPushError(err))
	}

	// Verify: the remote branch must now point exactly at local HEAD.
	lsOut, err := e.Git.Run(ctx, gitx.Options{
		Dir: f.Path, Timeout: fetchTimeout, Stall: fetchStall,
	}, "ls-remote", remote, "refs/heads/"+f.Branch)
	verified := false
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(lsOut), "\n") {
			if fields := strings.Fields(line); len(fields) == 2 && fields[0] == f.HeadSHA {
				verified = true
			}
		}
	}
	if !verified {
		if err != nil {
			res.Raw = rawOf(err)
		}
		return fail("The upload ran, but the safety check afterwards could not confirm GitHub now has commit %s on branch %s. Nothing was undone automatically — scan again to see the real state, and check the repository on GitHub.",
			shortSHA(f.HeadSHA), f.Branch)
	}
	res.OK = true
	res.After = shortSHA(f.HeadSHA)
	res.Commits = f.Ahead
	res.Detail = fmt.Sprintf("uploaded and verified: %s -> %s (%d commit(s) pushed to branch %s)",
		res.Before, res.After, res.Commits, f.Branch)
	return res
}

// plainPushError translates a rejected/failed push. It never suggests
// forcing and never retries.
func plainPushError(err error) string {
	raw := strings.ToLower(rawOf(err) + " " + err.Error())
	switch {
	case strings.Contains(raw, "protected branch") || strings.Contains(raw, "protected-branch"):
		return "Upload refused by GitHub: branch protection rules rejected this push. Nothing was uploaded and nothing here changed. What to do: check the repository's branch rules on GitHub (a pull request may be required); sync-all will not work around them."
	case strings.Contains(raw, "non-fast-forward") || strings.Contains(raw, "fetch first") ||
		strings.Contains(raw, "rejected"):
		return "Upload refused: GitHub's branch has commits this computer does not have, so uploading would overwrite them. Nothing was uploaded and nothing here changed. What to do: scan again; if the project is shown as diverged, sort it out manually — sync-all never forces an upload."
	case strings.Contains(raw, "permission") || strings.Contains(raw, "403") ||
		strings.Contains(raw, "authentication") || strings.Contains(raw, "could not read username"):
		return fmt.Sprintf("Upload failed: GitHub did not accept your sign-in or permission for this repository (%s). Nothing was uploaded. What to do: check you are signed in to git with an account that may write to this repository, then scan and try again.", err)
	default:
		return fmt.Sprintf("Upload failed (%s). Nothing was uploaded and the project was left exactly as it is — sync-all does not retry or force anything. Scan again to see its real state.", err)
	}
}

// rawOf extracts the sanitized raw git output from an error, if any.
func rawOf(err error) string {
	if ge, ok := err.(*gitx.Error); ok {
		return ge.Raw
	}
	return ""
}

// Clone clones one missing repo into a temp sibling folder on the same
// volume, verifies its identity, rechecks the destination is still
// absent, then renames it into place. A failed clone removes only the
// temp folder it created.
func (e *Engine) Clone(ctx context.Context, workspace string, entry *Entry) Result {
	gh := entry.GH
	res := Result{Name: gh.Name, Action: "clone"}
	fail := func(format string, args ...any) Result {
		res.Detail = fmt.Sprintf(format, args...)
		return res
	}
	dest := filepath.Join(workspace, gh.Name)
	if _, err := os.Lstat(dest); err == nil {
		return fail("Cancelled — nothing was changed. A folder with this name now exists, and downloading never overwrites an existing folder. Move or rename it yourself if you still want this download.")
	}
	if free, ok := freeSpace(workspace); ok {
		// API size is only an estimate: demand 3x plus a margin.
		need := gh.SizeKB*1024*3 + 100<<20
		if int64(free) < need {
			return fail("Cancelled — nothing was downloaded. There may not be enough free disk space (the size from GitHub is only an estimate, so sync-all keeps a safety margin). Free some space, then try again.")
		}
	}
	tmp := filepath.Join(workspace, ".sync-all-tmp-"+gh.Name+"-"+randSuffix())
	url := "https://github.com/" + gh.Owner + "/" + gh.Name + ".git"
	if _, err := e.Git.Run(ctx, gitx.Options{
		Dir: workspace, Timeout: cloneTimeout, Stall: cloneStall,
	}, "clone", "--progress", url, tmp); err != nil {
		os.RemoveAll(tmp)
		return fail("Download failed (%s). The partial download was removed, so no broken folder was left behind. Check your internet/sign-in, then try again.", err)
	}
	out, err := e.Git.Run(ctx, gitx.Options{Dir: tmp, Timeout: gitTimeout},
		"config", "--get", "remote.origin.url")
	if err != nil {
		os.RemoveAll(tmp)
		return fail("Downloaded, but the safety check failed: sync-all could not confirm where it came from, so the download was removed. Nothing else was changed.")
	}
	_, _, owner, repo, ok := NormalizeRemote(strings.TrimSpace(out))
	if !ok || owner != strings.ToLower(gh.Owner) || repo != strings.ToLower(gh.Name) {
		os.RemoveAll(tmp)
		return fail("Downloaded, but the safety check failed: it does not point at the expected GitHub repository, so the download was removed. Nothing else was changed.")
	}
	if _, err := os.Lstat(dest); err == nil {
		os.RemoveAll(tmp)
		return fail("Cancelled — a folder with this name appeared while downloading, so the download was removed and that folder was left untouched.")
	}
	if err := os.Rename(tmp, dest); err != nil {
		return fail("Downloaded and verified, but it could not be moved into place (%s). Your download is safe in the folder %s — rename it yourself when ready.",
			err, filepath.Base(tmp))
	}
	res.OK = true
	res.Detail = "downloaded and verified into folder " + gh.Name
	return res
}

func randSuffix() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "tmp"
	}
	return hex.EncodeToString(b)
}

// PlanItem is one confirmed action.
type PlanItem struct {
	Entry  *Entry
	Action string // "pull", "clone" or "push"
}

// RunPlan executes items with limited parallelism, reporting each result
// as it finishes. Cancelling ctx stops new items and terminates the
// running subprocesses; unfinished items are reported as cancelled.
func (e *Engine) RunPlan(ctx context.Context, workspace string, items []PlanItem,
	onResult func(Result)) []Result {

	results := make([]Result, len(items))
	sem := make(chan struct{}, execWorkers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, item := range items {
		wg.Add(1)
		go func(i int, item PlanItem) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				r := Result{Name: item.Entry.Name(), Action: item.Action,
					Detail: "Cancelled before it started — nothing was changed."}
				mu.Lock()
				results[i] = r
				mu.Unlock()
				if onResult != nil {
					onResult(r)
				}
				return
			}
			var r Result
			switch item.Action {
			case "clone":
				r = e.Clone(ctx, workspace, item.Entry)
			case "push":
				r = e.Push(ctx, item.Entry)
			default:
				r = e.Pull(ctx, item.Entry)
			}
			mu.Lock()
			results[i] = r
			mu.Unlock()
			if onResult != nil {
				onResult(r)
			}
		}(i, item)
	}
	wg.Wait()
	return results
}
