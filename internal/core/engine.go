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
	cloneTimeout = 60 * time.Minute
	cloneStall   = 120 * time.Second
	execWorkers  = 4
)

// Result is the outcome of one pull or clone.
type Result struct {
	Name    string
	Action  string // "pull" or "clone"
	OK      bool
	Before  string // short SHA
	After   string // short SHA
	Commits int
	Detail  string // plain explanation, success or failure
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
	Action string // "pull" or "clone"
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
			if item.Action == "clone" {
				r = e.Clone(ctx, workspace, item.Entry)
			} else {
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
