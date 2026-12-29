package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/erffanhub-00/sync-all/internal/core"
)

// ---- loading commands -------------------------------------------------

func (m Model) openDetail(entry *core.Entry) (tea.Model, tea.Cmd) {
	m.state = stDetail
	m.detail = nil
	m.msg = ""
	scanner, ctx := m.scanner, m.ctx
	ghChecked := m.report != nil && m.report.GitHubOK
	return m, tea.Batch(tickCmd(), func() tea.Msg {
		return detailDoneMsg{scanner.LoadDetail(ctx, entry, ghChecked)}
	})
}

func (m Model) diffCmd() tea.Cmd {
	if m.detail == nil || len(m.detail.Files) == 0 {
		return nil
	}
	facts := m.detail.Entry.Facts
	fc := m.detail.Files[m.fileIdx]
	engine, ctx := m.engine, m.ctx
	return func() tea.Msg {
		return diffDoneMsg{fc.Path, engine.Diff(ctx, facts, fc)}
	}
}

func (m Model) historyCmd() tea.Cmd {
	facts := m.detail.Entry.Facts
	engine, ctx := m.engine, m.ctx
	return func() tea.Msg {
		commits, err := engine.History(ctx, facts)
		return historyDoneMsg{commits, err}
	}
}

// ---- actions ----------------------------------------------------------

type detailAction struct {
	title string
	block string // "" when usable
}

func (m Model) tickedFiles() []core.FileChange {
	var out []core.FileChange
	if m.detail == nil {
		return out
	}
	for _, fc := range m.detail.Files {
		if fc.Ticked && fc.Tickable {
			out = append(out, fc)
		}
	}
	return out
}

func (m Model) detailActions() []detailAction {
	d := m.detail
	commitBlock := d.CommitBlock()
	if commitBlock == "" && len(m.tickedFiles()) == 0 {
		commitBlock = "tick at least one file first (Space)"
	}
	if commitBlock == "" && strings.TrimSpace(m.commitMsg) == "" {
		commitBlock = "write a commit message first (Tab to the message box)"
	}
	historyBlock := ""
	if d.Entry.Facts.HeadSHA == "" {
		historyBlock = "no commits yet — history is empty"
	}
	return []detailAction{
		{"Commit", commitBlock},
		{"Push", d.PushBlock()},
		{"Pull", d.PullBlock()},
		{"History", historyBlock},
		{"Switch branch", d.SwitchBlock()},
		{"Back", ""},
	}
}

func (m Model) activateAction(i int) (tea.Model, tea.Cmd) {
	actions := m.detailActions()
	if i < 0 || i >= len(actions) {
		return m, nil
	}
	m.actionIdx = i
	// Commit with an empty message moves to the message box instead of
	// just refusing: that is the next thing the user must do.
	if i == 0 && m.detail.CommitBlock() == "" && len(m.tickedFiles()) > 0 &&
		strings.TrimSpace(m.commitMsg) == "" {
		m.focus = focusMessage
		m.msg = "Write a short commit message, then press Enter to review the exact plan. Nothing is committed yet."
		return m, nil
	}
	if actions[i].block != "" {
		m.msg = actions[i].title + " is unavailable: " + actions[i].block + ". Nothing was changed."
		return m, nil
	}
	m.msg = ""
	switch i {
	case 0: // Commit -> plan screen, separate confirmation
		m.commitScroll = 0
		m.state = stCommitPlan
	case 1: // Push -> one-item plan
		e := m.detail.Entry
		m.plan = []planRow{{e, "push", true, true, pushNote(e)}}
		m.planTitle = "Push — check before it runs"
		m.planIdx = 0
		m.returnTo = stDetail
		m.state = stPlan
	case 2: // Pull -> one-item plan
		e := m.detail.Entry
		m.plan = []planRow{{e, "pull", true, true,
			fmt.Sprintf("branch %s · %d new commit(s) on GitHub not downloaded yet", e.Facts.Branch, e.Facts.Behind)}}
		m.planTitle = "Pull — check before it runs"
		m.planIdx = 0
		m.returnTo = stDetail
		m.state = stPlan
	case 3: // History
		m.history, m.histErr, m.histScroll = nil, "", 0
		m.state = stHistory
		return m, tea.Batch(m.historyCmd(), tickCmd())
	case 4: // Switch branch
		m.branchIdx = 0
		for i, b := range m.detail.Branches {
			if b.Current {
				m.branchIdx = i
			}
		}
		m.state = stBranchPick
	case 5: // Back
		m.state = stRepoPick
	}
	return m, nil
}

