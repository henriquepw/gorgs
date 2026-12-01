package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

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
	var m tea.Model = New("", nil, time.Now(), time.Now())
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
