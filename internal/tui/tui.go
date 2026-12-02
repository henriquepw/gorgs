package tui

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/henriquepw/gorgs/internal/cache"
	"github.com/henriquepw/gorgs/internal/github"
	"github.com/henriquepw/gorgs/internal/stats"
)

const sideWidth = 30

const (
	tabSummary = iota
	tabPeople
	tabRepos
	tabPRs
	tabProject
)

var (
	tabNames  = []string{"Resumo", "Pessoas", "Repos", "PRs", "Projeto"}
	accent    = lipgloss.Color("212")
	bold      = lipgloss.NewStyle().Bold(true)
	faint     = lipgloss.NewStyle().Faint(true)
	warn      = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	removed   = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	activeTab = lipgloss.NewStyle().Bold(true).Foreground(accent).Padding(0, 1).Underline(true)
	idleTab   = lipgloss.NewStyle().Faint(true).Padding(0, 1)
	cardBox   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240")).Padding(0, 1).Width(26)
)

type model struct {
	db           *sql.DB
	org          string // empty while picking
	exclude      []string
	since, until time.Time // until is exclusive
	spin         spinner.Model
	orgs         table.Model
	orgsLoaded   bool
	ch           chan tea.Msg
	done, total  int
	loaded       bool
	data         github.Data
	err          error

	tab                int
	filter             stats.Filter
	sum                stats.Summary
	people, repos, prs table.Model
	proj               table.Model
	repoNames          []string // repos table order
	excluded           map[string]bool
	projects           []github.ProjectRef
	side               table.Model
	sideFocus          bool
	projLoading        bool
	width, height      int
}

// New starts on the org picker when org is empty.
func New(db *sql.DB, org string, exclude []string, since, until time.Time) model {
	tbl := func(cols ...table.Column) table.Model {
		return table.New(table.WithColumns(cols), table.WithFocused(true))
	}
	n := func(title string) table.Column { return table.Column{Title: title, Width: 8} }
	return model{
		db: db, org: org, exclude: exclude, since: since, until: until, sideFocus: true,
		spin:   spinner.New(spinner.WithSpinner(spinner.Dot)),
		orgs:   tbl(table.Column{Title: "Organização", Width: 40}),
		side:   tbl(table.Column{Title: "Projeto", Width: sideWidth - 2}),
		people: tbl(table.Column{Title: "Pessoa", Width: 22}, n("Commits"), n("+"), n("−"), n("PRs"), n("Merged"), n("Reviews"), n("Issues"), n("Tasks"), n("Feitas")),
		repos:  tbl(table.Column{Title: "Repo", Width: 32}, n("Commits"), n("+"), n("−"), n("PRs"), n("Merged"), n("Abertos"), n("Issues"), n("Pessoas")),
		prs:    tbl(table.Column{Title: "Repo", Width: 22}, table.Column{Title: "#", Width: 6}, table.Column{Title: "Título", Width: 40}, table.Column{Title: "Autor", Width: 16}, n("Estado"), table.Column{Title: "Criado", Width: 10}, n("Merge"), n("Reviews"), table.Column{Title: "+/−", Width: 14}),
		proj:   tbl(table.Column{Title: "Repo", Width: 22}, table.Column{Title: "#", Width: 6}, table.Column{Title: "Título", Width: 40}, table.Column{Title: "Status", Width: 12}, n("Prio"), table.Column{Title: "Prazo", Width: 10}, table.Column{Title: "Responsáveis", Width: 24}, table.Column{Title: "Criado", Width: 10}),
	}
}

func (m model) Init() tea.Cmd {
	if m.org != "" {
		return tea.Batch(m.spin.Tick, func() tea.Msg { return pickedMsg(m.org) })
	}
	return tea.Batch(m.spin.Tick, listOrgs)
}

func (m model) pick(org string) (model, tea.Cmd) {
	m.org = org
	m.excluded, m.err = cache.Excluded(m.db, org)
	m.ch = make(chan tea.Msg, 64)
	go load(m.db, org, m.exclude, m.since, m.until, m.ch)
	return m, tea.Batch(next(m.ch), listProjects(org))
}