func (m Model) pickBranch() (tea.Model, tea.Cmd) {
	if m.detail == nil || m.branchIdx >= len(m.detail.Branches) {
		return m, nil
	}
	b := m.detail.Branches[m.branchIdx]
	if b.Current {
		m.msg = "That is already the current branch. Nothing was changed."
		return m, nil
	}
	if block := m.detail.SwitchBlock(); block != "" {
		m.msg = "Switch branch is unavailable: " + block + ". Nothing was changed."
		return m, nil
	}
	m.msg = ""
	m.switchTarget = b.Name
	m.state = stSwitchPlan
	return m, nil
}

func (m Model) executeCommit() (tea.Model, tea.Cmd) {
	entry, snapshot := m.detail.Entry, m.detail.Snapshot
	ticked, message, engine := m.tickedFiles(), m.commitMsg, m.engine
	return m.executeSingle(func(ctx context.Context) core.Result {
		return engine.Commit(ctx, entry, snapshot, ticked, message)
	})
}

func (m Model) executeSwitch() (tea.Model, tea.Cmd) {
	entry, snapshot, target, engine := m.detail.Entry, m.detail.Snapshot, m.switchTarget, m.engine
	return m.executeSingle(func(ctx context.Context) core.Result {
		return engine.SwitchBranch(ctx, entry, snapshot, target)
	})
}

// ---- keys -------------------------------------------------------------

func (m Model) detailKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if m.detail == nil {
		if k == "esc" || k == "q" {
			m.state = stRepoPick
		}
		return m, nil
	}
	switch m.focus {
	case focusMessage:
		switch k {
		case "esc":
			m.focus = focusFiles
		case "tab":
			m.focus = focusActions
		case "shift+tab":
			m.focus = focusFiles
		case "backspace":
			if r := []rune(m.commitMsg); len(r) > 0 {
				m.commitMsg = string(r[:len(r)-1])
			}
		case "enter":
			return m.activateAction(0)
		case " ":
			m.commitMsg += " "
		default:
			if len(msg.Runes) > 0 {
				m.commitMsg += string(msg.Runes)
			}
		}
		return m, nil
	case focusActions:
		switch k {
		case "esc":
			m.focus = focusFiles
		case "tab":
			m.focus = focusFiles
		case "shift+tab":
			m.focus = focusMessage
		case "left", "h":
			if m.actionIdx > 0 {
				m.actionIdx--
			}
		case "right", "l":
			if m.actionIdx < len(m.detailActions())-1 {
				m.actionIdx++
			}
		case "enter", " ":
			return m.activateAction(m.actionIdx)
		default:
			return m.detailShortcut(k)
		}
		return m, nil
	default: // focusFiles
		switch k {
		case "esc", "q":
			m.state = stRepoPick
		case "tab":
			m.focus = focusMessage
		case "shift+tab":
			m.focus = focusActions
		case "up", "k":
			if m.fileIdx > 0 {
				m.fileIdx--
				return m, m.diffCmd()
			}
		case "down", "j":
			if m.fileIdx < len(m.detail.Files)-1 {
				m.fileIdx++
				return m, m.diffCmd()
			}
		case "pgup":
			m.diffScroll = max(0, m.diffScroll-10)
		case "pgdown":
			m.diffScroll += 10
		case " ":
			if len(m.detail.Files) > 0 {
				fc := &m.detail.Files[m.fileIdx]
				if fc.Tickable {
					fc.Ticked = !fc.Ticked
					m.msg = ""
				} else {
					m.msg = fc.Path + " cannot be ticked: " + fc.Note
				}
			}
		case "enter":
			m.focus = focusActions
		default:
			return m.detailShortcut(k)
		}
		return m, nil
	}
}

