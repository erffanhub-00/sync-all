package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/erffanhub-00/sync-all/internal/core"
)

func fakeModel(w, h int) Model {
	rep := &core.Report{Workspace: `E:\`, Account: "erffanhub-00", GitHubOK: true}
	rep.Entries = []*core.Entry{
		{Facts: &core.Facts{Name: "gist-sync", Branch: "main", Behind: 2}, GH: &core.GHRepo{Name: "gist-sync"}, Status: core.StatusReady, EligibleAll: true},
		{GH: &core.GHRepo{Name: "sync-all", DefaultBranch: "main"}, Status: core.StatusNotCloned, EligibleAll: true},
		{Facts: &core.Facts{Name: "blood-test-explainer", Modified: 1}, GH: &core.GHRepo{Name: "blood-test-explainer"},
			Status: core.StatusBlocked, Reason: "you have unsaved local work here: 1 changed file(s) not committed yet",
			Hint: "commit, stash or discard your changes yourself first; sync-all never updates a project with unsaved local work"},
		{Facts: &core.Facts{Name: "local-thing"}, Status: core.StatusLocalOnly, Reason: "not in your GitHub account"},
		{Facts: &core.Facts{Name: "ahead-thing", Branch: "main", Ahead: 2,
			Unpushed: []string{"abc1234 second", "def5678 first"}},
			GH: &core.GHRepo{Name: "ahead-thing"}, Status: core.StatusReadyPush, EligibleAll: true},
	}
	for _, n := range []string{"cheat-terminal", "clone-new", "erffanhub-00", "erffanhub-bot", "erffanhub-post-bot", "farm-pulse", "free-classroom", "net-tester", "pull-all", "website-erffan"} {
		rep.Entries = append(rep.Entries, &core.Entry{
			Facts: &core.Facts{Name: n, Branch: "main"}, GH: &core.GHRepo{Name: n}, Status: core.StatusUpToDate})
	}
	return Model{cfg: &core.Config{Workspace: `E:\`}, state: stMenu, report: rep, width: w, height: h}
}

func checkFits(t *testing.T, view string, w, h int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) > h {
		t.Errorf("view has %d lines, terminal height %d", len(lines), h)
	}
	for i, l := range lines {
		if lipgloss.Width(l) > w {
			t.Errorf("line %d width %d > %d: %q", i, lipgloss.Width(l), w, l)
		}
	}
}

func TestViewsFitTerminal(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {80, 24}, {50, 15}, {200, 50}} {
		m := fakeModel(size[0], size[1])
		checkFits(t, m.View(), size[0], size[1]) // report + menu
		m.state = stScanning
		checkFits(t, m.View(), size[0], size[1])
		m.state = stChangeFolder
		m.input = `E:\projects`
		checkFits(t, m.View(), size[0], size[1])
		// plan via Sync all
		m2 := fakeModel(size[0], size[1])
		nm, _ := m2.chooseMenu(m2.menu()[0])
		plan := nm.(Model)
		if plan.state != stPlan {
			t.Fatalf("expected plan state, got %v", plan.state)
		}
		checkFits(t, plan.View(), size[0], size[1])
		// results
		m.state = stResults
		m.results = []core.Result{
			{Action: "pull", Name: "gist-sync", OK: true, Detail: "updated to abc1234 (2 new commits downloaded)"},
			{Action: "clone", Name: "sync-all", OK: false, Detail: "could not finish; nothing was changed. Check your connection and try again."},
		}
		checkFits(t, m.View(), size[0], size[1])
	}
}

func TestNumberKeyAndMouseMenu(t *testing.T) {
	m := fakeModel(120, 40)
	nm, _ := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'4'}})
	if nm.(Model).state != stPullOne {
		t.Fatalf("number key 4 should open Pull one, state=%v", nm.(Model).state)
	}
	// Mouse: click second menu row selects, click again opens.
	_, _, menuTop := m.menuLayout()
	y := menuTop + 2 + 1
	nm, _ = m.mouse(tea.MouseMsg{X: 5, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = nm.(Model)
	if m.menuIdx != 1 || m.state != stMenu {
		t.Fatalf("first click should select row 1, idx=%d state=%v", m.menuIdx, m.state)
	}
	nm, _ = m.mouse(tea.MouseMsg{X: 5, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if nm.(Model).state != stPlan {
		t.Fatalf("second click should open plan, state=%v", nm.(Model).state)
	}
}

func TestMouseWheelScrollsReport(t *testing.T) {
	m := fakeModel(120, 40)
	nm, _ := m.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	m = nm.(Model)
	if m.scroll != 3 {
		t.Fatalf("wheel down should scroll report by 3, scroll=%d", m.scroll)
	}
	nm, _ = m.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp})
	if nm.(Model).scroll != 0 {
		t.Fatalf("wheel up should scroll back to 0, scroll=%d", nm.(Model).scroll)
	}
}

func fakeDetail(w, h int) Model {
	m := fakeModel(w, h)
	entry := &core.Entry{
		Facts: &core.Facts{Name: "gist-sync", Path: `E:\gist-sync`, Branch: "main",
			Ahead: 1, Modified: 1, Untracked: 2, HeadSHA: "abc1234"},
		GH: &core.GHRepo{Name: "gist-sync"}, Status: core.StatusBlocked,
		Reason: "you have unsaved local work here",
	}
	m.detail = &core.RepoDetail{
		Entry: entry, GitHubChecked: true, IdentityOK: true, Snapshot: "snap",
		Files: []core.FileChange{
			{Path: "README.md", Letter: "M", Index: '.', Worktree: 'M', Added: 12, Deleted: 4, Ticked: true, Tickable: true},
			{Path: "notes.txt", Letter: "?", Index: '?', Worktree: '?', Added: 3, Untracked: true, Ticked: true, Tickable: true},
			{Path: ".env", Letter: "?", Index: '?', Worktree: '?', Added: 1, Untracked: true,
				Sensitive: true, Tickable: true, Note: "looks like a secret — left unticked"},
			{Path: "sub", Letter: "M", Index: '.', Worktree: 'M', Submodule: true,
				Note: "submodule — sync-all does not commit submodules"},
		},
		Branches: []core.BranchInfo{
			{Name: "main", ShortSHA: "abc1234", Upstream: "origin/main", Current: true},
			{Name: "feature", ShortSHA: "def5678"},
		},
	}
	m.diffText = "@@ -1 +1 @@\n-old line\n+new line"
	m.state = stDetail
	return m
}

func TestDetailViewsFitTerminal(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {80, 24}, {50, 15}, {200, 50}} {
		m := fakeDetail(size[0], size[1])
		checkFits(t, m.View(), size[0], size[1]) // detail
		m.focus = focusMessage
		m.commitMsg = "a commit message that is fairly long for a small terminal window"
		checkFits(t, m.View(), size[0], size[1])
		m.focus = focusActions
		m.actionIdx = 1
		checkFits(t, m.View(), size[0], size[1])
		m.msg = "Push is unavailable: you have unsaved local work here; commit the files you choose first — pushing never commits for you. Nothing was changed."
		checkFits(t, m.View(), size[0], size[1])
		m.msg = ""
		m.state = stHistory
		for i := 0; i < 50; i++ {
			m.history = append(m.history, core.CommitInfo{
				ShortSHA: "abc1234", Subject: "a commit subject that goes on a bit",
				Author: "Erfan", When: "2 hours ago", Unpushed: i < 2})
		}
		checkFits(t, m.View(), size[0], size[1])
		m.state = stBranchPick
		checkFits(t, m.View(), size[0], size[1])
		m.state = stCommitPlan
		checkFits(t, m.View(), size[0], size[1])
		m.state = stSwitchPlan
		m.switchTarget = "feature"
		checkFits(t, m.View(), size[0], size[1])
		// picker + push plans from the menu
		m2 := fakeModel(size[0], size[1])
		m2.menuIdx = 6
		nm, _ := m2.chooseMenu(m2.menu()[6]) // Repo details
		picker := nm.(Model)
		if picker.state != stRepoPick {
			t.Fatalf("menu 7 should open picker, state=%v", picker.state)
		}
		checkFits(t, picker.View(), size[0], size[1])
		m2.menuIdx = 4
		nm, _ = m2.chooseMenu(m2.menu()[4]) // Push all
		pushAll := nm.(Model)
		if pushAll.state != stPlan {
			t.Fatalf("menu 5 should open push plan, state=%v", pushAll.state)
		}
		checkFits(t, pushAll.View(), size[0], size[1])
		m2.menuIdx = 5
		nm, _ = m2.chooseMenu(m2.menu()[5]) // Push one
		pushOne := nm.(Model)
		if pushOne.state != stPushOne {
			t.Fatalf("menu 6 should open push-one picker, state=%v", pushOne.state)
		}
		checkFits(t, pushOne.View(), size[0], size[1])
	}
}

func TestDetailKeysWheelAndMessageFocus(t *testing.T) {
	m := fakeDetail(120, 40)
	// Wheel moves file selection.
	nm, _ := m.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	m = nm.(Model)
	if m.fileIdx != 1 {
		t.Fatalf("wheel down should select next file, idx=%d", m.fileIdx)
	}
	// Space unticks the selected file.
	nm, _ = m.key(tea.KeyMsg{Type: tea.KeySpace})
	m = nm.(Model)
	if m.detail.Files[1].Ticked {
		t.Fatal("space should untick notes.txt")
	}
	// Submodule cannot be ticked.
	m.fileIdx = 3
	nm, _ = m.key(tea.KeyMsg{Type: tea.KeySpace})
	m = nm.(Model)
	if m.detail.Files[3].Ticked || m.msg == "" {
		t.Fatal("submodule tick must be refused with a message")
	}
	// Tab to message; typing shortcut letters types text instead.
	m.msg = ""
	nm, _ = m.key(tea.KeyMsg{Type: tea.KeyTab})
	m = nm.(Model)
	if m.focus != focusMessage {
		t.Fatalf("tab should focus message, focus=%d", m.focus)
	}
	for _, r := range "cpuhb fix" {
		var msg tea.KeyMsg
		if r == ' ' {
			msg = tea.KeyMsg{Type: tea.KeySpace}
		} else {
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
		}
		nm, _ = m.key(msg)
		m = nm.(Model)
	}
	if m.commitMsg != "cpuhb fix" {
		t.Fatalf("message typing broken: %q", m.commitMsg)
	}
	if m.state != stDetail {
		t.Fatal("typing in message must not trigger shortcuts")
	}
	// Enter in message opens the commit plan (README still ticked).
	nm, _ = m.key(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(Model)
	if m.state != stCommitPlan {
		t.Fatalf("enter in message should open commit plan, state=%v msg=%q", m.state, m.msg)
	}
	// History wheel scrolls.
	m.state = stHistory
	m.history = make([]core.CommitInfo, 50)
	nm, _ = m.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	if nm.(Model).histScroll != 3 {
		t.Fatalf("history wheel should scroll by 3, got %d", nm.(Model).histScroll)
	}
}

func TestPushNumberKeys(t *testing.T) {
	m := fakeModel(120, 40)
	nm, _ := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}})
	plan := nm.(Model)
	if plan.state != stPlan || len(plan.plan) == 0 || plan.plan[0].action != "push" {
		t.Fatalf("number key 5 should open Push all plan, state=%v plan=%+v", plan.state, plan.plan)
	}
	if !plan.plan[0].selectable || !plan.plan[0].selected {
		t.Fatal("ready-to-push repo must be ticked in Push all")
	}
	m = fakeModel(120, 40)
	nm, _ = m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'6'}})
	if nm.(Model).state != stPushOne {
		t.Fatalf("number key 6 should open Push one, state=%v", nm.(Model).state)
	}
	m = fakeModel(120, 40)
	nm, _ = m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'7'}})
	if nm.(Model).state != stRepoPick {
		t.Fatalf("number key 7 should open Repo details picker, state=%v", nm.(Model).state)
	}
}
