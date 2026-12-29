package core

import (
	"fmt"
	"strings"
)

// RenderReport renders the startup report as plain text lines. The TUI
// and --report mode share it, so what tests see is what users see.
func RenderReport(r *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "sync-all — projects folder: %s\n", r.Workspace)
	if r.GitHubOK {
		owned := 0
		for _, e := range r.Entries {
			if e.GH != nil {
				owned++
			}
		}
		fmt.Fprintf(&b, "Signed in to GitHub as %s · you own %d repositories there\n", r.Account, owned)
	} else {
		fmt.Fprintf(&b, "Warning: GitHub could not be checked. %s\n", r.GitHubNote)
		b.WriteString("The list below only shows what is on this computer. Anything that needs GitHub\n")
		b.WriteString("is marked unknown — it is NOT confirmed up to date. Nothing was changed.\n")
		b.WriteString("Fix the problem above, then press r to scan again.\n")
	}
	for _, l := range r.Leftovers {
		fmt.Fprintf(&b, "! Leftover temporary folder %s from an interrupted download.\n      What to do: look inside it; if you do not need it, delete it yourself.\n", l)
	}

	section := func(title string, entries []*Entry, line func(*Entry) string) {
		if len(entries) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s (%d)\n", title, len(entries))
		for _, e := range entries {
			b.WriteString("  " + line(e) + "\n")
		}
	}

	section("Ready to update — new commits on GitHub, safe to download", r.Ready(), func(e *Entry) string {
		f := e.Facts
		commits := "commits"
		if f.Behind == 1 {
			commits = "commit"
		}
		s := fmt.Sprintf("↓ %-24s branch %s · %d new %s on GitHub not downloaded yet", f.Name, f.Branch, f.Behind, commits)
		if e.Duplicate {
			s += " · the same repository also exists in another folder, so update it with Pull one"
		}
		if f.Stash > 0 {
			s += fmt.Sprintf(" · %d saved stash(es) kept aside, untouched", f.Stash)
		}
		return s
	})
	section("Ready to push — commits on this computer, safe to upload", r.ReadyPush(), func(e *Entry) string {
		f := e.Facts
		commits := "commits"
		if f.Ahead == 1 {
			commits = "commit"
		}
		s := fmt.Sprintf("↑ %-24s branch %s · %d %s not uploaded to GitHub yet", f.Name, f.Branch, f.Ahead, commits)
		if e.Duplicate {
			s += " · the same repository also exists in another folder, so push it with Push one"
		}
		for _, c := range f.Unpushed {
			s += "\n      " + c
		}
		return s
	})
	section("On GitHub but not on this computer yet", r.NotCloned(), func(e *Entry) string {
		vis := "public"
		if e.GH.Private {
			vis = "private"
		}
		return fmt.Sprintf("+ %-24s %s repository · main branch: %s", e.GH.Name, vis, e.GH.DefaultBranch)
	})
	var blocked []*Entry
	for _, e := range r.Entries {
		if e.Status == StatusBlocked || e.Status == StatusUnknown {
			blocked = append(blocked, e)
		}
	}
	section("Needs your attention — sync-all will not touch these", blocked, func(e *Entry) string {
		s := fmt.Sprintf("! %-24s %s", e.Name(), e.Reason)
		if e.Facts != nil && e.Facts.Stash > 0 {
			s += fmt.Sprintf(" · %d saved stash(es) kept aside, untouched", e.Facts.Stash)
		}
		if e.Hint != "" {
			s += "\n      What to do: " + e.Hint
		}
		return s
	})
	section("Only on this computer (not in your GitHub account)", r.ByStatus(StatusLocalOnly), func(e *Entry) string {
		f := e.Facts
		s := fmt.Sprintf("· %-24s %s", f.Name, e.Reason)
		if f.Dirty() {
			s += " · unsaved local work: " + f.LocalChanges()
		}
		return s
	})
	if up := r.ByStatus(StatusUpToDate); len(up) > 0 {
		names := make([]string, len(up))
		for i, e := range up {
			names[i] = e.Name()
		}
		fmt.Fprintf(&b, "\nAlready up to date — nothing to do (%d): %s\n", len(up), strings.Join(names, ", "))
	}
	return b.String()
}
