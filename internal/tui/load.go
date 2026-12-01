package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/henriquepw/gorgs/internal/cache"
	"github.com/henriquepw/gorgs/internal/github"
)

type (
	pickedMsg string
	orgsMsg   struct {
		orgs []string
		err  error
	}
	progressMsg struct{ done, total int }
	dataMsg     struct {
		data github.Data
		err  error
	}
	projectsMsg struct {
		list []github.ProjectRef
		err  error
	}
	projectMsg struct {
		p   *github.Project
		err error
	}
)

func listOrgs() tea.Msg {
	orgs, err := github.ListOrgs()
	return orgsMsg{orgs, err}
}

func listProjects(org string) tea.Cmd {
	return func() tea.Msg {
		list, err := github.ListProjects(org)
		return projectsMsg{list, err}
	}
}

func fetchProject(org string, number int) tea.Cmd {
	return func() tea.Msg {
		p, err := github.FetchProject(org, number)
		return projectMsg{p, err}
	}
}

// next relays the load goroutine's messages one Update at a time.
func next(ch <-chan tea.Msg) tea.Cmd { return func() tea.Msg { return <-ch } }

// load sends progressMsgs on ch and ends with a dataMsg.
func load(org string, exclude []string, since, until time.Time, ch chan<- tea.Msg) {
	d, err := fetch(org, exclude, since, until, func(done, total int) { ch <- progressMsg{done, total} })
	ch <- dataMsg{d, err}
}

func fetch(org string, exclude []string, since, until time.Time, progress func(done, total int)) (github.Data, error) {
	repos, err := github.ListRepos(org, exclude)
	if err != nil {
		return github.Data{}, err
	}
	progress(0, len(repos))
	db, err := cache.Open()
	if err != nil {
		return github.Data{}, err
	}
	defer db.Close()
	return cache.FetchAll(db, org, repos, since, until, func(n int) { progress(n, len(repos)) })
}
