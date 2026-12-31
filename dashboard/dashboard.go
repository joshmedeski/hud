package dashboard

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type column []Section

type page struct {
	title string
	rows  [][]column
}

type Model struct {
	pages []page
	page  int
	focus int

	width, height int
	tooSmall      bool
	showHelp      bool
	hidePages     bool
	zoomed        bool
	quit          bool
	action        []string
	lastClick     click
	spinner       *spinner

	contentHeight int
	rowWidths     [][]int
	rowHeights    []int
}

type spinner struct {
	frame   int
	running bool
}

type spinMsg struct{}

const spinInterval = 100 * time.Millisecond

var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type click struct {
	at        time.Time
	pane, row int
}

const doubleClickWindow = 400 * time.Millisecond

func New(cfg Config) (Model, error) {
	use24hClock = cfg.Clock == "24h"
	var pages []page
	fs := feeds{}
	for i, pc := range cfg.Pages {
		var rows [][]column
		for _, rowCfg := range pc.Sections {
			var row []column
			for _, sc := range rowCfg {
				col, err := cfg.column(sc, fs)
				if err != nil {
					return Model{}, err
				}
				row = append(row, col)
			}
			if len(row) > 0 {
				rows = append(rows, row)
			}
		}
		if len(rows) == 0 {
			continue
		}
		title := pc.Title
		if title == "" {
			title = fmt.Sprintf("Page %d", i+1)
		}
		pages = append(pages, page{title: title, rows: rows})
	}
	if len(pages) == 0 {
		return Model{}, fmt.Errorf("no page has any sections")
	}
	m := Model{pages: pages, width: 80, height: 24, spinner: &spinner{}}
	return m.withLayout(), nil
}

func (c Config) column(sc SectionConfig, fs feeds) (column, error) {
	members := sc.Stack
	if len(members) == 0 {
		members = []SectionConfig{sc}
	}
	var col column
	for _, member := range members {
		if len(member.Stack) > 0 {
			return nil, fmt.Errorf("section %q: a stack can't contain another stack", member.Title)
		}
		sec, err := c.section(member, fs)
		if err != nil {
			return nil, err
		}
		col = append(col, sec)
	}
	return col, nil
}

func (c Config) section(sc SectionConfig, fs feeds) (Section, error) {
	if len(sc.Tabs) == 0 {
		r, err := c.resolve(sc)
		if err != nil {
			return nil, err
		}
		return newSection(sc.Title, r, fs), nil
	}
	t := &tabbed{}
	for _, tab := range sc.Tabs {
		if len(tab.Stack) > 0 || len(tab.Tabs) > 0 {
			return nil, fmt.Errorf("tab %q can't contain a stack or more tabs", tab.Title)
		}
		r, err := c.resolve(tab)
		if err != nil {
			return nil, err
		}
		t.tabs = append(t.tabs, newSection(tab.Title, r, fs))
	}
	t.Section = t.tabs[0]
	return t, nil
}

func (m Model) Action() []string { return m.action }

func (m Model) OpenPage(title string) (Model, error) {
	for i, p := range m.pages {
		if strings.EqualFold(p.title, title) {
			m.page = i
			return m.withLayout(), nil
		}
	}
	return m, fmt.Errorf("no page titled %q", title)
}

func (m Model) HidePages() Model {
	m.hidePages = true
	return m.withLayout()
}

func (m Model) headerHeight() int {
	if m.hidePages {
		return 0
	}
	return 2
}

func useGraphemeWidths() tea.Msg {
	return tea.ModeReportMsg{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeSet}
}

func (m Model) Init() tea.Cmd {
	return m.spin(tea.Batch(useGraphemeWidths, m.initPage()))
}

func (m Model) spin(cmd tea.Cmd) tea.Cmd {
	if m.spinner.running || !m.fetching() {
		return cmd
	}
	m.spinner.running = true
	return tea.Batch(cmd, tea.Tick(spinInterval, func(time.Time) tea.Msg { return spinMsg{} }))
}

func (m Model) fetching() bool {
	for _, cols := range m.rows() {
		for _, panes := range cols {
			for _, sec := range panes {
				if sec.src().feed.fetching {
					return true
				}
			}
		}
	}
	return false
}

func (m Model) initPage() tea.Cmd {
	var cmds []tea.Cmd
	for _, cols := range m.pages[m.page].rows {
		for _, panes := range cols {
			for _, sec := range panes {
				cmds = append(cmds, sec.Init())
			}
		}
	}
	return tea.Batch(cmds...)
}

