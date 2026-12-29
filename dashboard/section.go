package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"text/template"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type Section interface {
	Title() string
	Fit() bool
	Hidden() bool
	ContentHeight() int
	Init() tea.Cmd
	Update(msg tea.Msg) tea.Cmd
	View(width, height int, focused bool) string
	src() *source
}

func newSection(title string, r Recipe, fs feeds) Section {
	src := source{title: title, recipe: r, feed: fs.join(r), loading: true}
	if r.Days > 0 {
		return &calendarPane{source: src}
	}
	if len(r.Columns) > 0 {
		var headers []string
		if r.Headers == nil || *r.Headers {
			headers = make([]string, len(r.Columns))
			for i, col := range r.Columns {
				headers[i] = humanize(col)
				if label, ok := r.Labels[col]; ok {
					headers[i] = label
				}
			}
		}
		return &listPane{source: src, headers: headers}
	}
	return &textPane{source: src}
}

type tabbed struct {
	Section
	tabs   []Section
	active int
}

func current(s Section) Section {
	if t, ok := s.(*tabbed); ok {
		return t.Section
	}
	return s
}

func (t *tabbed) Update(msg tea.Msg) tea.Cmd {
	cmds := make([]tea.Cmd, len(t.tabs))
	for i, tab := range t.tabs {
		cmds[i] = tab.Update(msg)
	}
	return tea.Batch(cmds...)
}

func (t *tabbed) Hidden() bool {
	return !slices.ContainsFunc(t.tabs, func(tab Section) bool { return !tab.Hidden() })
}

func (t *tabbed) cycle(delta int) tea.Cmd {
	n := len(t.tabs)
	t.active = ((t.active+delta)%n + n) % n
	t.Section = t.tabs[t.active]
	return t.Init()
}

func (t *tabbed) titles() []string {
	out := make([]string, len(t.tabs))
	for i, tab := range t.tabs {
		out[i] = tab.Title()
	}
	return out
}

type loadedMsg struct {
	feed     *feed
	out      []byte
	err      error
	cachedAt time.Time
	stale    bool
	bust     []string
	from     *source
	failed   error
}

type refreshMsg struct{ feed *feed }

type feed struct {
	refresh  int
	fetching bool
	owner    *source
	last     *loadedMsg
	cache    *cache
}

type feeds map[string]*feed

func (fs feeds) join(r Recipe) *feed {
	key := r.Command
	if c, _ := r.cache(); c != nil && c.Scope != "" {
		key += "\x00" + c.Scope
	}
	f := fs[key]
	if f == nil {
		f = &feed{}
		if fs != nil {
			fs[key] = f
		}
	}
	if f.cache == nil {
		f.cache = newCache(r)
	}
	if r.Refresh > 0 && (f.refresh == 0 || r.Refresh < f.refresh) {
		f.refresh = r.Refresh
	}
	return f
}

type source struct {
	title     string
	recipe    Recipe
	feed      *feed
	started   bool
	loading   bool
	out       []byte
	err       error
	actionErr error
	cachedAt  time.Time
}

func (s *source) Title() string {
	if s.cachedAt.IsZero() {
		return s.title
	}
	return s.title + " · " + age(time.Since(s.cachedAt))
}

func (s *source) src() *source { return s }

func (s *source) Fit() bool { return s.recipe.Fit }

func (s *source) Init() tea.Cmd {
	if s.started {
		return nil
	}
	s.started = true
	switch {
	case s.feed.owner == nil:
		s.feed.owner = s
		if out, at, stale, ok := s.feed.cache.read(); ok {
			msg := loadedMsg{feed: s.feed, out: out, cachedAt: at, stale: stale}
			return tea.Batch(func() tea.Msg { return msg }, s.tick())
		}
		return tea.Batch(s.fetch(nil), s.tick())
	case s.feed.last != nil:
		last := *s.feed.last
		return func() tea.Msg { return last }
	}
	return nil
}

func (s *source) fetch(before []string, busts ...string) tea.Cmd {
	s.feed.fetching = true
	return func() tea.Msg {
		var failed error
		if len(before) > 0 {
			busted := bustPaths(busts)
			if failed = runArgv(before); failed == nil {
				for _, path := range busted {
					os.Remove(path)
				}
			} else {
				busts = nil
			}
		}
		out, err := runShell(s.recipe.Command)
		if err == nil {
			s.feed.cache.write(out)
		}
		return loadedMsg{feed: s.feed, out: out, err: err, bust: busts, from: s, failed: failed}
	}
}

