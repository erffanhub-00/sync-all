package core

import (
	"fmt"
	"strings"
)

// RenderReport renders the startup report as plain text lines. The TUI
// and --report mode share it, so what tests see is what users see.
func RenderReport(r *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "sync-all · %s\n", r.Workspace)
	if r.GitHubOK {
		owned := 0
		for _, e := range r.Entries {
			if e.GH != nil {
				owned++
			}
		}
		fmt.Fprintf(&b, "GitHub account: %s · %d owned repos\n", r.Account, owned)
	} else {
		fmt.Fprintf(&b, "GitHub NOT checked: %s\n", r.GitHubNote)
		b.WriteString("Local state below is real; anything needing GitHub is unknown, not up to date.\n")
	}
	for _, l := range r.Leftovers {
		fmt.Fprintf(&b, "! leftover temp folder %s (interrupted clone; check and delete it yourself)\n", l)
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

	section("Ready to sync", r.Ready(), func(e *Entry) string {
		f := e.Facts
		s := fmt.Sprintf("↓ %-24s %s · behind by %d", f.Name, f.Branch, f.Behind)
		if e.Duplicate {
			s += " · DUPLICATE folder (Pull one only)"
		}
		if f.Stash > 0 {
			s += fmt.Sprintf(" · %d stash(es) present", f.Stash)
		}
		return s
	})
	section("Not cloned yet", r.NotCloned(), func(e *Entry) string {
		vis := "public"
		if e.GH.Private {
			vis = "private"
		}
		return fmt.Sprintf("+ %-24s %s · %s", e.GH.Name, vis, e.GH.DefaultBranch)
	})
	var blocked []*Entry
	for _, e := range r.Entries {
		if e.Status == StatusBlocked || e.Status == StatusUnknown {
			blocked = append(blocked, e)
		}
	}
	section("Blocked or unknown (never auto-touched)", blocked, func(e *Entry) string {
		s := fmt.Sprintf("! %-24s %s", e.Name(), e.Reason)
		if e.Facts != nil && e.Facts.Stash > 0 {
			s += fmt.Sprintf(" · %d stash(es) present", e.Facts.Stash)
		}
		if e.Hint != "" {
			s += "\n      fix: " + e.Hint
		}
		return s
	})
	section("Local only", r.ByStatus(StatusLocalOnly), func(e *Entry) string {
		f := e.Facts
		s := fmt.Sprintf("· %-24s %s", f.Name, e.Reason)
		if f.Dirty() {
			s += " · local changes: " + f.LocalChanges()
		}
		return s
	})
	if up := r.ByStatus(StatusUpToDate); len(up) > 0 {
		names := make([]string, len(up))
		for i, e := range up {
			names[i] = e.Name()
		}
		fmt.Fprintf(&b, "\nUp to date (%d): %s\n", len(up), strings.Join(names, ", "))
	}
	return b.String()
}