func (m Model) reloadPage() tea.Cmd {
	seen := map[*feed]bool{}
	var cmds []tea.Cmd
	for _, cols := range m.pages[m.page].rows {
		for _, panes := range cols {
			for _, sec := range panes {
				if s := sec.src(); !seen[s.feed] {
					seen[s.feed] = true
					cmds = append(cmds, s.fetch(nil))
				}
			}
		}
	}
	return tea.Batch(cmds...)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	return next, next.(Model).spin(cmd)
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case spinMsg:
		m.spinner.running = false
		m.spinner.frame++
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.tooSmall = m.width < 20 || m.height < 5
		return m.withLayout(), nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.MouseClickMsg:
		return m.handleMouseClick(msg)
	case tea.MouseWheelMsg:
		return m.handleMouseWheel(msg), nil
	}
	prev := m.slot()
	var cmds []tea.Cmd
	for _, sec := range m.allSections() {
		cmds = append(cmds, sec.Update(msg))
	}
	return m.refocus(prev), tea.Batch(cmds...)
}

func (m Model) refocus(prev Section) Model {
	idx := 0
	for _, cols := range m.rows() {
		for _, panes := range cols {
			for _, sec := range panes {
				if sec == prev {
					m.focus = idx
				}
				idx++
			}
		}
	}
	return m.withLayout()
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		m.quit = true
		return m, tea.Quit
	}
	if f, ok := m.focused().(*listPane); ok && (f.Filtering() || f.ConfirmPrompt() != "" || f.ActionFailed() && slices.Contains([]string{"enter", "esc", "y"}, msg.String())) {
		return m.routeKey(msg)
	}
	if m.showHelp {
		switch msg.String() {
		case "?", "esc", "q":
			m.showHelp = false
		}
		return m, nil
	}

	switch msg.String() {
	case "?":
		m.showHelp = true
		return m, nil
	case "q", "esc":
		m.quit = true
		return m, tea.Quit
	case "R", "shift+r":
		return m, m.reloadPage()
	case "+":
		m.zoomed = true
		return m, nil
	case "-":
		m.zoomed = false
		return m, nil
	case "[":
		if t, ok := m.slot().(*tabbed); ok {
			return m, t.cycle(-1)
		}
	case "]":
		if t, ok := m.slot().(*tabbed); ok {
			return m, t.cycle(1)
		}
	case "tab":
		if m.hidePages {
			return m, nil
		}
		m.page, m.focus, m.zoomed = (m.page+1)%len(m.pages), 0, false
		m = m.withLayout()
		return m, m.initPage()
	case "shift+tab":
		if m.hidePages {
			return m, nil
		}
		m.page, m.focus, m.zoomed = (m.page-1+len(m.pages))%len(m.pages), 0, false
		m = m.withLayout()
		return m, m.initPage()
	}

	switch {
	case isBackspaceKey(msg), msg.String() == "h", msg.String() == "left":
		return m.moveFocus(-1), nil
	case isCtrlKey(msg, 'l'), msg.String() == "l", msg.String() == "right":
		return m.moveFocus(1), nil
	case isCtrlKey(msg, 'j'):
		return m.moveFocusRow(1), nil
	case isCtrlKey(msg, 'k'):
		return m.moveFocusRow(-1), nil
	case isDigitKey(msg):
		if idx := int(msg.String()[0] - '1'); idx < m.paneCount() {
			m.focus = idx
		}
		return m, nil
	}
	return m.routeKey(msg)
}

func (m Model) routeKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	sec := m.focused()
	if sec == nil {
		return m, nil
	}
	return m.finish(sec, sec.Update(msg))
}

func (m Model) finish(sec Section, cmd tea.Cmd) (tea.Model, tea.Cmd) {
	if l, ok := sec.(*listPane); ok && l.Chosen() != nil {
		m.action = l.Chosen()
		return m, tea.Quit
	}
	return m, cmd
}

func (m Model) handleMouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	e := msg.Mouse()
	if m.showHelp || e.Button != tea.MouseLeft {
		return m, nil
	}
	idx, sec, line, ok := m.hit(e.X, e.Y)
	if !ok {
		return m, nil
	}
	m.focus = idx
	l, ok := sec.(*listPane)
	if !ok || !l.ClickAt(line) {
		m.lastClick = click{}
		return m, nil
	}
	now := time.Now()
	prev := m.lastClick
	m.lastClick = click{at: now, pane: idx, row: l.cursor}
	if prev.pane != idx || prev.row != l.cursor || now.Sub(prev.at) > doubleClickWindow {
		return m, nil
	}
	m.lastClick = click{}
	action, ok := l.recipe.Keys["doubleclick"]
	if !ok {
		action, ok = l.recipe.Keys["enter"]
	}
	if !ok {
		return m, nil
	}
	return m.finish(l, l.runKey(action))
}

