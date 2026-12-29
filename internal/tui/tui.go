// Package tui is sync-all's Bubbletea interface: startup report first,
// menu below, plan + confirmation before any change.
package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/erffanhub-00/sync-all/internal/core"
)

type state int

const (
	stScanning state = iota
	stMenu
	stPlan
	stPullOne
	stExecuting
	stResults
	stChangeFolder
)

type planRow struct {
	entry      *core.Entry
	action     string
	selected   bool
	selectable bool
	note       string
}

type scanDoneMsg struct {
	report *core.Report
	err    error
}
type resultMsg struct{ r core.Result }
type execDoneMsg struct{ results []core.Result }

type Model struct {
	cfg       *core.Config
	scanner   *core.Scanner
	engine    *core.Engine
	ctx       context.Context
	cancel    context.CancelFunc
	state     state
	report    *core.Report
	scanErr   error
	menuIdx   int
	scroll    int
	planTitle string
	plan      []planRow
	planIdx   int
	results   []core.Result
	remaining int
	resCh     chan core.Result
	execDone  chan []core.Result
	execStop  context.CancelFunc
	input     string
	msg       string
	width     int
	height    int
}

func New(cfg *core.Config, scanner *core.Scanner, engine *core.Engine) Model {
	ctx, cancel := context.WithCancel(context.Background())
	return Model{cfg: cfg, scanner: scanner, engine: engine,
		ctx: ctx, cancel: cancel, state: stScanning, width: 100, height: 40}
}

func (m Model) Init() tea.Cmd { return m.scanCmd() }

func (m Model) scanCmd() tea.Cmd {
	ws := m.cfg.Workspace
	return func() tea.Msg {
		rep, err := m.scanner.Scan(m.ctx, ws)
		return scanDoneMsg{rep, err}
	}
}

var (
	titleStyle = lipgloss.NewStyle().Bold(true)
	selStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("2"))
	dimStyle   = lipgloss.NewStyle().Faint(true)
	errStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
)

type menuItem struct {
	label   string
	enabled bool
	note    string
}