func (s *source) tick() tea.Cmd {
	if s.feed.refresh <= 0 {
		return nil
	}
	return tea.Tick(time.Duration(s.feed.refresh)*time.Second, func(time.Time) tea.Msg {
		return refreshMsg{feed: s.feed}
	})
}

func (s *source) update(msg tea.Msg) (cmd tea.Cmd, loaded bool) {
	switch msg := msg.(type) {
	case loadedMsg:
		if msg.feed == s.feed {
			s.feed.last, s.feed.fetching = &msg, false
			s.loading, s.out, s.err, s.cachedAt = false, msg.out, msg.err, msg.cachedAt
			if msg.from == s && msg.failed != nil {
				s.actionErr = msg.failed
			}
			if msg.stale && s.feed.owner == s {
				return s.fetch(nil), true
			}
			return nil, true
		}
		if s.feed.owner == s && s.feed.cache != nil && slices.Contains(msg.bust, s.feed.cache.name) {
			return s.fetch(nil), false
		}
	case refreshMsg:
		if msg.feed == s.feed && s.feed.owner == s {
			return tea.Batch(s.fetch(nil), s.tick()), false
		}
	case tea.KeyPressMsg:
		if msg.String() == "r" {
			return s.fetch(nil), false
		}
	}
	return nil, false
}

func (s *source) hideWhen(empty bool) bool {
	_, busy := s.status()
	return s.recipe.HideEmpty && !busy && empty
}

func (s *source) status() (string, bool) {
	switch {
	case s.recipe.Command == "":
		return "  No command configured", true
	case s.loading:
		return DimmedStyle().Render("  Loading…"), true
	case s.actionErr != nil:
		return WarningStyle().Render("  Error: " + s.actionErr.Error()), true
	case s.err != nil:
		return WarningStyle().Render("  Error: " + s.err.Error()), true
	}
	return "", false
}

func runShell(command string) ([]byte, error) {
	if command == "" {
		return nil, nil
	}
	out, err := exec.Command("sh", "-c", command).Output()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok && len(ee.Stderr) > 0 {
		return out, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(ee.Stderr)))
	}
	return out, err
}

func runArgv(argv []string) error {
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if err != nil && len(out) > 0 {
		return fmt.Errorf("%s: %s", argv[0], strings.TrimSpace(string(out)))
	}
	return err
}

func expand(argv []string, item map[string]any) ([]string, error) {
	out := make([]string, len(argv))
	for i, arg := range argv {
		t, err := template.New("").Option("missingkey=error").Parse(arg)
		if err != nil {
			return nil, err
		}
		var b strings.Builder
		if err := t.Execute(&b, item); err != nil {
			return nil, err
		}
		out[i] = b.String()
	}
	return out, nil
}

type textPane struct {
	source
	text string
}

func (p *textPane) Update(msg tea.Msg) tea.Cmd {
	cmd, loaded := p.update(msg)
	if loaded {
		p.text = collapseCarriageReturns(string(p.out))
	}
	return cmd
}

func (p *textPane) Hidden() bool { return p.hideWhen(strings.TrimSpace(p.text) == "") }

func (p *textPane) ContentHeight() int {
	if _, ok := p.status(); ok || p.text == "" {
		return 1
	}
	return strings.Count(strings.TrimRight(p.text, "\n"), "\n") + 1
}

func (p *textPane) View(width, height int, focused bool) string {
	if s, ok := p.status(); ok {
		return s
	}
	if p.text == "" {
		return DimmedStyle().Render("  No output")
	}
	return p.text
}

func collapseCarriageReturns(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if j := strings.LastIndex(line, "\r"); j >= 0 {
			lines[i] = line[j+1:]
		}
	}
	return strings.Join(lines, "\n")
}

type listPane struct {
	source
	headers []string
	items   []map[string]any
	cells   [][]string
	painted [][]string
	visible []int

	cursor, offset, viewHeight int
	filtering                  bool
	query                      string
	chosen                     []string
	pending                    *pendingAction
}

type pendingAction struct {
	prompt string
	argv   []string
	bust   []string
	quit   bool
	no     bool
}

func (p *listPane) Update(msg tea.Msg) tea.Cmd {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		return p.handleKey(key)
	}
	cmd, loaded := p.update(msg)
	if loaded {
		p.parse()
	}
	return cmd
}