func (m Model) handleMouseWheel(msg tea.MouseWheelMsg) Model {
	e := msg.Mouse()
	if m.showHelp {
		return m
	}
	_, sec, _, ok := m.hit(e.X, e.Y)
	l, isList := sec.(*listPane)
	if !ok || !isList {
		return m
	}
	switch e.Button {
	case tea.MouseWheelDown:
		l.cursorDown()
	case tea.MouseWheelUp:
		l.cursorUp()
	}
	return m
}

func (m Model) hit(x, y int) (idx int, sec Section, line int, ok bool) {
	cy := y - m.headerHeight()
	if m.zoomed {
		if cy < 0 || cy >= m.contentHeight {
			return 0, nil, 0, false
		}
		sec := m.focused()
		return m.focus, sec, cy - 1, sec != nil
	}
	top, base := 0, 0
	for r, cols := range m.rows() {
		if cy >= top && cy < top+m.rowHeights[r] {
			c := paneCol(x, m.rowWidths[r])
			if c < 0 {
				return 0, nil, 0, false
			}
			for _, prev := range cols[:c] {
				base += len(prev)
			}
			line, start := cy-top, 0
			for s, h := range stackHeights(m.rowHeights[r], cols[c]) {
				if line < start+h+2 || s == len(cols[c])-1 {
					return base + s, current(cols[c][s]), line - start - 1, true
				}
				start += h + 2
			}
			return 0, nil, 0, false
		}
		top += m.rowHeights[r]
		base += paneTotal(cols)
	}
	return 0, nil, 0, false
}

func stackHeights(height int, panes column) []int {
	remaining := max(height-2*len(panes), len(panes))
	heights := make([]int, len(panes))
	var flex []int
	fitted := 0
	for i, p := range panes {
		if p.Fit() {
			fitted++
		} else {
			flex = append(flex, i)
		}
	}
	for i, p := range panes {
		if !p.Fit() {
			continue
		}
		fitted--
		heights[i] = max(min(p.ContentHeight(), remaining-len(flex)-fitted), 1)
		remaining -= heights[i]
	}
	for i, h := range splitEvenly(max(remaining, len(flex)), len(flex)) {
		heights[flex[i]] = h
	}
	return heights
}

func paneTotal(cols []column) int {
	n := 0
	for _, col := range cols {
		n += len(col)
	}
	return n
}

func paneCol(x int, widths []int) int {
	cursor := 0
	for i, w := range widths {
		if x >= cursor && x < cursor+w+2 {
			return i
		}
		cursor += w + 2
	}
	return -1
}

