// Package tui is sync-all's Bubbletea interface: startup report first,
// menu below, plan + confirmation before any change.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/erffanhub-00/sync-all/internal/core"
)

// wrapLine word-wraps one plain-text line to width, keeping its leading
// indent on continuation lines and preserving column padding, so
// nothing is cut off at the right edge.
func wrapLine(line string, width int) []string {
	if width < 20 {
		width = 20
	}
	if len([]rune(line)) <= width {
		return []string{line}
	}
	indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
	// Tokens are words plus their trailing spaces, so aligned columns
	// survive wrapping.
	var tokens []string
	rest := strings.TrimLeft(line, " ")
	for rest != "" {
		i := strings.Index(rest, " ")
		if i < 0 {
			tokens = append(tokens, rest)
			break
		}
		j := i
		for j < len(rest) && rest[j] == ' ' {
			j++
		}
		tokens = append(tokens, rest[:j])
		rest = rest[j:]
	}
	var out []string
	cur := indent
	for _, tok := range tokens {
		word := strings.TrimRight(tok, " ")
		if cur != indent && len([]rune(cur))+len([]rune(word)) > width {
			out = append(out, strings.TrimRight(cur, " "))
			cur = indent + "  " + tok
		} else {
			cur += tok
		}
	}
	return append(out, strings.TrimRight(cur, " "))
}

func wrapLines(lines []string, width int) []string {
	var out []string
	for _, l := range lines {
		out = append(out, wrapLine(l, width)...)
	}
	return out
}

type state int

const (
	stScanning state = iota
	stMenu
	stPlan
	stPullOne
	stPushOne
	stRepoPick
	stDetail
	stHistory
	stBranchPick
	stCommitPlan
	stSwitchPlan
	stExecuting
	stResults
	stChangeFolder
)