func (m Model) menu() []menuItem {
	r := m.report
	readyAll, clones := 0, 0
	if r != nil {
		for _, e := range r.Ready() {
			if e.EligibleAll {
				readyAll++
			}
		}
		clones = len(r.NotCloned())
	}
	gh := r != nil && r.GitHubOK
	note := ""
	if !gh {
		note = "GitHub identity not verified"
	}
	return []menuItem{
		{fmt.Sprintf("Sync all        clone %d missing + pull %d ready", clones, readyAll), gh && clones+readyAll > 0, note},
		{fmt.Sprintf("Clone missing   %d repo(s)", clones), gh && clones > 0, note},
		{fmt.Sprintf("Pull all        %d ready repo(s)", readyAll), gh && readyAll > 0, note},
		{"Pull one        pick a single repo", gh, note},
		{"Change folder   " + m.cfg.Workspace, true, ""},
		{"Quit", true, ""},
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case scanDoneMsg:
		m.report, m.scanErr = msg.report, msg.err
		m.state = stMenu
		m.scroll = 0
		return m, nil
	case resultMsg:
		m.results = append(m.results, msg.r)
		m.remaining--
		if m.remaining > 0 {
			return m, m.waitResult()
		}
		return m, m.waitDone()
	case execDoneMsg:
		m.state = stResults
		return m, nil
	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m Model) waitResult() tea.Cmd {
	ch := m.resCh
	return func() tea.Msg { return resultMsg{<-ch} }
}
func (m Model) waitDone() tea.Cmd {
	ch := m.execDone
	return func() tea.Msg { return execDoneMsg{<-ch} }
}

func (m Model) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == "ctrl+c" {
		if m.state == stExecuting && m.execStop != nil {
			m.execStop()
			m.msg = "stopping: no new operations will start…"
			return m, nil
		}
		m.cancel()
		return m, tea.Quit
	}
	switch m.state {
	case stScanning:
		if k == "q" || k == "esc" {
			m.cancel()
			return m, tea.Quit
		}
	case stMenu:
		menu := m.menu()
		switch k {
		case "q":
			m.cancel()
			return m, tea.Quit
		case "up", "k":
			if m.menuIdx > 0 {
				m.menuIdx--
			}
		case "down", "j":
			if m.menuIdx < len(menu)-1 {
				m.menuIdx++
			}
		case "pgup":
			m.scroll = max(0, m.scroll-10)
		case "pgdown":
			m.scroll += 10
		case "r":
			m.state = stScanning
			return m, m.scanCmd()
		case "enter":
			return m.chooseMenu(menu[m.menuIdx])
		}
	case stPlan, stPullOne:
		switch k {
		case "esc", "q":
			m.state = stMenu
		case "up", "k":
			if m.planIdx > 0 {
				m.planIdx--
			}
		case "down", "j":
			if m.planIdx < len(m.plan)-1 {
				m.planIdx++
			}
		case " ":
			if m.state == stPlan && len(m.plan) > 0 && m.plan[m.planIdx].selectable {
				m.plan[m.planIdx].selected = !m.plan[m.planIdx].selected
			}
		case "a":
			if m.state == stPlan {
				for i := range m.plan {
					if m.plan[i].selectable {
						m.plan[i].selected = true
					}
				}
			}
		case "enter":
			if m.state == stPullOne {
				if len(m.plan) > 0 && m.plan[m.planIdx].selectable {
					row := m.plan[m.planIdx]
					row.selected = true
					m.plan = []planRow{row}
					m.planTitle = "Pull one — confirm"
					m.planIdx = 0
					m.state = stPlan
				}
				return m, nil
			}
			return m.execute()
		}
	case stExecuting:
		if k == "esc" && m.execStop != nil {
			m.execStop()
			m.msg = "stopping: no new operations will start…"
		}
	case stResults:
		if k == "enter" || k == "esc" || k == "r" {
			m.state = stScanning
			m.results = nil
			m.msg = ""
			return m, m.scanCmd()
		}
		if k == "q" {
			m.cancel()
			return m, tea.Quit
		}
	case stChangeFolder:
		switch k {
		case "esc":
			m.state = stMenu
		case "backspace":
			if r := []rune(m.input); len(r) > 0 {
				m.input = string(r[:len(r)-1])
			}
		case "enter":
			if err := core.ValidateWorkspace(m.input); err != nil {
				m.msg = err.Error()
				return m, nil
			}
			m.cfg.Workspace = strings.TrimSpace(m.input)
			if err := m.cfg.Save(); err != nil {
				m.msg = "could not save settings: " + err.Error()
				return m, nil
			}
			m.msg = ""
			m.state = stScanning
			return m, m.scanCmd()
		default:
			if len(msg.Runes) > 0 {
				m.input += string(msg.Runes)
			}
		}
	}
	return m, nil
}