func (p *listPane) parse() {
	p.items = nil
	if p.err == nil && len(p.out) > 0 {
		if err := json.Unmarshal(p.out, &p.items); err != nil {
			p.err = fmt.Errorf("parsing %q output as a JSON array: %w", p.recipe.Command, err)
		}
	}
	p.items = slices.DeleteFunc(p.items, func(item map[string]any) bool { return !matches(item, p.recipe.Where) })
	p.cells = make([][]string, len(p.items))
	p.painted = make([][]string, len(p.items))
	for i, item := range p.items {
		p.cells[i] = make([]string, len(p.recipe.Columns))
		p.painted[i] = make([]string, len(p.recipe.Columns))
		for c, col := range p.recipe.Columns {
			p.cells[i][c] = cellText(item[col])
			p.painted[i][c] = paint(p.cells[i][c], cellStyle(p.recipe.Colors[col], p.cells[i][c], item))
		}
	}
	p.applyFilter()
}

func cellText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return strings.Join(strings.Fields(v), " ")
	case []any:
		parts := make([]string, len(v))
		for i, e := range v {
			parts[i] = cellText(e)
		}
		return strings.Join(parts, " ")
	default:
		return fmt.Sprint(v)
	}
}

func matches(item map[string]any, where map[string]any) bool {
	for key, want := range where {
		options, ok := want.([]any)
		if !ok {
			options = []any{want}
		}
		got := cellText(item[key])
		if !slices.ContainsFunc(options, func(o any) bool { return cellText(o) == got }) {
			return false
		}
	}
	return true
}

func cellStyle(rule any, cell string, item map[string]any) string {
	if byValue, ok := rule.(map[string]any); ok {
		rule = byValue[cell]
	}
	s, _ := rule.(string)
	if strings.Contains(s, "{{") {
		out, err := expand([]string{s}, item)
		if err != nil {
			return ""
		}
		s = out[0]
	}
	return s
}

func (p *listPane) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	if p.pending != nil {
		return p.handleConfirmKey(msg)
	}
	if p.filtering {
		return p.handleFilterKey(msg)
	}
	if p.actionErr != nil {
		switch msg.String() {
		case "enter", "esc":
			p.actionErr = nil
			return nil
		case "y":
			return tea.SetClipboard(p.actionErr.Error())
		}
	}
	switch msg.String() {
	case "j", "down":
		p.cursorDown()
	case "k", "up":
		p.cursorUp()
	case "/":
		p.filtering, p.query = true, ""
		p.applyFilter()
	case "r":
		return p.fetch(nil)
	default:
		if action, ok := p.recipe.Keys[msg.String()]; ok {
			return p.runKey(action)
		}
	}
	return nil
}

func (p *listPane) handleFilterKey(msg tea.KeyPressMsg) tea.Cmd {
	if isBackspaceKey(msg) {
		if r := []rune(p.query); len(r) > 0 {
			p.query = string(r[:len(r)-1])
		}
		p.applyFilter()
		return nil
	}
	switch msg.String() {
	case "esc":
		p.filtering, p.query = false, ""
		p.applyFilter()
	case "enter":
		var cmd tea.Cmd
		if action, ok := p.recipe.Keys["enter"]; ok {
			cmd = p.runKey(action)
		}
		p.filtering, p.query = false, ""
		p.applyFilter()
		return cmd
	case "down":
		p.cursorDown()
	case "up":
		p.cursorUp()
	default:
		if msg.Text != "" {
			p.query += msg.Text
			p.applyFilter()
		}
	}
	return nil
}

func (p *listPane) Filtering() bool     { return p.filtering }
func (p *listPane) FilterQuery() string { return p.query }
func (p *listPane) Chosen() []string    { return p.chosen }

func (p *listPane) ConfirmPrompt() string {
	if p.pending == nil {
		return ""
	}
	return p.pending.prompt
}

func (p *listPane) ActionFailed() bool { return p.actionErr != nil }

func (p *listPane) ConfirmNo() bool { return p.pending != nil && p.pending.no }

func (p *listPane) hovered() (map[string]any, bool) {
	if len(p.visible) == 0 {
		return nil, false
	}
	return p.items[p.visible[p.cursor]], true
}

func (p *listPane) runKey(action Action) tea.Cmd {
	item, ok := p.hovered()
	if !ok || len(action.Run) == 0 {
		return nil
	}
	argv, err := expand(append([]string{action.Confirm}, action.Run...), item)
	if isMissingKey(err) {
		return nil
	}
	if err != nil {
		p.err = err
		return nil
	}
	pending := pendingAction{prompt: argv[0], argv: argv[1:], bust: action.Bust, quit: action.Quit}
	if pending.prompt != "" {
		p.pending = &pending
		return nil
	}
	return p.run(pending)
}