func (m *model) refresh() {
	m.sum = stats.Summarize(stats.Without(m.data, m.excluded), m.filter, m.since, m.until)
	var rows []table.Row
	for _, k := range stats.SortedKeys(m.sum.People) {
		c := m.sum.People[k]
		rows = append(rows, table.Row{k, itoa(c.Commits), itoa(c.Add), itoa(c.Del), itoa(c.PRs), itoa(c.Merged), itoa(c.Reviews), itoa(c.Issues), itoa(c.Tasks), itoa(c.TasksDone)})
	}
	m.people.SetRows(rows)
	rows = nil
	repoRow := func(k string, c *stats.Counts) table.Row {
		return table.Row{k, itoa(c.Commits), itoa(c.Add), itoa(c.Del), itoa(c.PRs), itoa(c.Merged), itoa(c.Open), itoa(c.Issues), itoa(len(c.Authors))}
	}
	m.repoNames = stats.SortedKeys(m.sum.Repos)
	for _, k := range m.repoNames {
		rows = append(rows, repoRow(k, m.sum.Repos[k]))
	}
	// excluded repos stay listed, last and red, so they can be brought back
	all := stats.Summarize(m.data, m.filter, m.since, m.until).Repos
	for _, k := range slices.Sorted(maps.Keys(m.excluded)) {
		row := repoRow(k, cmp.Or(all[k], &stats.Counts{Authors: map[string]bool{}}))
		for i := range row {
			row[i] = removed.Render(row[i])
		}
		rows = append(rows, row)
		m.repoNames = append(m.repoNames, k)
	}
	m.repos.SetRows(rows)
	rows = nil
	for _, p := range m.sum.PRList {
		merge := "—"
		if p.Merged != nil {
			merge = duration(p.Merged.Sub(p.Created))
		}
		rows = append(rows, table.Row{p.Repo, itoa(p.Number), p.Title, p.Author, strings.ToLower(p.State), p.Created.Local().Format("02/01/06"), merge, itoa(len(stats.Reviewers(p, m.since, m.until))), fmt.Sprintf("+%d/−%d", p.Add, p.Del)})
	}
	m.prs.SetRows(rows)
	rows = nil
	today := time.Now().Format(time.DateOnly)
	for _, it := range m.sum.Project.Items {
		num, target := "", ""
		if it.Number > 0 {
			num = itoa(it.Number)
		}
		if t, err := time.Parse(time.DateOnly, it.Target); err == nil {
			target = t.Format("02/01/06")
			if it.Closed == nil && it.Target < today {
				target += " !"
			}
		}
		rows = append(rows, table.Row{it.Repo, num, it.Title, cmp.Or(it.Status, "—"), cmp.Or(it.Priority, "—"), target, strings.Join(it.Assignees, ", "), it.Created.Local().Format("02/01/06")})
	}
	m.proj.SetRows(rows)
	for _, t := range []*table.Model{&m.people, &m.repos, &m.prs, &m.proj} {
		t.SetCursor(0)
	}
}

func (m *model) resize() {
	for _, t := range []*table.Model{&m.people, &m.repos, &m.prs, &m.proj} {
		t.SetWidth(m.width)
		t.SetHeight(max(3, m.height-7))
	}
	m.proj.SetHeight(max(3, m.height-14)) // room for the project cards
	m.proj.SetWidth(m.mainWidth())
	m.orgs.SetWidth(44)
	m.orgs.SetHeight(max(3, min(len(m.orgs.Rows())+1, m.height-6))) // shrink to fit so it centers
	m.side.SetWidth(sideWidth)
	m.side.SetHeight(max(3, m.height-8))
	// titles take whatever width the other columns leave
	for _, t := range []*table.Model{&m.prs, &m.proj} {
		cols := t.Columns()
		used := 0
		for i, c := range cols {
			if i != 2 {
				used += c.Width
			}
		}
		cols[2].Width = max(20, t.Width()-used-2*len(cols))
		t.SetColumns(cols)
	}
}

// mainWidth is what the project sidebar leaves.
func (m model) mainWidth() int { return max(20, m.width-sideWidth-2) }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
		return m, nil
	case orgsMsg:
		m.orgsLoaded, m.err = true, msg.err
		var rows []table.Row
		for _, o := range msg.orgs {
			rows = append(rows, table.Row{o})
		}
		m.orgs.SetRows(rows)
		m.resize()
		return m, nil
	case pickedMsg:
		return m.pick(string(msg))
	case progressMsg:
		m.done, m.total = msg.done, msg.total
		return m, next(m.ch)
	case dataMsg:
		msg.data.Project = m.data.Project // a project may have arrived first
		m.loaded, m.data, m.err = true, msg.data, msg.err
		m.refresh()
		return m, nil
	case projectsMsg:
		m.projects, m.err = msg.list, errors.Join(m.err, msg.err)
		var rows []table.Row
		for _, p := range msg.list {
			rows = append(rows, table.Row{p.Title})
		}
		m.side.SetRows(rows)
		return m, nil
	case projectMsg:
		m.projLoading = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.data.Project = msg.p
		m.refresh()
		return m, nil
	case spinner.TickMsg:
		if m.loaded {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		}
		if m.org == "" {
			if r := m.orgs.SelectedRow(); msg.String() == "enter" && r != nil {
				return m.pick(r[0])
			}
			var cmd tea.Cmd
			m.orgs, cmd = m.orgs.Update(msg)
			return m, cmd
		}
		if !m.loaded {
			return m, nil
		}
		switch msg.String() {
		case "p":
			m.tab, m.sideFocus = tabProject, !m.sideFocus || m.tab != tabProject
			return m, nil
		case "tab", "right", "l":
			m.tab = (m.tab + 1) % len(tabNames)
			return m, nil
		case "shift+tab", "left", "h":
			m.tab = (m.tab + len(tabNames) - 1) % len(tabNames)
			return m, nil
		case "1", "2", "3", "4", "5":
			m.tab = int(msg.String()[0] - '1')
			return m, nil
		case "esc":
			m.filter = stats.Filter{}
			m.refresh()
			return m, nil
		case "x":
			if m.tab == tabRepos {
				return m.toggleExcluded(), nil
			}
		case "enter":
			return m.enter()
		}
	}
	var cmd tea.Cmd
	switch m.tab {
	case tabPeople:
		m.people, cmd = m.people.Update(msg)
	case tabRepos:
		m.repos, cmd = m.repos.Update(msg)
	case tabPRs:
		m.prs, cmd = m.prs.Update(msg)
	case tabProject:
		if m.sideFocus {
			m.side, cmd = m.side.Update(msg)
		} else {
			m.proj, cmd = m.proj.Update(msg)
		}
	}
	return m, cmd
}