func (m Model) rows() [][]column {
	var rows [][]column
	for _, cols := range m.pages[m.page].rows {
		var row []column
		for _, panes := range cols {
			if col := slices.DeleteFunc(slices.Clone(panes), Section.Hidden); len(col) > 0 {
				row = append(row, col)
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

func (m Model) paneCount() int {
	n := 0
	for _, cols := range m.rows() {
		n += paneTotal(cols)
	}
	return n
}

func (m Model) paneAt(idx int) (row, col, stack int, ok bool) {
	if idx < 0 {
		return 0, 0, 0, false
	}
	for r, cols := range m.rows() {
		for c, panes := range cols {
			if idx < len(panes) {
				return r, c, idx, true
			}
			idx -= len(panes)
		}
	}
	return 0, 0, 0, false
}

func (m Model) indexOf(row, col, stack int) int {
	idx := stack
	for r, cols := range m.rows()[:row+1] {
		for c, panes := range cols {
			if r == row && c == col {
				return idx
			}
			idx += len(panes)
		}
	}
	return idx
}

func (m Model) slot() Section {
	r, c, s, ok := m.paneAt(m.focus)
	if !ok {
		return nil
	}
	return m.rows()[r][c][s]
}

func (m Model) focused() Section {
	if s := m.slot(); s != nil {
		return current(s)
	}
	return nil
}

func (m Model) allSections() []Section {
	var out []Section
	for _, p := range m.pages {
		for _, cols := range p.rows {
			for _, panes := range cols {
				out = append(out, panes...)
			}
		}
	}
	return out
}

func (m Model) moveFocus(delta int) Model {
	n := m.paneCount()
	if n == 0 {
		return m
	}
	m.focus = ((m.focus+delta)%n + n) % n
	return m
}

func (m Model) moveFocusRow(dir int) Model {
	r, c, s, ok := m.paneAt(m.focus)
	if !ok {
		return m
	}
	rows := m.rows()
	if s+dir >= 0 && s+dir < len(rows[r][c]) {
		m.focus += dir
		return m
	}
	target := r + dir
	if target < 0 || target >= len(rows) {
		return m
	}
	c = min(c, len(rows[target])-1)
	s = 0
	if dir < 0 {
		s = len(rows[target][c]) - 1
	}
	m.focus = m.indexOf(target, c, s)
	return m
}

func (m Model) withLayout() Model {
	m.contentHeight = max(m.height-m.headerHeight()-1, 1)
	rows := m.rows()
	m.focus = min(m.focus, max(m.paneCount()-1, 0))
	m.rowWidths = make([][]int, len(rows))
	for r, cols := range rows {
		m.rowWidths[r] = splitEvenly(max(m.width-2*len(cols), len(cols)), len(cols))
	}
	m.rowHeights = splitEvenly(m.contentHeight, len(rows))
	return m
}

func splitEvenly(total, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = max(total/n, 1)
		if i < total%n {
			out[i]++
		}
	}
	return out
}

func (m Model) View() tea.View {
	if m.quit || m.action != nil {
		return tea.NewView("")
	}
	if m.tooSmall {
		return tea.NewView("Terminal too small for hud")
	}

	var parts []string
	if !m.hidePages {
		titles := make([]string, len(m.pages))
		for i, p := range m.pages {
			titles[i] = p.title
		}
		parts = append(parts, renderHeader(m.page, m.width, titles))
	}

	filtering, query, prompt, no, failed := false, "", "", false, false
	if l, ok := m.focused().(*listPane); ok {
		filtering, query, prompt, no, failed = l.Filtering(), l.FilterQuery(), l.ConfirmPrompt(), l.ConfirmNo(), l.ActionFailed()
	}
	footer := renderFooter(m.width, !m.hidePages, filtering, query)
	if failed && !filtering {
		footer = renderErrorFooter(m.width)
	}

	var content string
	if m.showHelp {
		var keys map[string]Action
		if l, ok := m.focused().(*listPane); ok {
			keys = l.recipe.Keys
		}
		content = renderHelp(m.width, m.contentHeight, !m.hidePages, keys)
	} else {
		content = m.viewPage()
	}

	screen := lipgloss.JoinVertical(lipgloss.Top, append(parts, content, footer)...)
	if prompt != "" {
		screen = overlay(screen, renderConfirm(prompt, no, m.width))
	}
	v := tea.NewView(screen)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m Model) viewPage() string {
	if len(m.rows()) == 0 {
		return lipgloss.NewStyle().Height(m.contentHeight).Render(DimmedStyle().Render("  Nothing to show"))
	}
	if m.zoomed {
		w, h := max(m.width-2, 1), max(m.contentHeight-2, 1)
		pane := m.framePane(m.slot(), m.focus, w, h)
		return renderFrame([]frameColumn{{width: w, panes: []framePane{pane}}}, m.contentHeight)
	}
	frames := make([]string, 0, len(m.rows()))
	base := 0
	for r, cols := range m.rows() {
		fc := make([]frameColumn, len(cols))
		for i, panes := range cols {
			w := m.rowWidths[r][i]
			heights := stackHeights(m.rowHeights[r], panes)
			fc[i] = frameColumn{width: w, panes: make([]framePane, len(panes))}
			for s, sec := range panes {
				fc[i].panes[s] = m.framePane(sec, base, w, heights[s])
				base++
			}
		}
		frames = append(frames, renderFrame(fc, m.rowHeights[r]))
	}
	return lipgloss.JoinVertical(lipgloss.Top, frames...)
}

func (m Model) framePane(sec Section, idx, width, height int) framePane {
	focused := m.focus == idx
	tabs, active := []string{sec.Title()}, 0
	if t, ok := sec.(*tabbed); ok {
		tabs, active = t.titles(), t.active
	}
	content := sec.View(width, height, focused)
	var spin string
	if s := sec.src(); s.feed.fetching {
		style, named := spinnerStyles[s.recipe.Spinner]
		switch {
		case named && s.loading:
			content = style.loadingLine(m.spinner.frame)
		case named:
			spin = style.frameAt(m.spinner.frame)
		default:
			spin = spinFrames[m.spinner.frame%len(spinFrames)]
		}
	}
	return framePane{
		number:  idx + 1,
		spinner: spin,
		tabs:    tabs,
		active:  active,
		content: content,
		height:  height,
		focused: focused,
	}
}