// Detail screen focus areas, cycled with Tab.
const (
	focusFiles = iota
	focusMessage
	focusActions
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
type detailDoneMsg struct{ detail *core.RepoDetail }
type diffDoneMsg struct {
	path string
	text string
}
type historyDoneMsg struct {
	commits []core.CommitInfo
	err     error
}
type resultMsg struct{ r core.Result }
type execDoneMsg struct{ results []core.Result }
type tickMsg struct{}

type Model struct {
	cfg         *core.Config
	scanner     *core.Scanner
	engine      *core.Engine
	ctx         context.Context
	cancel      context.CancelFunc
	state       state
	report      *core.Report
	scanErr     error
	menuIdx     int
	scroll      int
	planTitle   string
	plan        []planRow
	planIdx     int
	planRowTops []int
	results     []core.Result
	remaining   int
	resCh       chan core.Result
	execDone    chan []core.Result
	execStop    context.CancelFunc
	input       string
	msg         string
	frame       int
	width       int
	height      int
	// repo details
	picker       []*core.Entry
	pickerIdx    int
	detail       *core.RepoDetail
	fileIdx      int
	focus        int
	actionIdx    int
	commitMsg    string
	diffText     string
	diffFor      string
	diffScroll   int
	history      []core.CommitInfo
	histErr      string
	histScroll   int
	branchIdx    int
	switchTarget string
	commitScroll int
	returnTo     state
	showRaw      bool
}

func New(cfg *core.Config, scanner *core.Scanner, engine *core.Engine) Model {
	ctx, cancel := context.WithCancel(context.Background())
	return Model{cfg: cfg, scanner: scanner, engine: engine,
		ctx: ctx, cancel: cancel, state: stScanning, width: 100, height: 40}
}

func (m Model) Init() tea.Cmd { return tea.Batch(m.scanCmd(), tickCmd()) }

func tickCmd() tea.Cmd {
	return tea.Tick(140*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (m Model) spinner() string { return spinnerFrames[m.frame%len(spinnerFrames)] }

func (m Model) scanCmd() tea.Cmd {
	ws := m.cfg.Workspace
	return func() tea.Msg {
		rep, err := m.scanner.Scan(m.ctx, ws)
		return scanDoneMsg{rep, err}
	}
}

type menuItem struct {
	title   string
	desc    string
	enabled bool
	note    string
}

func (m Model) menu() []menuItem {
	r := m.report
	readyAll, clones, pushAll, localRepos := 0, 0, 0, 0
	if r != nil {
		for _, e := range r.Ready() {
			if e.EligibleAll {
				readyAll++
			}
		}
		for _, e := range r.ReadyPush() {
			if e.EligibleAll {
				pushAll++
			}
		}
		clones = len(r.NotCloned())
		for _, e := range r.Entries {
			if e.Facts != nil && !e.Facts.NonGit && !e.Facts.TempLeftover {
				localRepos++
			}
		}
	}
	gh := r != nil && r.GitHubOK
	note := ""
	if !gh {
		note = "Unavailable: your GitHub sign-in could not be verified. See the warning at the top of the report, fix it, then press r to scan again. Nothing was changed."
	}
	return []menuItem{
		{"Sync all", fmt.Sprintf("download %d missing + update %d ready", clones, readyAll), gh && clones+readyAll > 0, note},
		{"Clone missing", fmt.Sprintf("download %d repo(s) from GitHub", clones), gh && clones > 0, note},
		{"Pull all", fmt.Sprintf("update %d ready repo(s)", readyAll), gh && readyAll > 0, note},
		{"Pull one", "update a single repo you pick", gh, note},
		{"Push all", fmt.Sprintf("upload %d ready repo(s)", pushAll), gh && pushAll > 0, note},
		{"Push one", "upload a single repo you pick", gh, note},
		{"Repo details", fmt.Sprintf("files, commit, history, branches (%d local)", localRepos), localRepos > 0, ""},
		{"Change folder", "currently " + m.cfg.Workspace, true, ""},
		{"Quit", "close sync-all", true, ""},
	}
}

// mouse: wheel scrolls the report/history or moves the selection
// (plan, picker, detail files); click a menu button to select it,
// click it again to open; click a plan row or file row to select it
// (and tick/untick when already selected).
func (m Model) mouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if msg.Action == tea.MouseActionPress &&
		(msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown) {
		delta := 3
		if msg.Button == tea.MouseButtonWheelUp {
			delta = -3
		}
		step := 1
		if delta < 0 {
			step = -1
		}
		switch m.state {
		case stMenu:
			m.scroll = max(0, m.scroll+delta)
		case stPlan, stPullOne, stPushOne:
			m.planIdx = min(max(0, m.planIdx+step), max(0, len(m.plan)-1))
		case stRepoPick:
			m.pickerIdx = min(max(0, m.pickerIdx+step), max(0, len(m.picker)-1))
		case stDetail:
			if m.detail != nil && len(m.detail.Files) > 0 {
				m.fileIdx = min(max(0, m.fileIdx+step), len(m.detail.Files)-1)
				m.focus = focusFiles
				return m, m.diffCmd()
			}
		case stHistory:
			m.histScroll = max(0, m.histScroll+delta)
		case stBranchPick:
			if m.detail != nil {
				m.branchIdx = min(max(0, m.branchIdx+step), max(0, len(m.detail.Branches)-1))
			}
		case stCommitPlan:
			m.commitScroll = max(0, m.commitScroll+delta)
		}
		return m, nil
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	switch m.state {
	case stMenu:
		_, _, menuTop := m.menuLayout()
		row := msg.Y - menuTop - 2 + m.menuStart() // panel border + title line
		if row >= 0 && row < len(m.menu()) {
			if row == m.menuIdx {
				return m.chooseMenu(m.menu()[row])
			}
			m.menuIdx = row
		}
	case stPlan, stPullOne, stPushOne:
		probe := m
		_ = probe.planView() // computes row positions for this size
		m.planRowTops = probe.planRowTops
		for i, top := range m.planRowTops {
			if top > 0 && msg.Y >= top && (i+1 >= len(m.planRowTops) || m.planRowTops[i+1] == 0 || msg.Y < m.planRowTops[i+1]) {
				if i == m.planIdx && m.state == stPlan && m.plan[i].selectable {
					m.plan[i].selected = !m.plan[i].selected
				} else {
					m.planIdx = i
				}
				break
			}
		}
	case stRepoPick:
		if row := msg.Y - m.pickerTop() - 1; row >= 0 {
			idx := row + m.pickerStart()
			if idx < len(m.picker) {
				if idx == m.pickerIdx {
					return m.openDetail(m.picker[idx])
				}
				m.pickerIdx = idx
			}
		}
	case stDetail:
		return m.detailMouse(msg)
	case stBranchPick:
		if m.detail != nil {
			if row := msg.Y - m.branchTop() - 1; row >= 0 && row < len(m.detail.Branches) {
				if row == m.branchIdx {
					return m.pickBranch()
				}
				m.branchIdx = row
			}
		}
	}
	return m, nil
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
	case detailDoneMsg:
		m.detail = msg.detail
		m.fileIdx, m.focus, m.actionIdx = 0, focusFiles, 0
		m.commitMsg, m.diffText, m.diffFor, m.diffScroll = "", "", "", 0
		m.msg = ""
		if m.detail != nil && len(m.detail.Files) > 0 {
			return m, m.diffCmd()
		}
		return m, nil
	case diffDoneMsg:
		if m.detail != nil && len(m.detail.Files) > 0 &&
			m.detail.Files[m.fileIdx].Path == msg.path {
			m.diffText, m.diffFor, m.diffScroll = msg.text, msg.path, 0
		}
		return m, nil
	case historyDoneMsg:
		m.history = msg.commits
		m.histScroll = 0
		if msg.err != nil {
			m.histErr = "History could not be read (" + msg.err.Error() + "). Nothing was changed."
		} else {
			m.histErr = ""
		}
		return m, nil
	case tickMsg:
		m.frame++
		if m.state == stScanning || m.state == stExecuting ||
			(m.state == stDetail && m.detail == nil) ||
			(m.state == stHistory && m.history == nil && m.histErr == "") {
			return m, tickCmd()
		}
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
	case tea.MouseMsg:
		return m.mouse(msg)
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
			m.msg = "Stopping safely: nothing new will start, and the running operation is being stopped. The real state will be rescanned afterwards."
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
			return m, tea.Batch(m.scanCmd(), tickCmd())
		case "1", "2", "3", "4", "5", "6", "7", "8", "9":
			m.menuIdx = int(k[0] - '1')
			return m.chooseMenu(menu[m.menuIdx])
		case "enter":
			return m.chooseMenu(menu[m.menuIdx])
		}
	case stPlan, stPullOne, stPushOne:
		switch k {
		case "esc", "q":
			m.state = m.returnTo
			if m.state == stScanning {
				m.state = stMenu
			}
			m.returnTo = stMenu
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
			if m.state == stPullOne || m.state == stPushOne {
				if len(m.plan) > 0 && m.plan[m.planIdx].selectable {
					row := m.plan[m.planIdx]
					row.selected = true
					m.plan = []planRow{row}
					if row.action == "push" {
						m.planTitle = "Push one — check before it runs"
					} else {
						m.planTitle = "Pull one — check before it runs"
					}
					m.planIdx = 0
					m.state = stPlan
				} else if len(m.plan) > 0 {
					m.msg = "This repo cannot run that action: " + m.plan[m.planIdx].note
				}
				return m, nil
			}
			return m.execute()
		}
	case stRepoPick:
		switch k {
		case "esc", "q":
			m.state = stMenu
		case "up", "k":
			if m.pickerIdx > 0 {
				m.pickerIdx--
			}
		case "down", "j":
			if m.pickerIdx < len(m.picker)-1 {
				m.pickerIdx++
			}
		case "enter":
			if len(m.picker) > 0 {
				return m.openDetail(m.picker[m.pickerIdx])
			}
		}
	case stDetail:
		return m.detailKey(msg)
	case stHistory:
		switch k {
		case "esc", "q":
			m.state = stDetail
		case "up", "k":
			m.histScroll = max(0, m.histScroll-1)
		case "down", "j":
			m.histScroll++
		case "pgup":
			m.histScroll = max(0, m.histScroll-10)
		case "pgdown":
			m.histScroll += 10
		}
	case stBranchPick:
		switch k {
		case "esc", "q":
			m.state = stDetail
		case "up", "k":
			if m.branchIdx > 0 {
				m.branchIdx--
			}
		case "down", "j":
			if m.detail != nil && m.branchIdx < len(m.detail.Branches)-1 {
				m.branchIdx++
			}
		case "enter":
			return m.pickBranch()
		}
	case stCommitPlan:
		switch k {
		case "esc", "q":
			m.state = stDetail
		case "pgup":
			m.commitScroll = max(0, m.commitScroll-10)
		case "pgdown":
			m.commitScroll += 10
		case "enter":
			return m.executeCommit()
		}
	case stSwitchPlan:
		switch k {
		case "esc", "q":
			m.state = stDetail
		case "enter":
			return m.executeSwitch()
		}
	case stExecuting:
		if k == "esc" && m.execStop != nil {
			m.execStop()
			m.msg = "Stopping safely: nothing new will start, and the running operation is being stopped. The real state will be rescanned afterwards."
		}
	case stResults:
		if k == "d" {
			m.showRaw = !m.showRaw
			return m, nil
		}
		if k == "enter" || k == "esc" || k == "r" {
			m.state = stScanning
			m.results = nil
			m.msg = ""
			return m, tea.Batch(m.scanCmd(), tickCmd())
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
				m.msg = "Your folder choice could not be saved (" + err.Error() + "). Nothing was changed; check the path and try again."
				return m, nil
			}
			m.msg = ""
			m.state = stScanning
			return m, tea.Batch(m.scanCmd(), tickCmd())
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
			m.msg = item.note
		} else {
			m.msg = "Nothing to do here right now — there is nothing waiting for this action. Nothing was changed."
		}
		return m, nil
	}
	m.msg = ""
	r := m.report
	switch m.menuIdx {
	case 0: // Sync all
		m.planTitle = "Sync all — check this list before anything happens"
		m.plan = nil
		for _, e := range r.NotCloned() {
			m.plan = append(m.plan, planRow{e, "clone", true, true, ""})
		}
		for _, e := range r.Ready() {
			if e.EligibleAll {
				m.plan = append(m.plan, planRow{e, "pull", true, true, ""})
			} else {
				m.plan = append(m.plan, planRow{e, "pull", false, false, "same repository in two folders — update it with Pull one instead"})
			}
		}
		m.appendBlocked()
		m.state, m.planIdx = stPlan, 0
	case 1: // Clone missing
		m.planTitle = "Clone missing — check this list before anything is downloaded"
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
		m.planTitle = "Pull all — check this list before anything happens"
		m.plan = nil
		for _, e := range r.Ready() {
			if e.EligibleAll {
				m.plan = append(m.plan, planRow{e, "pull", true, true, ""})
			} else {
				m.plan = append(m.plan, planRow{e, "pull", false, false, "same repository in two folders — update it with Pull one instead"})
			}
		}
		m.appendBlocked()
		m.state, m.planIdx = stPlan, 0
	case 3: // Pull one
		m.planTitle = "Pull one — pick the single repo to update"
		m.plan = nil
		for _, e := range r.Entries {
			if e.Facts == nil || e.Facts.NonGit {
				continue
			}
			row := planRow{entry: e, action: "pull"}
			switch e.Status {
			case core.StatusReady:
				row.selectable = true
				commits := "commits"
				if e.Facts.Behind == 1 {
					commits = "commit"
				}
				row.note = fmt.Sprintf("branch %s · %d new %s on GitHub not downloaded yet", e.Facts.Branch, e.Facts.Behind, commits)
				if e.Duplicate {
					row.note += " · same repository also in another folder"
				}
			case core.StatusUpToDate:
				row.note = "already up to date — nothing to download"
			case core.StatusReadyPush:
				row.note = fmt.Sprintf("nothing to download: %d commit(s) here are not uploaded yet — use Push instead", e.Facts.Ahead)
			default:
				row.note = e.Reason
			}
			m.plan = append(m.plan, row)
		}
		m.state, m.planIdx = stPullOne, 0
	case 4: // Push all
		m.planTitle = "Push all — check this list before anything is uploaded"
		m.plan = nil
		for _, e := range r.ReadyPush() {
			if e.EligibleAll {
				m.plan = append(m.plan, planRow{e, "push", true, true, pushNote(e)})
			} else {
				m.plan = append(m.plan, planRow{e, "push", false, false, "same repository in two folders — push it with Push one instead"})
			}
		}
		m.appendPushBlocked()
		m.state, m.planIdx = stPlan, 0
	case 5: // Push one
		m.planTitle = "Push one — pick the single repo to upload"
		m.plan = nil
		for _, e := range r.Entries {
			if e.Facts == nil || e.Facts.NonGit {
				continue
			}
			row := planRow{entry: e, action: "push"}
			if e.Status == core.StatusReadyPush {
				row.selectable = true
				row.note = pushNote(e)
				if e.Duplicate {
					row.note += " · same repository also in another folder"
				}
			} else {
				row.note = pushBlockNote(e)
			}
			m.plan = append(m.plan, row)
		}
		m.state, m.planIdx = stPushOne, 0
	case 6: // Repo details
		m.picker = nil
		for _, e := range r.Entries {
			if e.Facts != nil && !e.Facts.NonGit && !e.Facts.TempLeftover {
				m.picker = append(m.picker, e)
			}
		}
		m.pickerIdx = 0
		m.state = stRepoPick
	case 7:
		m.input = m.cfg.Workspace
		m.state = stChangeFolder
	case 8:
		m.cancel()
		return m, tea.Quit
	}
	return m, nil
}