// toggleExcluded leaves the selected repo out of every count, or brings it back.
func (m model) toggleExcluded() model {
	i := m.repos.Cursor()
	if i < 0 || i >= len(m.repoNames) {
		return m
	}
	repo := m.repoNames[i]
	if err := cache.SetExcluded(m.db, m.org, repo, !m.excluded[repo]); err != nil {
		m.err = err
		return m
	}
	if m.excluded[repo] {
		delete(m.excluded, repo)
	} else {
		m.excluded[repo] = true
	}
	m.refresh()
	m.repos.SetCursor(i)
	return m
}

// enter drills into a person or repo, or opens the selected PR in the browser.
func (m model) enter() (tea.Model, tea.Cmd) {
	switch m.tab {
	case tabPeople:
		if r := m.people.SelectedRow(); r != nil {
			m.filter.Author, m.tab = r[0], tabSummary
			m.refresh()
		}
	case tabRepos:
		if i := m.repos.Cursor(); i >= 0 && i < len(m.repoNames) {
			m.filter.Repo, m.tab = m.repoNames[i], tabSummary
			m.refresh()
		}
	case tabPRs:
		if i := m.prs.Cursor(); i >= 0 && i < len(m.sum.PRList) {
			p := m.sum.PRList[i]
			_ = exec.Command("gh", "pr", "view", "--web", "-R", m.org+"/"+p.Repo, itoa(p.Number)).Start()
		}
	case tabProject:
		if m.sideFocus {
			if i := m.side.Cursor(); i >= 0 && i < len(m.projects) {
				m.projLoading, m.sideFocus = true, false
				return m, fetchProject(m.org, m.projects[i].Number)
			}
		} else if i := m.proj.Cursor(); i >= 0 && i < len(m.sum.Project.Items) {
			it := m.sum.Project.Items[i]
			if kind := map[string]string{"ISSUE": "issue", "PULL_REQUEST": "pr"}[it.Kind]; kind != "" {
				_ = exec.Command("gh", kind, "view", "--web", "-R", m.org+"/"+it.Repo, itoa(it.Number)).Start()
			}
		}
	}
	return m, nil
}

func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "gorgs · " + m.org
	return v
}

func (m model) render() string {
	if s := m.splash(); s != "" {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, s)
	}
	header := bold.Foreground(accent).Render(m.org) + faint.Render(fmt.Sprintf(" · %s → %s", m.since.Format("02/01/2006"), m.until.AddDate(0, 0, -1).Format("02/01/2006")))
	if f := m.filter; f != (stats.Filter{}) {
		header += bold.Render(" · filtro: "+strings.TrimSpace(f.Author+" "+f.Repo)) + faint.Render(" (esc limpa)")
	}
	var tabs []string
	for i, t := range tabNames {
		style := idleTab
		if i == m.tab {
			style = activeTab
		}
		tabs = append(tabs, style.Render(fmt.Sprintf("%d %s", i+1, t)))
	}

	var body string
	switch m.tab {
	case tabSummary:
		body = m.summary()
	case tabPeople:
		body = m.people.View()
	case tabRepos:
		body = m.repos.View()
	case tabPRs:
		body = m.prs.View()
	case tabProject:
		body = m.project()
	}

	help := "tab/←→ abas · ↑↓ navegar · enter filtra (pessoa/repo) ou abre no browser · x exclui repo · p projetos · esc limpa filtro · q sai"
	if m.err != nil {
		help = warn.Render("⚠ "+strings.SplitN(m.err.Error(), "\n", 2)[0]) + "\n" + help
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, lipgloss.JoinHorizontal(lipgloss.Top, tabs...), "", body, "", faint.Render(help))
}

