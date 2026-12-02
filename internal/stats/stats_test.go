package stats

import (
	"testing"
	"time"

	"github.com/henriquepw/gorgs/internal/github"
)

func TestSummarize(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 3, d, 12, 0, 0, 0, time.Local) }
	merged := day(4)
	d := github.Data{
		Commits: []github.Commit{{Repo: "api", Author: "ana", OID: "a", Date: day(1), Add: 10, Del: 2}, {Repo: "api", Author: "bia", OID: "b", Date: day(1), Add: 5, Del: 0}, {Repo: "web", Author: "ana", OID: "c", Date: day(2), Add: 1, Del: 1}},
		PRs: []github.PR{
			{Repo: "api", Author: "ana", State: "MERGED", Created: day(2), Merged: &merged,
				Reviews: []github.Review{{Author: "bia", Date: day(3)}, {Author: "bia", Date: day(3)}, {Author: "ana", Date: day(3)}, {Author: "caio", Date: day(30)}}},
			{Repo: "web", Author: "bia", State: "OPEN", Created: day(3)},
		},
		Issues: []github.Issue{{Repo: "api", Author: "caio", Number: 1, Created: day(1), Closed: &merged}},
		Project: &github.Project{Statuses: []string{"Todo", "Done"}, Priorities: []string{"P0", "P1"}, Items: []github.Item{
			{Repo: "api", Title: "old done", Created: day(1).AddDate(-1, 0, 0), Closed: &merged, Status: "Done", Assignees: []string{"ana"}},
			{Repo: "api", Title: "late", Created: day(1).AddDate(-1, 0, 0), Status: "Todo", Priority: "P1", Target: "2000-01-01", Assignees: []string{"ana", "bia"}},
			{Repo: "web", Title: "urgent", Created: day(2), Status: "Todo", Priority: "P0"},
			{Repo: "web", Title: "gone", Created: day(1).AddDate(-1, 0, 0), Closed: &[]time.Time{day(1).AddDate(-1, 0, 1)}[0], Status: "Done"},
		}},
	}
	s := Summarize(d, Filter{}, day(1), day(10))
	if s.Commits != 3 || s.Add != 16 || s.PRs != 2 || s.Merged != 1 || s.Open != 1 || s.Issues != 1 || s.ClosedIssues != 1 {
		t.Fatalf("totals: %+v", s.Counts)
	}
	// bia reviewed once (dupe and self-review ignored, caio's review is out of period)
	if s.Reviews != 1 || s.People["bia"].Reviews != 1 || s.People["caio"].Reviews != 0 {
		t.Fatalf("reviews: total %d, bia %d", s.Reviews, s.People["bia"].Reviews)
	}
	if s.MergeTime != 48*time.Hour || s.Days[day(1).Format(time.DateOnly)] != 2 {
		t.Fatalf("merge %v, days %v", s.MergeTime, s.Days)
	}

	p := s.Project
	if len(p.Items) != 3 || p.Items[0].Title != "urgent" || p.Items[2].Title != "old done" {
		t.Fatalf("project items: %+v", p.Items)
	}
	if p.ByStatus["Todo"] != 2 || p.ByPriority["P0"] != 1 || p.Overdue != 1 || s.People["ana"].Tasks != 2 || s.People["ana"].TasksDone != 1 {
		t.Fatalf("project: %+v, ana %+v", p, s.People["ana"])
	}

	w := Summarize(Without(d, map[string]bool{"web": true}), Filter{}, day(1), day(10))
	if w.Commits != 2 || w.PRs != 1 || len(w.Repos) != 1 || len(w.Project.Items) != 2 || len(d.Commits) != 3 {
		t.Fatalf("without web: %+v", w.Counts)
	}

	f := Summarize(d, Filter{Author: "ana", Repo: "api"}, day(1), day(10))
	if f.Commits != 1 || f.PRs != 1 || f.Reviews != 0 || len(f.Repos) != 1 || len(f.Project.Items) != 2 {
		t.Fatalf("filtered: %+v", f.Counts)
	}
}