// appendBlocked lists repos a pull plan will not touch, with reasons.
func (m *Model) appendBlocked() {
	for _, e := range m.report.Entries {
		if e.Facts == nil {
			continue
		}
		switch e.Status {
		case core.StatusBlocked, core.StatusUnknown:
			m.plan = append(m.plan, planRow{e, "pull", false, false, e.Reason})
		case core.StatusReadyPush:
			m.plan = append(m.plan, planRow{e, "pull", false, false,
				fmt.Sprintf("nothing to download: %d commit(s) here are not uploaded yet — use Push instead", e.Facts.Ahead)})
		}
	}
}

// appendPushBlocked lists repos a push plan will not touch.
func (m *Model) appendPushBlocked() {
	for _, e := range m.report.Entries {
		if e.Facts == nil || e.Status == core.StatusReadyPush {
			continue
		}
		m.plan = append(m.plan, planRow{e, "push", false, false, pushBlockNote(e)})
	}
}

// pushNote describes a ready-to-push repo and its exact commits.
func pushNote(e *core.Entry) string {
	f := e.Facts
	commits := "commits"
	if f.Ahead == 1 {
		commits = "commit"
	}
	note := fmt.Sprintf("branch %s · %d %s to upload", f.Branch, f.Ahead, commits)
	if len(f.Unpushed) > 0 {
		note += ": " + strings.Join(f.Unpushed, "; ")
		if f.Ahead > len(f.Unpushed) {
			note += fmt.Sprintf("; … and %d more", f.Ahead-len(f.Unpushed))
		}
	}
	return note
}