// splash is the centered screen shown until the org data is in, empty after.
func (m model) splash() string {
	switch {
	case m.org == "" && !m.orgsLoaded:
		return m.spin.View() + " buscando suas organizações..."
	case m.org == "" && m.err != nil:
		return warn.Render("⚠ "+m.err.Error()) + "\n" + faint.Render("passe a org direto: gorgs <org> · q sai")
	case m.org == "" && len(m.orgs.Rows()) == 0:
		return faint.Render("nenhuma organização encontrada, passe uma: gorgs <org> · q sai")
	case m.org == "":
		return lipgloss.JoinVertical(lipgloss.Left, bold.Foreground(accent).Render("Escolha a organização"), "", m.orgs.View(), "", faint.Render("↑↓ navegar · enter seleciona · q sai"))
	case !m.loaded:
		return fmt.Sprintf("%s carregando %s... %d/%d repos", m.spin.View(), m.org, m.done, m.total)
	}
	return ""
}

func (m model) summary() string {
	s := m.sum
	merge := "—"
	if s.Merged > 0 {
		merge = duration(s.MergeTime)
	}
	cards := []string{
		card("Commits", itoa(s.Commits), "+"+short(s.Add)+" −"+short(s.Del)+" linhas"),
		card("Pull requests", itoa(s.PRs), fmt.Sprintf("%d merged, %d abertos", s.Merged, s.Open)),
		card("Tempo até merge", merge, "mediana"),
		card("Reviews", itoa(s.Reviews), "PRs revisados"),
		card("Issues", itoa(s.Issues), fmt.Sprintf("%d fechadas", s.ClosedIssues)),
		card("Pessoas", itoa(len(s.People)), fmt.Sprintf("em %d repos", len(s.Repos))),
	}
	return lipgloss.JoinVertical(lipgloss.Left, m.cardRows(cards, m.width), "", bold.Render("Commits por dia"), heatmap(s.Days, m.since, m.until, max(4, (m.width-4)/2)))
}

// project lays the project list beside the selected project.
func (m model) project() string {
	title := faint.Render("Projetos")
	if m.sideFocus {
		title = bold.Foreground(accent).Render("Projetos")
	}
	side := lipgloss.NewStyle().Width(sideWidth).Render(lipgloss.JoinVertical(lipgloss.Left, title, m.side.View()))
	return lipgloss.JoinHorizontal(lipgloss.Top, side, "  ", m.projectDetail())
}

// centered places a note in the middle of the area beside the sidebar.
func (m model) centered(s string) string {
	return lipgloss.Place(m.mainWidth(), max(1, m.height-7), lipgloss.Center, lipgloss.Center, faint.Render(s))
}

func (m model) projectDetail() string {
	switch {
	case m.projLoading:
		return m.centered("carregando projeto...")
	case m.data.Project == nil && len(m.projects) == 0:
		return m.centered("nenhum projeto aberto nesta org")
	case m.data.Project == nil:
		return m.centered("selecione um projeto e aperte enter")
	}
	ps := m.sum.Project
	var cards []string
	for _, st := range append(ps.Statuses, "") {
		if n := ps.ByStatus[st]; st != "" || n > 0 {
			cards = append(cards, card(cmp.Or(st, "Sem status"), itoa(n), fmt.Sprintf("%d%% dos itens", n*100/max(1, len(ps.Items)))))
		}
	}
	cards = append(cards, card("Atrasadas", itoa(ps.Overdue), "abertas, prazo vencido"))
	var prio []string
	for _, p := range append(ps.Priorities, "") {
		prio = append(prio, fmt.Sprintf("%s %d", cmp.Or(p, "sem"), ps.ByPriority[p]))
	}
	return lipgloss.JoinVertical(lipgloss.Left,
		bold.Render(ps.Title)+faint.Render(" · itens abertos + criados/fechados no período"),
		m.cardRows(cards, m.mainWidth()),
		faint.Render("Abertas por prioridade: "+strings.Join(prio, " · ")),
		m.proj.View())
}

func (m model) cardRows(cards []string, width int) string {
	perRow := max(1, width/lipgloss.Width(cards[0]))
	var rows []string
	for i := 0; i < len(cards); i += perRow {
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, cards[i:min(i+perRow, len(cards))]...))
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

func card(title, value, sub string) string {
	return cardBox.Render(faint.Render(title) + "\n" + bold.Foreground(accent).Render(value) + "\n" + faint.Render(sub))
}

func itoa(n int) string { return strconv.Itoa(n) }

func short(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return itoa(n)
}

func duration(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dmin", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}