func (p *listPane) run(a pendingAction) tea.Cmd {
	if a.quit {
		p.chosen = a.argv
		return nil
	}
	p.loading = true
	return p.fetch(a.argv, a.bust...)
}

func (p *listPane) handleConfirmKey(msg tea.KeyPressMsg) tea.Cmd {
	pending := *p.pending
	switch msg.String() {
	case "h", "l", "left", "right", "tab", "shift+tab":
		p.pending.no = !p.pending.no
		return nil
	case "enter":
		if pending.no {
			break
		}
		fallthrough
	case "y":
		p.pending = nil
		return p.run(pending)
	}
	p.pending = nil
	return nil
}

func isMissingKey(err error) bool {
	return err != nil && strings.Contains(err.Error(), "map has no entry for key")
}

func (p *listPane) applyFilter() {
	q := strings.ToLower(p.query)
	p.visible = p.visible[:0]
	for i, row := range p.cells {
		if q == "" || strings.Contains(strings.ToLower(strings.Join(row, " ")), q) {
			p.visible = append(p.visible, i)
		}
	}
	p.cursor = min(p.cursor, max(len(p.visible)-1, 0))
	p.offset = min(p.offset, p.cursor)
}

func (p *listPane) cursorUp() {
	p.cursor = max(p.cursor-1, 0)
	p.offset = min(p.offset, p.cursor)
}

func (p *listPane) cursorDown() {
	p.cursor = min(p.cursor+1, max(len(p.visible)-1, 0))
	if p.cursor >= p.offset+p.rowsInView() {
		p.offset = p.cursor - p.rowsInView() + 1
	}
}

func (p *listPane) rowsInView() int {
	if p.viewHeight <= 0 {
		return 20
	}
	return p.viewHeight
}

func (p *listPane) headerRows() int {
	if p.headers == nil {
		return 0
	}
	return 1
}

func (p *listPane) ClickAt(row int) bool {
	row -= p.headerRows()
	if len(p.visible) == 0 || row < 0 || p.offset+row >= len(p.visible) {
		return false
	}
	p.cursor = p.offset + row
	return true
}

func (p *listPane) Hidden() bool { return p.hideWhen(len(p.items) == 0) }

func (p *listPane) ContentHeight() int {
	if _, ok := p.status(); ok || len(p.items) == 0 {
		return 1
	}
	return p.headerRows() + len(p.items)
}

func (p *listPane) View(width, height int, focused bool) string {
	p.viewHeight = max(height-p.headerRows(), 1)
	if s, ok := p.status(); ok {
		return s
	}
	if len(p.items) == 0 {
		return DimmedStyle().Render("  Nothing to show")
	}

	widths := p.columnWidths(width)
	var lines []string
	if p.headers != nil {
		lines = append(lines, DimmedStyle().Render(joinCells(p.headers, widths)))
	}
	end := min(p.offset+p.viewHeight, len(p.visible))
	for i := p.offset; i < end; i++ {
		line := joinCells(p.painted[p.visible[i]], widths)
		if focused && i == p.cursor {
			line = cursorStyle().Render(padWidth(line, width))
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func (p *listPane) columnWidths(width int) []int {
	widths := make([]int, len(p.recipe.Columns))
	total := 2 + 2*(len(widths)-1)
	for c := range widths {
		if p.headers != nil {
			widths[c] = lipgloss.Width(p.headers[c])
		}
		for _, row := range p.cells {
			widths[c] = max(widths[c], lipgloss.Width(row[c]))
		}
		total += widths[c]
	}
	for ; total > width; total-- {
		widest := slices.Index(widths, slices.Max(widths))
		if widths[widest] <= 1 {
			break
		}
		widths[widest]--
	}
	return widths
}

func humanize(key string) string {
	var b strings.Builder
	prev := ' '
	for _, r := range strings.ReplaceAll(key, "_", " ") {
		switch {
		case prev == ' ':
			r = unicode.ToUpper(r)
		case unicode.IsUpper(r) && unicode.IsLower(prev):
			b.WriteRune(' ')
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

func joinCells(cells []string, widths []int) string {
	var b strings.Builder
	b.WriteString(" ")
	for c, cell := range cells {
		cell = ansi.Truncate(cell, widths[c], "…")
		b.WriteString(cell)
		if c < len(cells)-1 {
			b.WriteString(strings.Repeat(" ", widths[c]-lipgloss.Width(cell)+2))
		}
	}
	return b.String()
}