func (m Model) detailShortcut(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "c":
		return m.activateAction(0)
	case "p":
		return m.activateAction(1)
	case "u":
		return m.activateAction(2)
	case "h":
		return m.activateAction(3)
	case "b":
		return m.activateAction(4)
	}
	return m, nil
}

// ---- layout -----------------------------------------------------------

type detailLayout struct {
	headerH, msgH, bodyH int
	filesW, diffW        int
	stacked              bool
	filesH, diffH        int
	messageH, actionsH   int
	footerH              int
}

func (m Model) layout() detailLayout {
	l := detailLayout{headerH: 4, messageH: 3, actionsH: 4}
	if m.height < 22 {
		l.headerH, l.actionsH = 3, 3
	}
	if m.msg != "" {
		l.msgH = min(2, len(wrapLine(m.msg, m.width-4)))
	}
	l.footerH = lipgloss.Height(m.detailFooter())
	l.bodyH = max(4, m.height-l.headerH-l.msgH-l.messageH-l.actionsH-l.footerH)
	if m.width >= 90 {
		l.filesW = m.width * 55 / 100
		l.diffW = m.width - l.filesW
		l.filesH, l.diffH = l.bodyH, l.bodyH
	} else {
		l.stacked = true
		l.filesW, l.diffW = m.width, m.width
		if m.height < 22 {
			l.filesH, l.diffH = l.bodyH, 0
		} else {
			l.filesH = max(4, l.bodyH*55/100)
			l.diffH = l.bodyH - l.filesH
		}
	}
	return l
}

func (m Model) fileRowsVisible() int {
	l := m.layout()
	return max(1, l.filesH-3) // border + title
}

func (m Model) fileStart() int {
	vis := m.fileRowsVisible()
	if m.fileIdx >= vis {
		return m.fileIdx - vis + 1
	}
	return 0
}

func (m Model) detailMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.detail == nil {
		return m, nil
	}
	l := m.layout()
	bodyTop := l.headerH + l.msgH
	// File rows.
	if msg.Y >= bodyTop+2 && msg.Y < bodyTop+l.filesH-1 && msg.X < l.filesW {
		idx := m.fileStart() + (msg.Y - bodyTop - 2)
		if idx >= 0 && idx < len(m.detail.Files) {
			if idx == m.fileIdx {
				fc := &m.detail.Files[idx]
				if fc.Tickable {
					fc.Ticked = !fc.Ticked
					m.msg = ""
				} else {
					m.msg = fc.Path + " cannot be ticked: " + fc.Note
				}
			} else {
				m.fileIdx = idx
				m.focus = focusFiles
				return m, m.diffCmd()
			}
		}
		return m, nil
	}
	// Message box.
	msgTop := bodyTop + l.bodyH
	if msg.Y >= msgTop && msg.Y < msgTop+l.messageH {
		m.focus = focusMessage
		return m, nil
	}
	// Action buttons (first line of the actions panel).
	actTop := msgTop + l.messageH
	if msg.Y == actTop+1 {
		x := 2 // border + padding
		for i, a := range m.detailActions() {
			w := len([]rune("[ " + a.title + " ]"))
			if msg.X >= x && msg.X < x+w {
				m.focus = focusActions
				if i == m.actionIdx {
					return m.activateAction(i)
				}
				m.actionIdx = i
				return m, nil
			}
			x += w + 2
		}
	}
	return m, nil
}

// ---- picker / branch list geometry ------------------------------------

func (m Model) pickerHeaderH() int { return 4 }
func (m Model) pickerVisible() int {
	return max(1, m.height-m.pickerHeaderH()-1-2) // header, footer, panel border
}
func (m Model) pickerStart() int {
	vis := m.pickerVisible()
	if m.pickerIdx >= vis {
		return m.pickerIdx - vis + 1
	}
	return 0
}

// pickerTop is the Y of the first picker row.
func (m Model) pickerTop() int { return m.pickerHeaderH() + 1 }