func (m Model) chooseMenu(item menuItem) (tea.Model, tea.Cmd) {
	if !item.enabled {
		if item.note != "" {
			m.msg = item.note + " — fix that first, then press r to rescan"
		} else {
			m.msg = "nothing to do here right now"
		}
		return m, nil
	}
	m.msg = ""
	r := m.report
	switch m.menuIdx {
	case 0: // Sync all
		m.planTitle = "Sync all — confirm plan"
		m.plan = nil
		for _, e := range r.NotCloned() {
			m.plan = append(m.plan, planRow{e, "clone", true, true, ""})
		}
		for _, e := range r.Ready() {
			if e.EligibleAll {
				m.plan = append(m.plan, planRow{e, "pull", true, true, ""})
			} else {
				m.plan = append(m.plan, planRow{e, "pull", false, false, "duplicate folder — Pull one only"})
			}
		}
		m.appendBlocked()
		m.state, m.planIdx = stPlan, 0
	case 1: // Clone missing
		m.planTitle = "Clone missing — confirm plan"
		m.plan = nil
		for _, e := range r.NotCloned() {
			m.plan = append(m.plan, planRow{e, "clone", true, true, ""})
		}
		for _, e := range r.Entries {
			if e.Facts == nil && e.Status != core.StatusNotCloned {
				m.plan = append(m.plan, planRow{e, "clone", false, false, e.Reason})
			}
		}
		m.state, m.planIdx = stPlan, 0
	case 2: // Pull all
		m.planTitle = "Pull all — confirm plan"
		m.plan = nil
		for _, e := range r.Ready() {
			if e.EligibleAll {
				m.plan = append(m.plan, planRow{e, "pull", true, true, ""})
			} else {
				m.plan = append(m.plan, planRow{e, "pull", false, false, "duplicate folder — Pull one only"})
			}
		}
		m.appendBlocked()
		m.state, m.planIdx = stPlan, 0
	case 3: // Pull one
		m.planTitle = "Pull one — pick a repo"
		m.plan = nil
		for _, e := range r.Entries {
			if e.Facts == nil || e.Facts.NonGit {
				continue
			}
			row := planRow{entry: e, action: "pull"}
			switch e.Status {
			case core.StatusReady:
				row.selectable = true
				row.note = fmt.Sprintf("%s · behind by %d", e.Facts.Branch, e.Facts.Behind)
				if e.Duplicate {
					row.note += " · DUPLICATE folder"
				}
			case core.StatusUpToDate:
				row.note = "up to date"
			default:
				row.note = e.Reason
			}
			m.plan = append(m.plan, row)
		}
		m.state, m.planIdx = stPullOne, 0
	case 4:
		m.input = m.cfg.Workspace
		m.state = stChangeFolder
	case 5:
		m.cancel()
		return m, tea.Quit
	}
	return m, nil
}

func (m *Model) appendBlocked() {
	for _, e := range m.report.Entries {
		if e.Status == core.StatusBlocked || e.Status == core.StatusUnknown {
			if e.Facts != nil {
				m.plan = append(m.plan, planRow{e, "pull", false, false, e.Reason})
			}
		}
	}
}

func (m Model) execute() (tea.Model, tea.Cmd) {
	var items []core.PlanItem
	for _, row := range m.plan {
		if row.selectable && row.selected {
			items = append(items, core.PlanItem{Entry: row.entry, Action: row.action})
		}
	}
	if len(items) == 0 {
		m.msg = "nothing selected"
		return m, nil
	}
	m.msg = ""
	m.results = nil
	m.remaining = len(items)
	m.resCh = make(chan core.Result, len(items))
	m.execDone = make(chan []core.Result, 1)
	ctx, stop := context.WithCancel(m.ctx)
	m.execStop = stop
	ws, engine, resCh, doneCh := m.cfg.Workspace, m.engine, m.resCh, m.execDone
	go func() {
		results := engine.RunPlan(ctx, ws, items, func(r core.Result) { resCh <- r })
		doneCh <- results
	}()
	m.state = stExecuting
	return m, m.waitResult()
}

func (m Model) View() string {
	switch m.state {
	case stScanning:
		return titleStyle.Render("sync-all") + "\n\nScanning " + m.cfg.Workspace +
			" … (fetching remote state; nothing is changed)\n" +
			dimStyle.Render("q quit")
	case stChangeFolder:
		return titleStyle.Render("Change projects folder") + "\n\n" +
			"Path: " + m.input + "▌\n\n" +
			errLine(m.msg) +
			dimStyle.Render("enter save + rescan · esc back")
	case stPlan, stPullOne:
		return m.planView()
	case stExecuting, stResults:
		return m.resultsView()
	default:
		return m.menuView()
	}
}