// pushBlockNote explains, in plain words, why a repo cannot push.
func pushBlockNote(e *core.Entry) string {
	f := e.Facts
	switch {
	case e.Status == core.StatusUpToDate:
		return "nothing to upload: every commit here is already on GitHub"
	case e.Status == core.StatusReady:
		return fmt.Sprintf("GitHub has %d newer commit(s); pull first, then push", f.Behind)
	case e.Status == core.StatusLocalOnly:
		return "not one of the repositories your GitHub account owns, so sync-all will not upload to it"
	case f.Dirty():
		return "unsaved local work here (" + f.LocalChanges() + "); commit the files you choose in Repo details first — pushing never commits for you"
	case f.Ahead > 0 && f.Behind > 0:
		return "this project and GitHub have both moved on separately; sort it out manually — sync-all never merges or forces"
	default:
		if e.Reason != "" {
			return e.Reason
		}
		return "not in a state sync-all may push"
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
		m.msg = "Nothing is ticked, so nothing will run. Tick at least one item with Space, or press Esc to go back."
		return m, nil
	}
	m.msg = ""
	m.results = nil
	m.showRaw = false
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
	return m, tea.Batch(m.waitResult(), tickCmd())
}

// executeSingle runs one confirmed commit/switch through the same
// executing/results flow as plans.
func (m Model) executeSingle(run func(ctx context.Context) core.Result) (tea.Model, tea.Cmd) {
	m.msg = ""
	m.results = nil
	m.showRaw = false
	m.remaining = 1
	m.resCh = make(chan core.Result, 1)
	m.execDone = make(chan []core.Result, 1)
	ctx, stop := context.WithCancel(m.ctx)
	m.execStop = stop
	resCh, doneCh := m.resCh, m.execDone
	go func() {
		r := run(ctx)
		resCh <- r
		doneCh <- []core.Result{r}
	}()
	m.state = stExecuting
	return m, tea.Batch(m.waitResult(), tickCmd())
}

// actionLabel shows plan/result actions in plain words.
func actionLabel(action string) string {
	switch action {
	case "clone":
		return "download"
	case "pull":
		return "update"
	case "push":
		return "upload"
	case "switch":
		return "branch"
	}
	return action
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