// branchTop is the Y of the first branch row.
func (m Model) branchTop() int { return m.pickerHeaderH() + 1 }

// ---- views ------------------------------------------------------------

func entryStateLine(e *core.Entry) string {
	f := e.Facts
	if f == nil {
		return e.Status.String()
	}
	parts := []string{e.Status.String()}
	if f.Branch != "" {
		parts = append(parts, "branch "+f.Branch)
	}
	if f.Ahead > 0 {
		parts = append(parts, fmt.Sprintf("↑%d unpushed", f.Ahead))
	}
	if f.Behind > 0 {
		parts = append(parts, fmt.Sprintf("↓%d behind", f.Behind))
	}
	if f.Dirty() {
		parts = append(parts, "unsaved: "+f.LocalChanges())
	}
	return strings.Join(parts, " · ")
}

func (m Model) pickerView() string {
	head := panel("", accent, []string{
		titleStyle.Render("Repo details — pick a repository"),
		dimStyle.Render("Changed files, commit, push/pull, history and branches. Opening a repo changes nothing."),
	}, m.width)
	vis := m.pickerVisible()
	start := m.pickerStart()
	var rows []string
	for i := start; i < len(m.picker) && len(rows) < vis; i++ {
		e := m.picker[i]
		arrow := "  "
		if i == m.pickerIdx {
			arrow = "❯ "
		}
		plain := fmt.Sprintf("%s%-24s %s", arrow, e.Name(), entryStateLine(e))
		plain = truncate(plain, m.width-4)
		if i == m.pickerIdx {
			rows = append(rows, lipgloss.NewStyle().Bold(true).Foreground(selFg).Background(selBg).Width(m.width-4).Render(plain))
		} else {
			rows = append(rows, plain)
		}
	}
	for len(rows) < vis {
		rows = append(rows, "")
	}
	foot := footer(m.width, keyChip("↑↓/wheel", "choose"), keyChip("Enter", "open details"),
		keyChip("Esc", "back"))
	return head + "\n" + panel("", borderC, rows, m.width) + "\n" + foot
}

func (m Model) detailFooter() string {
	if m.height < 22 {
		return footer(m.width, keyChip("Space", "tick"), keyChip("Tab", "message/actions"),
			keyChip("Esc", "back"))
	}
	return footer(m.width,
		keyChip("↑↓/wheel", "file"), keyChip("Space", "tick/untick"),
		keyChip("Tab", "message/actions"), keyChip("c/p/u/h/b", "commit/push/pull/history/branch"),
		keyChip("PgDn", "diff"), keyChip("Esc", "back"))
}

