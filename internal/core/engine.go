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
		return fail("cancelled: final fetch failed (%s); cached state not trusted", err)
	}
	out, err := e.Git.Run(ctx, gitx.Options{Dir: f.Path, Timeout: gitTimeout},
		"rev-parse", "@{upstream}")
	if err != nil {
		return fail("cancelled: upstream unreadable after fetch (%s)", err)
	}
	target := strings.TrimSpace(out)
	if target != f.RemoteSHA {
		return fail("cancelled: remote moved since you confirmed (%s -> %s); rescan and confirm again",
			shortSHA(f.RemoteSHA), shortSHA(target))
	}

	// Recheck local state: the world may have changed since the scan.
	fresh := (&Scanner{Git: e.Git, LFSInstalled: true}).gather(ctx, filepath.Dir(f.Path), f.Name)
	// gather() refetches; require the same clean, behind-only picture.
	if fresh.Dirty() {
		return fail("cancelled: local changes appeared (%s)", fresh.LocalChanges())
	}
	if fresh.Branch != f.Branch || fresh.Detached || fresh.InProgress != "" ||
		fresh.Ahead > 0 || fresh.UpstreamGone || fresh.CustomHook || fresh.CustomFilter {
		return fail("cancelled: repository state changed since the scan; rescan")
	}
	if fresh.HeadSHA != f.HeadSHA {
		return fail("cancelled: HEAD moved since the scan; rescan")
	}

	if _, err := e.Git.Run(ctx, gitx.Options{
		Dir: f.Path, Timeout: pullTimeout, Stall: pullStall,
	}, "pull", "--ff-only", "--progress"); err != nil {
		return fail("pull failed (%s); repository left as-is, no rollback attempted", err)
	}

	head, err := e.Git.Run(ctx, gitx.Options{Dir: f.Path, Timeout: gitTimeout},
		"rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(head) != target {
		return fail("pull ran but verification failed: HEAD is %s, expected %s; inspect manually",
			shortSHA(strings.TrimSpace(head)), shortSHA(target))
	}
	status, err := e.Git.Run(ctx, gitx.Options{Dir: f.Path, Timeout: gitTimeout},
		"status", "--porcelain=v2", "--untracked-files=normal")
	if err != nil || strings.TrimSpace(status) != "" {
		return fail("pull ran but working tree is not clean afterwards; inspect manually")
	}
	if op := inProgress(filepath.Join(f.Path, ".git")); op != "" {
		return fail("pull ran but %s is in progress afterwards; inspect manually", op)
	}
	res.OK = true
	res.After = shortSHA(target)
	res.Commits = f.Behind
	res.Detail = fmt.Sprintf("%s -> %s (%d commit(s))", res.Before, res.After, res.Commits)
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
		return fail("cancelled: destination folder now exists; clone never overwrites")
	}
	if free, ok := freeSpace(workspace); ok {
		// API size is only an estimate: demand 3x plus a margin.
		need := gh.SizeKB*1024*3 + 100<<20
		if int64(free) < need {
			return fail("cancelled: not enough free space (repo size is an estimate; safety margin required)")
		}
	}
	tmp := filepath.Join(workspace, ".sync-all-tmp-"+gh.Name+"-"+randSuffix())
	url := "https://github.com/" + gh.Owner + "/" + gh.Name + ".git"
	if _, err := e.Git.Run(ctx, gitx.Options{
		Dir: workspace, Timeout: cloneTimeout, Stall: cloneStall,
	}, "clone", "--progress", url, tmp); err != nil {
		os.RemoveAll(tmp)
		return fail("clone failed (%s); partial download removed", err)
	}
	out, err := e.Git.Run(ctx, gitx.Options{Dir: tmp, Timeout: gitTimeout},
		"config", "--get", "remote.origin.url")
	if err != nil {
		os.RemoveAll(tmp)
		return fail("clone verification failed: origin unreadable; download removed")
	}
	_, _, owner, repo, ok := NormalizeRemote(strings.TrimSpace(out))
	if !ok || owner != strings.ToLower(gh.Owner) || repo != strings.ToLower(gh.Name) {
		os.RemoveAll(tmp)
		return fail("clone verification failed: origin identity mismatch; download removed")
	}
	if _, err := os.Lstat(dest); err == nil {
		os.RemoveAll(tmp)
		return fail("cancelled: destination appeared during clone; download removed, folder untouched")
	}
	if err := os.Rename(tmp, dest); err != nil {
		return fail("clone downloaded but could not be moved into place (%s); kept at %s",
			err, filepath.Base(tmp))
	}
	res.OK = true
	res.Detail = "cloned into " + gh.Name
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
					Detail: "cancelled before it started"}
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
