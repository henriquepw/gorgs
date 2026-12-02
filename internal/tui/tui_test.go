package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/henriquepw/gorgs/internal/cache"
	"github.com/henriquepw/gorgs/internal/github"
)

func TestLevels(t *testing.T) {
	level := levels(map[string]int{"a": 1, "b": 2, "c": 3, "d": 4, "e": 100})
	for n, want := range map[int]int{0: 0, 1: 1, 2: 1, 3: 2, 4: 3, 100: 4} {
		if got := level(n); got != want {
			t.Errorf("level(%d) = %d, want %d", n, got, want)
		}
	}
}

func TestPickerRows(t *testing.T) {
	var m tea.Model = New(nil, "", nil, time.Now(), time.Now())
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m, _ = m.Update(orgsMsg{orgs: []string{"acme"}})
	if !strings.Contains(m.(model).render(), "acme") {
		t.Fatal("org list renders no rows")
	}
	m, _ = m.Update(projectsMsg{list: []github.ProjectRef{{Number: 1, Title: "roadmap"}}})
	if !strings.Contains(m.(model).project(), "roadmap") {
		t.Fatal("project sidebar renders no rows")
	}
}

func TestToggleExcluded(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // keeps the cache out of the real one
	db, err := cache.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := New(db, "acme", nil, time.Time{}, time.Now())
	m.excluded, m.loaded, m.tab = map[string]bool{}, true, tabRepos
	m.data.Commits = []github.Commit{{Repo: "api", Author: "ana", Date: time.Now().Add(-time.Hour)}, {Repo: "api", Author: "ana", Date: time.Now().Add(-time.Hour)}, {Repo: "web", Author: "ana", Date: time.Now().Add(-time.Hour)}}
	m.refresh()

	m = m.toggleExcluded() // api is busiest, so first
	saved, _ := cache.Excluded(db, "acme")
	if m.sum.Commits != 1 || m.repoNames[len(m.repoNames)-1] != "api" || !saved["api"] {
		t.Fatalf("exclude: commits %d, order %v, saved %v", m.sum.Commits, m.repoNames, saved)
	}
	m.repos.SetCursor(1)
	m = m.toggleExcluded()
	saved, _ = cache.Excluded(db, "acme")
	if m.sum.Commits != 3 || len(saved) != 0 {
		t.Fatalf("restore: commits %d, saved %v", m.sum.Commits, saved)
	}
}

func TestEnterOnEmptyProject(t *testing.T) {
	m := New(nil, "acme", nil, time.Time{}, time.Now())
	m.loaded, m.tab, m.sideFocus = true, tabProject, false
	m.data.Project = &github.Project{Title: "vazio"}
	m.refresh() // no items leaves the table cursor at -1
	m.enter()
}