func (m Model) detailView() string {
	if m.detail == nil {
		box := panel("◆ sync-all", accent, []string{
			boldSt(accent).Render(m.spinner()) + " " + titleStyle.Render("Reading this repository — please wait…"),
			"",
			dimStyle.Render("Checking changed files, branches and state. Nothing is being changed."),
		}, min(m.width, 84))
		return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
			"\n" + footer(m.width, keyChip("Esc", "back"))
	}
	d := m.detail
	f := d.Entry.Facts
	l := m.layout()
	inner := m.width - 4

	// Header.
	title := boldSt(accent).Render("◆ "+f.Name) + "  " + dimStyle.Render(entryStateLine(d.Entry))
	headBody := []string{truncate(title, inner)}
	if l.headerH == 4 {
		line2 := dimStyle.Render(f.Path)
		if ro := d.ReadOnlyReason(); ro != "" {
			line2 = boldSt(yellow).Render("Read-only: ") + ro
		} else if d.LoadErr != "" {
			line2 = errStyle.Render(d.LoadErr)
		}
		headBody = append(headBody, truncate(line2, inner))
	}
	var b strings.Builder
	b.WriteString(panel("", accent, headBody, m.width) + "\n")
	if m.msg != "" {
		for _, line := range wrapLine(m.msg, inner)[:l.msgH] {
			b.WriteString(errStyle.Render(line) + "\n")
		}
	}

	// Files panel.
	filesPanel := m.filesPanel(l)
	if l.stacked {
		b.WriteString(filesPanel + "\n")
		if l.diffH > 0 {
			b.WriteString(m.diffPanel(l) + "\n")
		}
	} else {
		b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, filesPanel, m.diffPanel(l)) + "\n")
	}

	// Message panel.
	msgLabel := "Commit message: "
	if m.focus == focusMessage {
		msgLabel = boldSt(green).Render("▶ Commit message: ")
	} else {
		msgLabel = dimStyle.Render(msgLabel)
	}
	cursor := ""
	if m.focus == focusMessage {
		cursor = "▌"
	}
	b.WriteString(panel("", borderC, []string{
		truncate(msgLabel+m.commitMsg+cursor, inner),
	}, m.width) + "\n")

	// Actions panel.
	var buttons []string
	for i, a := range m.detailActions() {
		label := "[ " + a.title + " ]"
		switch {
		case i == m.actionIdx && m.focus == focusActions:
			buttons = append(buttons, lipgloss.NewStyle().Bold(true).Foreground(selFg).Background(selBg).Render(label))
		case a.block != "":
			buttons = append(buttons, dimStyle.Render(label))
		case i == m.actionIdx:
			buttons = append(buttons, boldSt(accent).Render(label))
		default:
			buttons = append(buttons, boldSt(textC).Render(label))
		}
	}
	actBody := []string{truncate(strings.Join(buttons, "  "), inner)}
	if l.actionsH == 4 {
		a := m.detailActions()[m.actionIdx]
		reason := ""
		if a.block != "" {
			reason = dimStyle.Render(a.title + " unavailable: " + a.block)
		} else if len(m.tickedFiles()) > 0 {
			reason = dimStyle.Render(fmt.Sprintf("%d file(s) ticked for the next commit. Commit and push are always separate confirmations.", len(m.tickedFiles())))
		}
		actBody = append(actBody, truncate(reason, inner))
	}
	b.WriteString(panel("", accent, actBody, m.width) + "\n")
	b.WriteString(m.detailFooter())
	return b.String()
}

func (m Model) filesPanel(l detailLayout) string {
	d := m.detail
	inner := l.filesW - 4
	vis := m.fileRowsVisible()
	start := m.fileStart()
	var rows []string
	if len(d.Files) == 0 {
		rows = append(rows, dimStyle.Render("No changed files — the working tree is clean."))
	}
	for i := start; i < len(d.Files) && len(rows) < vis; i++ {
		fc := d.Files[i]
		arrow := "  "
		if i == m.fileIdx {
			arrow = "❯ "
		}
		box := "[-]"
		if fc.Tickable {
			if fc.Ticked {
				box = "[x]"
			} else {
				box = "[ ]"
			}
		}
		stats := ""
		if fc.Binary {
			stats = "binary"
		} else if fc.Added > 0 || fc.Deleted > 0 {
			stats = fmt.Sprintf("+%d −%d", fc.Added, fc.Deleted)
		}
		tags := ""
		switch {
		case fc.Sensitive:
			tags = " ⚠ secret?"
		case fc.TooLarge:
			tags = " ⚠ too large"
		case fc.LargeWarn:
			tags = " ⚠ large"
		case fc.Submodule:
			tags = " submodule"
		case fc.Unmerged:
			tags = " ⚠ conflict"
		case fc.LineEndingOnly:
			tags = " line-endings only"
		}
		path := fc.Path
		if fc.OrigPath != "" {
			path = fc.OrigPath + " → " + fc.Path
		}
		plain := fmt.Sprintf("%s%s %s %s %s%s", arrow, box, fc.Letter, path, stats, tags)
		plain = truncate(plain, inner)
		if i == m.fileIdx && m.focus == focusFiles {
			rows = append(rows, lipgloss.NewStyle().Bold(true).Foreground(selFg).Background(selBg).Width(inner).Render(plain))
		} else if !fc.Tickable {
			rows = append(rows, dimStyle.Render(plain))
		} else {
			rows = append(rows, plain)
		}
	}
	for len(rows) < vis {
		rows = append(rows, "")
	}
	title := fmt.Sprintf("Changed files (%d) — tick what goes into the commit", len(d.Files))
	return panel(truncate(title, inner), cyan, rows, l.filesW)
}

