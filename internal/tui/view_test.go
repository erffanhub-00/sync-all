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
