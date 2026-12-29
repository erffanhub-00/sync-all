package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/erffanhub-00/sync-all/internal/core"
)

// Plain ANSI palette (bright variants), same approach as
// cheat-terminal: no terminal color queries, readable on dark
// terminals and still legible on light ones.
var (
	accent  = lipgloss.Color("12") // bright blue
	cyan    = lipgloss.Color("14") // bright cyan
	green   = lipgloss.Color("10") // bright green
	yellow  = lipgloss.Color("11") // bright yellow
	red     = lipgloss.Color("9")  // bright red
	magenta = lipgloss.Color("13") // bright magenta
	borderC = lipgloss.Color("8")  // gray
	dimC    = lipgloss.Color("7")  // light gray
	textC   = lipgloss.Color("15") // white
	selBg   = lipgloss.Color("4")  // blue, selected row
	selFg   = lipgloss.Color("15") // white on selected
)

func st(c lipgloss.TerminalColor) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(c)
}
func boldSt(c lipgloss.TerminalColor) lipgloss.Style { return st(c).Bold(true) }

var (
	titleStyle = boldSt(textC)
	dimStyle   = st(dimC)
	errStyle   = boldSt(red)
)

// panel renders a rounded-border window of exactly totalWidth columns.
// Title (may be "") is the first line inside, colored; body lines must
// already be wrapped to totalWidth-4.
func panel(title string, titleColor lipgloss.TerminalColor, body []string, totalWidth int) string {
	if totalWidth < 24 {
		totalWidth = 24
	}
	lines := body
	if title != "" {
		lines = append([]string{boldSt(titleColor).Render(title)}, body...)
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(titleColor).
		Padding(0, 1).
		Width(totalWidth - 2). // lipgloss Width includes padding; +2 border = totalWidth
		Render(strings.Join(lines, "\n"))
}

// keyChip is a footer key hint: [Enter] open
func keyChip(key, label string) string {
	return boldSt(accent).Render("["+key+"]") + " " + st(textC).Render(label)
}

// footer joins key chips, wrapping onto a second line when narrow.
func footer(width int, chips ...string) string {
	var lines []string
	cur := ""
	for _, c := range chips {
		if cur == "" {
			cur = c
		} else if lipgloss.Width(cur)+3+lipgloss.Width(c) > width {
			lines = append(lines, cur)
			cur = c
		} else {
			cur += "   " + c
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return strings.Join(lines, "\n")
}

func (m Model) View() string {
	if m.width < 50 || m.height < 15 {
		return panel("sync-all", accent, []string{
			"This window is too small to show sync-all safely.",
			"Make the terminal bigger (at least 50x15), or press q to quit.",
		}, max(m.width, 24)) + "\n" + footer(m.width, keyChip("q", "quit"))
	}
	var v string
	switch m.state {
	case stScanning:
		v = m.scanView()
	case stChangeFolder:
		v = m.folderView()
	case stPlan, stPullOne, stPushOne:
		v = m.planView()
	case stRepoPick:
		v = m.pickerView()
	case stDetail:
		v = m.detailView()
	case stHistory:
		v = m.historyView()
	case stBranchPick:
		v = m.branchView()
	case stCommitPlan:
		v = m.commitPlanView()
	case stSwitchPlan:
		v = m.switchPlanView()
	case stExecuting, stResults:
		v = m.resultsView()
	default:
		v = m.menuView()
	}
	// Never overflow the terminal height; keep the footer visible.
	lines := strings.Split(v, "\n")
	if len(lines) > m.height {
		lines = append(lines[:m.height-1], lines[len(lines)-1])
		v = strings.Join(lines, "\n")
	}
	return v
}

// header is the top window: app, folder, account and summary chips.
func (m Model) header() string {
	w := m.width
	inner := w - 4
	left := boldSt(accent).Render("◆ sync-all") + "  " + dimStyle.Render("projects folder:") + " " + boldSt(textC).Render(m.cfg.Workspace)
	var right string
	if m.width < 75 {
		right = ""
	} else if m.report != nil && m.report.GitHubOK {
		owned := 0
		for _, e := range m.report.Entries {
			if e.GH != nil {
				owned++
			}
		}
		right = dimStyle.Render("GitHub:") + " " + boldSt(cyan).Render(m.report.Account) +
			dimStyle.Render(fmt.Sprintf(" · %d repositories", owned))
	} else if m.report != nil {
		right = boldSt(yellow).Render("⚠ GitHub not checked")
	}
	if lipgloss.Width(left) > inner {
		left = truncate("◆ sync-all  projects folder: "+m.cfg.Workspace, inner)
	}
	line1 := left
	if right != "" && lipgloss.Width(left)+2+lipgloss.Width(right) <= inner {
		line1 = left + strings.Repeat(" ", inner-lipgloss.Width(left)-lipgloss.Width(right)) + right
	} else if right != "" {
		line1 = left + "\n" + right
	}
	body := []string{line1}
	if m.report != nil && m.height >= 22 {
		body = append(body, m.summaryChips(inner))
	}
	return panel("", accent, body, w)
}

// summaryChips: ✓ 16 up to date · ↓ 1 ready · + 1 missing · ! 2 need attention
func (m Model) summaryChips(width int) string {
	r := m.report
	blocked := 0
	for _, e := range r.Entries {
		if e.Status == core.StatusBlocked || e.Status == core.StatusUnknown {
			blocked++
		}
	}
	chip := func(icon string, c lipgloss.TerminalColor, n int, label string) string {
		return boldSt(c).Render(fmt.Sprintf("%s %d", icon, n)) + " " + dimStyle.Render(label)
	}
	if width < 70 {
		return boldSt(green).Render(fmt.Sprintf("✓%d up", len(r.ByStatus(core.StatusUpToDate)))) +
			dimStyle.Render(" · ") + boldSt(green).Render(fmt.Sprintf("↓%d ready", len(r.Ready()))) +
			dimStyle.Render(" · ") + boldSt(magenta).Render(fmt.Sprintf("↑%d push", len(r.ReadyPush()))) +
			dimStyle.Render(" · ") + boldSt(cyan).Render(fmt.Sprintf("+%d new", len(r.NotCloned()))) +
			dimStyle.Render(" · ") + boldSt(yellow).Render(fmt.Sprintf("!%d check", blocked))
	}
	parts := []string{
		chip("✓", green, len(r.ByStatus(core.StatusUpToDate)), "up to date"),
		chip("↓", green, len(r.Ready()), "ready"),
		chip("↑", magenta, len(r.ReadyPush()), "to push"),
		chip("+", cyan, len(r.NotCloned()), "missing"),
		chip("!", yellow, blocked, "attention"),
	}
	s := strings.Join(parts, dimStyle.Render("  ·  "))
	if lipgloss.Width(s) > width {
		s = strings.Join(parts[:3], dimStyle.Render("  ·  ")) + "\n" +
			strings.Join(parts[3:], dimStyle.Render("  ·  "))
	}
	return s
}

func (m Model) scanView() string {
	w := min(m.width, 84)
	inner := w - 4
	lines := []string{
		boldSt(accent).Render(m.spinner()) + " " + titleStyle.Render("Checking your projects — please wait…"),
		"",
		dimStyle.Render("Projects folder:") + " " + boldSt(textC).Render(m.cfg.Workspace),
		"",
		"Right now sync-all is:",
	}
	for i, step := range []string{
		"Looking at the project folders on this computer",
		"Asking GitHub which repositories your account owns",
		"Checking each project for new commits, unsaved local work and problems",
	} {
		for j, l := range wrapLine(step, inner-5) {
			if j == 0 {
				lines = append(lines, "  "+boldSt(cyan).Render(fmt.Sprintf("%d.", i+1))+" "+l)
			} else {
				lines = append(lines, "     "+l)
			}
		}
	}
	lines = append(lines, "")
	for _, l := range wrapLine("This is only a check: nothing is downloaded, updated or changed until you see the report and confirm a plan yourself.", inner) {
		lines = append(lines, st(green).Render(l))
	}
	box := panel("◆ sync-all", accent, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width, keyChip("q", "quit"))
}

func (m Model) folderView() string {
	w := min(m.width, 84)
	inner := w - 4
	lines := []string{}
	for _, l := range wrapLine("Type the folder that contains your project folders, for example E:\\projects — then press Enter to save it and scan again.", inner) {
		lines = append(lines, l)
	}
	lines = append(lines, "")
	input := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).
		Padding(0, 1).Width(inner - 2).Render(m.input + "▌")
	lines = append(lines, strings.Split(input, "\n")...)
	if m.msg != "" {
		lines = append(lines, "")
		for _, l := range wrapLine(m.msg, inner) {
			lines = append(lines, errStyle.Render(l))
		}
	}
	box := panel("Change projects folder", accent, lines, w)
	return lipgloss.Place(m.width, m.height-1, lipgloss.Center, lipgloss.Center, box) +
		"\n" + footer(m.width, keyChip("Enter", "save + scan again"), keyChip("Esc", "back without changing"))
}

// reportLines builds the colored section panels of the report as lines
// that can scroll inside the report window.
func (m Model) reportLines() []string {
	r := m.report
	inner := m.width - 4 // inside outer panel
	secW := inner        // section panels span the inner width
	bodyW := secW - 4
	var out []string
	add := func(s string) { out = append(out, strings.Split(s, "\n")...) }
	section := func(title string, c lipgloss.TerminalColor, entries []*core.Entry, line func(*core.Entry) string) {
		if len(entries) == 0 {
			return
		}
		var body []string
		for _, e := range entries {
			body = append(body, wrapLines(strings.Split(line(e), "\n"), bodyW)...)
		}
		add(panel(fmt.Sprintf("%s (%d)", title, len(entries)), c, body, secW))
	}
	if !r.GitHubOK {
		var body []string
		for _, l := range []string{
			"Warning: GitHub could not be checked. " + r.GitHubNote,
			"The list below only shows what is on this computer. Anything that needs GitHub is marked unknown — it is NOT confirmed up to date. Nothing was changed.",
			"Fix the problem above, then press r to scan again.",
		} {
			body = append(body, wrapLine(l, bodyW)...)
		}
		add(panel("⚠ GitHub not checked", yellow, body, secW))
	}
	for _, l := range r.Leftovers {
		var body []string
		body = append(body, wrapLine(fmt.Sprintf("! Leftover temporary folder %s from an interrupted download.", l), bodyW)...)
		body = append(body, wrapLine("What to do: look inside it; if you do not need it, delete it yourself.", bodyW)...)
		add(panel("Leftover folder", yellow, body, secW))
	}
	section("↓ Ready to update — new commits on GitHub, safe to download", green, r.Ready(), func(e *core.Entry) string {
		f := e.Facts
		commits := "commits"
		if f.Behind == 1 {
			commits = "commit"
		}
		s := fmt.Sprintf("%s %-24s branch %s · %d new %s on GitHub not downloaded yet",
			boldSt(green).Render("↓"), f.Name, f.Branch, f.Behind, commits)
		if e.Duplicate {
			s += " · the same repository also exists in another folder, so update it with Pull one"
		}
		if f.Stash > 0 {
			s += fmt.Sprintf(" · %d saved stash(es) kept aside, untouched", f.Stash)
		}
		return s
	})
	section("↑ Ready to push — commits on this computer, safe to upload", magenta, r.ReadyPush(), func(e *core.Entry) string {
		f := e.Facts
		commits := "commits"
		if f.Ahead == 1 {
			commits = "commit"
		}
		s := fmt.Sprintf("%s %-24s branch %s · %d %s not uploaded to GitHub yet",
			boldSt(magenta).Render("↑"), f.Name, f.Branch, f.Ahead, commits)
		if e.Duplicate {
			s += " · the same repository also exists in another folder, so push it with Push one"
		}
		for _, c := range f.Unpushed {
			s += "\n      " + dimStyle.Render(c)
		}
		return s
	})
	section("+ On GitHub but not on this computer yet", cyan, r.NotCloned(), func(e *core.Entry) string {
		vis := "public"
		if e.GH.Private {
			vis = "private"
		}
		return fmt.Sprintf("%s %-24s %s repository · main branch: %s",
			boldSt(cyan).Render("+"), e.GH.Name, vis, e.GH.DefaultBranch)
	})
	var blocked []*core.Entry
	for _, e := range r.Entries {
		if e.Status == core.StatusBlocked || e.Status == core.StatusUnknown {
			blocked = append(blocked, e)
		}
	}
	section("! Needs your attention — sync-all will not touch these", yellow, blocked, func(e *core.Entry) string {
		s := fmt.Sprintf("%s %-24s %s", boldSt(yellow).Render("!"), e.Name(), e.Reason)
		if e.Facts != nil && e.Facts.Stash > 0 {
			s += fmt.Sprintf(" · %d saved stash(es) kept aside, untouched", e.Facts.Stash)
		}
		if e.Hint != "" {
			s += "\n      " + boldSt(magenta).Render("What to do:") + " " + e.Hint
		}
		return s
	})
	section("· Only on this computer (not in your GitHub account)", dimC, r.ByStatus(core.StatusLocalOnly), func(e *core.Entry) string {
		f := e.Facts
		s := fmt.Sprintf("· %-24s %s", f.Name, e.Reason)
		if f.Dirty() {
			s += " · unsaved local work: " + f.LocalChanges()
		}
		return s
	})
	if up := r.ByStatus(core.StatusUpToDate); len(up) > 0 {
		names := make([]string, len(up))
		for i, e := range up {
			names[i] = e.Name()
		}
		body := wrapLine(strings.Join(names, ", "), bodyW)
		for i := range body {
			body[i] = dimStyle.Render(body[i])
		}
		add(panel(fmt.Sprintf("✓ Already up to date — nothing to do (%d)", len(up)), green, body, secW))
	}
	return out
}

// layout heights for the menu screen; shared by View and mouse clicks.
func (m Model) menuLayout() (headerH, reportH, menuTop int) {
	headerH = lipgloss.Height(m.header())
	if m.height < 22 {
		// Compact: header + summary line + menu + footer, no report window.
		return headerH, 1, headerH + 1
	}
	menuH := m.menuVisibleRows() + 3 // rows + title + border
	msgH := 0
	if m.msg != "" {
		msgH = len(wrapLine(m.msg, m.width-4))
	}
	footH := lipgloss.Height(m.menuFooter())
	reportH = m.height - headerH - menuH - msgH - footH
	if reportH < 5 {
		reportH = 5
	}
	menuTop = headerH + reportH + msgH
	return
}

// menuVisibleRows caps the menu window on short terminals; the
// selected row is always kept visible (see menuStart).
func (m Model) menuVisibleRows() int {
	n := len(m.menu())
	if m.height >= 22 {
		return n
	}
	headerH := lipgloss.Height(m.header())
	msgH := 0
	if m.msg != "" {
		msgH = len(wrapLine(m.msg, m.width-4))
	}
	rows := m.height - headerH - 1 - msgH - 1 - 3 // summary, footer, panel title+border
	if rows < 3 {
		rows = 3
	}
	if rows > n {
		rows = n
	}
	return rows
}

func (m Model) menuStart() int {
	vis := m.menuVisibleRows()
	if m.menuIdx >= vis {
		return m.menuIdx - vis + 1
	}
	return 0
}

func (m Model) menuFooter() string {
	if m.height < 22 {
		return footer(m.width, keyChip("↑↓", "choose"), keyChip("Enter", "open"), keyChip("q", "quit"))
	}
	return footer(m.width,
		keyChip("↑↓", "choose"), keyChip("1-9", "jump"), keyChip("Enter", "open"),
		keyChip("r", "rescan"), keyChip("wheel/PgDn", "scroll"), keyChip("q", "quit"))
}

func (m Model) menuView() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n")
	_, reportH, _ := m.menuLayout()
	innerH := reportH - 2
	if m.height < 22 && m.report != nil {
		b.WriteString(m.summaryChips(m.width) + "\n")
	} else if m.height < 22 {
		b.WriteString(dimStyle.Render("Make the window taller to see the full report.") + "\n")
	} else if m.scanErr != nil {
		body := []string{errStyle.Render("The check could not finish, so there is no report. Nothing was changed.")}
		body = append(body, wrapLine("Reason: "+m.scanErr.Error(), m.width-4)...)
		body = append(body, wrapLine("What to do: fix the reason above if you can, then press r to scan again, or q to quit.", m.width-4)...)
		for len(body) < innerH {
			body = append(body, "")
		}
		b.WriteString(panel("✗ Scan failed", red, body[:innerH], m.width) + "\n")
	} else if m.report != nil {
		lines := m.reportLines()
		start := min(m.scroll, max(0, len(lines)-innerH))
		end := min(len(lines), start+innerH)
		body := append([]string{}, lines[start:end]...)
		if end < len(lines) && len(body) == innerH {
			body[innerH-1] = dimStyle.Render(fmt.Sprintf("… %d more lines below — press PgDn to see them", len(lines)-end))
		}
		for len(body) < innerH {
			body = append(body, "")
		}
		b.WriteString(panel("", borderC, body[:innerH], m.width) + "\n")
	}
	if m.msg != "" {
		for _, l := range wrapLine(m.msg, m.width-4) {
			b.WriteString(errStyle.Render(l) + "\n")
		}
	}
	// Menu window: button-like rows (a window of them on short screens).
	menu := m.menu()
	start := m.menuStart()
	end := min(len(menu), start+m.menuVisibleRows())
	var rows []string
	for i := start; i < end; i++ {
		rows = append(rows, m.menuRow(i, menu[i]))
	}
	title := "What do you want to do?"
	if end-start < len(menu) {
		title = fmt.Sprintf("What do you want to do? (%d-%d of %d, ↑↓ for more)", start+1, end, len(menu))
	}
	b.WriteString(panel(title, accent, rows, m.width) + "\n")
	b.WriteString(m.menuFooter())
	return b.String()
}

func (m Model) menuRow(i int, item menuItem) string {
	inner := m.width - 4
	num := fmt.Sprintf("[%d]", i+1)
	arrow := "  "
	if i == m.menuIdx {
		arrow = "❯ "
	}
	title := fmt.Sprintf("%-15s", item.title)
	desc := item.desc
	if !item.enabled {
		desc += "  (unavailable)"
	}
	plain := arrow + num + " " + title + " " + desc
	if i == m.menuIdx {
		return lipgloss.NewStyle().Bold(true).Foreground(selFg).Background(selBg).
			Width(inner).Render(truncate(plain, inner))
	}
	if !item.enabled {
		return dimStyle.Render(truncate(plain, inner))
	}
	return "  " + boldSt(accent).Render(num) + " " + boldSt(textC).Render(title) + " " +
		dimStyle.Render(truncate(desc, max(0, inner-24)))
}

func truncate(s string, width int) string {
	if width < 0 {
		width = 0
	}
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width == 0 {
		return ""
	}
	return string(r[:width-1]) + "…"
}

func (m Model) planView() string {
	var head []string
	head = append(head, titleStyle.Render(m.planTitle))
	if m.state == stPullOne || m.state == stPushOne {
		if m.state == stPushOne {
			head = append(head, dimStyle.Render("Only repos that are safe to upload can be picked. The rest say why not. Pushing never commits for you."))
		} else {
			head = append(head, dimStyle.Render("Only repos that are safe to update can be picked. The rest say why not."))
		}
		head = append(head, dimStyle.Render("Picking one only shows its confirmation — nothing runs yet."))
	} else {
		selected := 0
		for _, row := range m.plan {
			if row.selectable && row.selected {
				selected++
			}
		}
		head = append(head, boldSt(green).Render(fmt.Sprintf("%d item(s) ticked [x] will run.", selected))+
			dimStyle.Render(" Unticked [ ] and locked [-] items will not be touched."))
		head = append(head, dimStyle.Render("Nothing runs until you press Enter here. Esc goes back and changes nothing."))
	}
	if m.height < 22 {
		head = head[:1]
	}
	header := panel("", accent, head, m.width)
	foot := m.planFooter()
	msgH := 0
	if m.msg != "" {
		msgH = len(wrapLine(m.msg, m.width-4))
	}
	avail := max(3, m.height-lipgloss.Height(header)-lipgloss.Height(foot)-2-msgH)
	// Build rows (may wrap); keep the cursor row visible.
	type rendered struct {
		lines []string
	}
	rows := make([]rendered, len(m.plan))
	for i, row := range m.plan {
		rows[i] = rendered{m.planRowLines(i, row)}
	}
	start, used := 0, 0
	for i := 0; i <= m.planIdx && i < len(rows); i++ {
		used += len(rows[i].lines)
		for used > avail && start < i {
			used -= len(rows[start].lines)
			start++
		}
	}
	var body []string
	m.planRowTops = make([]int, len(m.plan))
	top := lipgloss.Height(header) + 1 // first row inside plan panel
	for i := start; i < len(rows) && len(body) < avail; i++ {
		m.planRowTops[i] = top + len(body)
		body = append(body, rows[i].lines...)
	}
	if len(body) > avail {
		body = body[:avail]
	}
	for len(body) < avail {
		body = append(body, "")
	}
	var b strings.Builder
	b.WriteString(header + "\n")
	b.WriteString(panel("", borderC, body, m.width) + "\n")
	if m.msg != "" {
		for _, l := range wrapLine(m.msg, m.width-4) {
			b.WriteString(errStyle.Render(l) + "\n")
		}
	}
	b.WriteString(foot)
	return b.String()
}

func (m Model) planFooter() string {
	if m.height < 22 {
		return footer(m.width, keyChip("Enter", "CONFIRM"), keyChip("Esc", "back"))
	}
	if m.state == stPullOne || m.state == stPushOne {
		return footer(m.width, keyChip("↑↓/wheel", "choose"), keyChip("Enter", "pick this repo"),
			keyChip("Esc", "back, change nothing"))
	}
	confirm := lipgloss.NewStyle().Bold(true).Foreground(selFg).
		Background(lipgloss.Color("2")).Render(" Enter  CONFIRM and run ticked items ")
	return footer(m.width, keyChip("↑↓", "choose"), keyChip("Space", "tick/untick"),
		keyChip("a", "tick all"), confirm, keyChip("Esc", "back, change nothing"))
}

func (m Model) planRowLines(i int, row planRow) []string {
	inner := m.width - 4
	arrow := "  "
	if i == m.planIdx {
		arrow = "❯ "
	}
	box := "[-]"
	if row.selectable {
		if row.selected {
			box = "[x]"
		} else {
			box = "[ ]"
		}
	}
	plain := fmt.Sprintf("%s%s %-9s %-24s %s", arrow, box, actionLabel(row.action), row.entry.Name(), row.note)
	lines := wrapLine(plain, inner)
	if i == m.planIdx {
		style := lipgloss.NewStyle().Bold(true).Foreground(selFg).Background(selBg).Width(inner)
		for j := range lines {
			lines[j] = style.Render(lines[j])
		}
		return lines
	}
	if !row.selectable {
		for j := range lines {
			lines[j] = dimStyle.Render(lines[j])
		}
		lines[0] = strings.Replace(lines[0], "[-]", boldSt(red).Render("[-]"), 1)
		return lines
	}
	if row.selected {
		lines[0] = strings.Replace(lines[0], "[x]", boldSt(green).Render("[x]"), 1)
	}
	return lines
}

func (m Model) resultsView() string {
	var head []string
	if m.state == stExecuting {
		head = append(head, boldSt(accent).Render(m.spinner())+" "+titleStyle.Render("Working — please wait…"))
	} else {
		head = append(head, titleStyle.Render("Finished — here is what happened"))
	}
	ok, failed := 0, 0
	for _, r := range m.results {
		if r.OK {
			ok++
		} else {
			failed++
		}
	}
	head = append(head, boldSt(green).Render(fmt.Sprintf("✓ %d succeeded", ok))+
		dimStyle.Render("  ·  ")+boldSt(red).Render(fmt.Sprintf("✗ %d did not finish", failed)))
	header := panel("", accent, head, m.width)
	var foot string
	if m.state == stExecuting {
		foot = footer(m.width, keyChip("Esc", "stop safely: nothing new starts, the running item is stopped, then the real state is rescanned"))
	} else {
		foot = footer(m.width, keyChip("Enter", "scan again to see the fresh state"),
			keyChip("d", "raw git output"), keyChip("q", "quit"))
	}
	msgH := 0
	if m.msg != "" {
		msgH = len(wrapLine(m.msg, m.width-4))
	}
	avail := max(3, m.height-lipgloss.Height(header)-lipgloss.Height(foot)-2-msgH)
	var body []string
	for _, r := range m.results {
		mark, c := "✓", green
		if !r.OK {
			mark, c = "✗", red
		}
		line := fmt.Sprintf("%s %-9s %-24s %s", boldSt(c).Render(mark), actionLabel(r.Action), r.Name, r.Detail)
		body = append(body, wrapLine(line, m.width-4)...)
		if m.showRaw && r.Raw != "" {
			body = append(body, dimStyle.Render("  raw git output (addresses/secrets removed):"))
			for _, raw := range strings.Split(r.Raw, "\n") {
				body = append(body, dimStyle.Render("  "+truncate(raw, m.width-6)))
			}
		}
	}
	if m.state == stExecuting {
		body = append(body, "", dimStyle.Render(fmt.Sprintf("%d item(s) still to finish…", m.remaining)))
	} else if failed > 0 {
		body = append(body, "", dimStyle.Render("See the reason on each ✗ line above."))
	}
	if len(body) > avail {
		body = body[len(body)-avail:]
	}
	for len(body) < avail {
		body = append(body, "")
	}
	var b strings.Builder
	b.WriteString(header + "\n")
	b.WriteString(panel("", borderC, body, m.width) + "\n")
	if m.msg != "" {
		for _, l := range wrapLine(m.msg, m.width-4) {
			b.WriteString(errStyle.Render(l) + "\n")
		}
	}
	b.WriteString(foot)
	return b.String()
}