func (m Model) diffPanel(l detailLayout) string {
	inner := l.diffW - 4
	vis := max(1, l.diffH-3)
	title := "Diff preview"
	var lines []string
	if m.detail != nil && len(m.detail.Files) > 0 {
		fc := m.detail.Files[m.fileIdx]
		title = "Diff: " + fc.Path
		if fc.Note != "" {
			for _, line := range wrapLine("⚠ "+fc.Note, inner) {
				lines = append(lines, boldSt(yellow).Render(line))
			}
			lines = append(lines, "")
		}
	}
	if m.diffText == "" {
		lines = append(lines, dimStyle.Render("Select a file to preview its changes."))
	} else {
		for _, line := range strings.Split(m.diffText, "\n") {
			lines = append(lines, colorDiffLine(truncate(line, inner)))
		}
	}
	start := min(m.diffScroll, max(0, len(lines)-vis))
	end := min(len(lines), start+vis)
	body := append([]string{}, lines[start:end]...)
	for len(body) < vis {
		body = append(body, "")
	}
	return panel(truncate(title, inner), magenta, body, l.diffW)
}

func colorDiffLine(line string) string {
	switch {
	case strings.HasPrefix(line, "+ ") || (strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++")):
		return st(green).Render(line)
	case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
		return st(red).Render(line)
	case strings.HasPrefix(line, "@@"):
		return st(cyan).Render(line)
	case strings.HasPrefix(line, "diff ") || strings.HasPrefix(line, "index "):
		return dimStyle.Render(line)
	}
	return line
}

func (m Model) historyView() string {
	f := m.detail.Entry.Facts
	head := panel("", accent, []string{
		titleStyle.Render("History — " + f.Name),
		dimStyle.Render("Last 50 commits. ↑ means not uploaded to GitHub yet."),
	}, m.width)
	vis := max(1, m.height-4-1-2)
	var lines []string
	switch {
	case m.histErr != "":
		lines = append(lines, errStyle.Render(m.histErr))
	case m.history == nil:
		lines = append(lines, boldSt(accent).Render(m.spinner())+" Reading history…")
	case len(m.history) == 0:
		lines = append(lines, dimStyle.Render("No commits yet."))
	default:
		for _, c := range m.history {
			mark := "  "
			if c.Unpushed {
				mark = boldSt(magenta).Render("↑ ")
			}
			line := fmt.Sprintf("%s%s  %s — %s, %s", mark, boldSt(cyan).Render(c.ShortSHA),
				c.Subject, c.Author, c.When)
			if c.NoUpstream {
				line += dimStyle.Render(" (no GitHub branch linked)")
			}
			lines = append(lines, truncate(line, m.width-4))
		}
	}
	start := min(m.histScroll, max(0, len(lines)-vis))
	end := min(len(lines), start+vis)
	body := append([]string{}, lines[start:end]...)
	for len(body) < vis {
		body = append(body, "")
	}
	foot := footer(m.width, keyChip("↑↓/wheel/PgDn", "scroll"), keyChip("Esc", "back to details"))
	return head + "\n" + panel("", borderC, body, m.width) + "\n" + foot
}

func (m Model) branchView() string {
	f := m.detail.Entry.Facts
	head := panel("", accent, []string{
		titleStyle.Render("Switch branch — " + f.Name),
		dimStyle.Render("Only existing local branches. Nothing switches until you confirm on the next screen."),
	}, m.width)
	vis := m.pickerVisible()
	var rows []string
	for i, br := range m.detail.Branches {
		if len(rows) >= vis {
			break
		}
		arrow := "  "
		if i == m.branchIdx {
			arrow = "❯ "
		}
		cur := ""
		if br.Current {
			cur = "  (current)"
		}
		up := ""
		if br.Upstream != "" {
			up = " → " + br.Upstream
		}
		plain := truncate(fmt.Sprintf("%s%-24s %s%s%s", arrow, br.Name, br.ShortSHA, up, cur), m.width-4)
		if i == m.branchIdx {
			rows = append(rows, lipgloss.NewStyle().Bold(true).Foreground(selFg).Background(selBg).Width(m.width-4).Render(plain))
		} else {
			rows = append(rows, plain)
		}
	}
	for len(rows) < vis {
		rows = append(rows, "")
	}
	var b strings.Builder
	b.WriteString(head + "\n" + panel("", borderC, rows, m.width) + "\n")
	if m.msg != "" {
		b.WriteString(errStyle.Render(truncate(m.msg, m.width-4)) + "\n")
	}
	b.WriteString(footer(m.width, keyChip("↑↓/wheel", "choose"), keyChip("Enter", "review switch"),
		keyChip("Esc", "back")))
	return b.String()
}

func (m Model) commitPlanView() string {
	ticked := m.tickedFiles()
	head := panel("", accent, []string{
		titleStyle.Render(fmt.Sprintf("Commit — check this exact list (%d file(s))", len(ticked))),
		boldSt(textC).Render("Message: ") + truncate(m.commitMsg, m.width-14),
		dimStyle.Render("Only these files will be committed. Unticked files stay untouched. Pushing is a separate step."),
	}, m.width)
	vis := max(1, m.height-lipgloss.Height(head)-1-2)
	if m.msg != "" {
		vis--
	}
	var lines []string
	for _, fc := range ticked {
		stats := ""
		if fc.Binary {
			stats = "binary"
		} else if fc.Added > 0 || fc.Deleted > 0 {
			stats = fmt.Sprintf("+%d −%d", fc.Added, fc.Deleted)
		}
		line := fmt.Sprintf("[x] %s %s %s", fc.Letter, fc.Path, stats)
		if fc.Sensitive {
			line += boldSt(red).Render("  ⚠ looks like a secret — you ticked it yourself")
		}
		if fc.LargeWarn {
			line += boldSt(yellow).Render(fmt.Sprintf("  ⚠ large file (%.0f MB)", float64(fc.Size)/(1<<20)))
		}
		lines = append(lines, truncate(line, m.width-4))
	}
	start := min(m.commitScroll, max(0, len(lines)-vis))
	end := min(len(lines), start+vis)
	body := append([]string{}, lines[start:end]...)
	for len(body) < vis {
		body = append(body, "")
	}
	confirm := lipgloss.NewStyle().Bold(true).Foreground(selFg).
		Background(lipgloss.Color("2")).Render(" Enter  CONFIRM and commit ticked files ")
	foot := footer(m.width, confirm, keyChip("Esc", "back, change nothing"))
	var b strings.Builder
	b.WriteString(head + "\n" + panel("", borderC, body, m.width) + "\n")
	if m.msg != "" {
		b.WriteString(errStyle.Render(truncate(m.msg, m.width-4)) + "\n")
	}
	b.WriteString(foot)
	return b.String()
}

func (m Model) switchPlanView() string {
	f := m.detail.Entry.Facts
	untracked := f.Untracked
	body := []string{
		titleStyle.Render(fmt.Sprintf("Switch branch: %s → %s", f.Branch, m.switchTarget)),
		"",
	}
	for _, line := range wrapLine("Tracked files are clean, so switching cannot overwrite your work. Sync-all never stashes and never creates or deletes branches.", m.width-4) {
		body = append(body, line)
	}
	if untracked > 0 {
		body = append(body, "")
		for _, line := range wrapLine(fmt.Sprintf("⚠ %d untracked file(s) will stay where they are. If one would be overwritten by the other branch, git will refuse the switch safely and nothing will change.", untracked), m.width-4) {
			body = append(body, boldSt(yellow).Render(line))
		}
	}
	confirm := lipgloss.NewStyle().Bold(true).Foreground(selFg).
		Background(lipgloss.Color("2")).Render(" Enter  CONFIRM switch ")
	foot := footer(m.width, confirm, keyChip("Esc", "back, change nothing"))
	box := panel("Switch branch — check before it runs", accent, body, min(m.width, 84))
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) + "\n" + foot
}