func errLine(msg string) string {
	if msg == "" {
		return ""
	}
	return errStyle.Render(msg) + "\n\n"
}

func (m Model) menuView() string {
	var b strings.Builder
	if m.scanErr != nil {
		b.WriteString(errStyle.Render("Scan failed: "+m.scanErr.Error()) + "\n\n")
	} else if m.report != nil {
		lines := strings.Split(strings.TrimRight(core.RenderReport(m.report), "\n"), "\n")
		menu := m.menu()
		avail := max(5, m.height-len(menu)-6)
		start := min(m.scroll, max(0, len(lines)-avail))
		end := min(len(lines), start+avail)
		b.WriteString(strings.Join(lines[start:end], "\n"))
		if end < len(lines) {
			b.WriteString(dimStyle.Render(fmt.Sprintf("\n… %d more lines (PgDn)", len(lines)-end)))
		}
		b.WriteString("\n\n")
	}
	for i, item := range m.menu() {
		cursor := "  "
		label := item.label
		if i == m.menuIdx {
			cursor = "❯ "
			label = selStyle.Render(label)
		} else if !item.enabled {
			label = dimStyle.Render(label)
		}
		b.WriteString(cursor + label + "\n")
	}
	if m.msg != "" {
		b.WriteString("\n" + errStyle.Render(m.msg))
	}
	b.WriteString("\n" + dimStyle.Render("↑/↓ move · enter select · r rescan · PgUp/PgDn report · q quit"))
	return b.String()
}

func (m Model) planView() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(m.planTitle) + "\n")
	b.WriteString(dimStyle.Render("Nothing runs until you press enter on this plan.") + "\n\n")
	avail := max(5, m.height-8)
	start := 0
	if m.planIdx >= avail {
		start = m.planIdx - avail + 1
	}
	end := min(len(m.plan), start+avail)
	for i := start; i < end; i++ {
		row := m.plan[i]
		cursor := "  "
		if i == m.planIdx {
			cursor = "❯ "
		}
		box := "[-]"
		if row.selectable {
			if row.selected {
				box = "[x]"
			} else {
				box = "[ ]"
			}
		}
		line := fmt.Sprintf("%s%s %-6s %-24s %s", cursor, box, row.action, row.entry.Name(), row.note)
		if i == m.planIdx {
			line = selStyle.Render(line)
		} else if !row.selectable {
			line = dimStyle.Render(line)
		}
		b.WriteString(line + "\n")
	}
	if m.msg != "" {
		b.WriteString("\n" + errStyle.Render(m.msg))
	}
	help := "↑/↓ move · space toggle · a select all · enter CONFIRM + run · esc back"
	if m.state == stPullOne {
		help = "↑/↓ move · enter pick · esc back"
	}
	b.WriteString("\n" + dimStyle.Render(help))
	return b.String()
}

func (m Model) resultsView() string {
	var b strings.Builder
	if m.state == stExecuting {
		b.WriteString(titleStyle.Render("Working…") + "\n\n")
	} else {
		b.WriteString(titleStyle.Render("Done") + "\n\n")
	}
	ok, failed := 0, 0
	for _, r := range m.results {
		mark := "✓"
		if r.OK {
			ok++
		} else {
			mark = "✗"
			failed++
		}
		fmt.Fprintf(&b, "%s %-6s %-24s %s\n", mark, r.Action, r.Name, r.Detail)
	}
	if m.state == stExecuting {
		fmt.Fprintf(&b, "\n%d remaining…\n", m.remaining)
		b.WriteString(dimStyle.Render("esc stop (no new operations; running git is terminated, state rescanned after)"))
	} else {
		fmt.Fprintf(&b, "\n%d ok · %d failed/cancelled\n", ok, failed)
		b.WriteString(dimStyle.Render("enter rescan · q quit"))
	}
	if m.msg != "" {
		b.WriteString("\n" + errStyle.Render(m.msg))
	}
	return b.String()
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
