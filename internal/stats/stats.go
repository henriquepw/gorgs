package stats

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/henriquepw/gorgs/internal/github"
)

type Filter struct{ Author, Repo string }

func (f Filter) ok(repo, author string) bool {
	return (f.Repo == "" || f.Repo == repo) && (f.Author == "" || f.Author == author)
}

type Counts struct {
	Commits, Add, Del          int
	PRs, Merged, Open, Reviews int
	Issues, ClosedIssues       int
	Tasks, TasksDone           int // project items assigned
	Authors                    map[string]bool
}

type Summary struct {
	Counts
	MergeTime time.Duration // median, creation to merge
	Days      map[string]int
	People    map[string]*Counts
	Repos     map[string]*Counts
	PRList    []github.PR // newest first
	Project   ProjectSummary
}

type ProjectSummary struct {
	Title                string
	Statuses, Priorities []string
	ByStatus, ByPriority map[string]int // ByPriority only counts open items
	Overdue              int
	Items                []github.Item // board order: status, then priority
}

// inPeriod keeps every open item so the backlog always shows.
func inPeriod(i github.Item, since, until time.Time) bool {
	in := func(t time.Time) bool { return !t.Before(since) && t.Before(until) }
	return i.Closed == nil || in(i.Created) || in(*i.Closed)
}

func summarizeProject(p *github.Project, f Filter, since, until time.Time, person func(string) *Counts) ProjectSummary {
	ps := ProjectSummary{Title: p.Title, Statuses: p.Statuses, Priorities: p.Priorities, ByStatus: map[string]int{}, ByPriority: map[string]int{}}
	today := time.Now().Format(time.DateOnly)
	for _, it := range p.Items {
		if !inPeriod(it, since, until) || (f.Repo != "" && f.Repo != it.Repo) || (f.Author != "" && !slices.Contains(it.Assignees, f.Author)) {
			continue
		}
		ps.Items = append(ps.Items, it)
		ps.ByStatus[it.Status]++
		if it.Closed == nil {
			ps.ByPriority[it.Priority]++
			if it.Target != "" && it.Target < today {
				ps.Overdue++
			}
		}
		for _, a := range it.Assignees {
			if f.Author == "" || f.Author == a {
				c := person(a)
				c.Tasks++
				if it.Closed != nil {
					c.TasksDone++
				}
			}
		}
	}
	rank := func(order []string, v string) int {
		if i := slices.Index(order, v); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortFunc(ps.Items, func(a, b github.Item) int {
		return cmp.Or(
			cmp.Compare(rank(p.Statuses, a.Status), rank(p.Statuses, b.Status)),
			cmp.Compare(rank(p.Priorities, a.Priority), rank(p.Priorities, b.Priority)),
			b.Created.Compare(a.Created))
	})
	return ps
}

func Summarize(d github.Data, f Filter, since, until time.Time) Summary {
	s := Summary{Days: map[string]int{}, People: map[string]*Counts{}, Repos: map[string]*Counts{}}
	s.Authors = map[string]bool{}
	get := func(m map[string]*Counts, k string) *Counts {
		if m[k] == nil {
			m[k] = &Counts{Authors: map[string]bool{}}
		}
		return m[k]
	}
	add := func(repo, author string, fn func(*Counts)) {
		for _, c := range []*Counts{&s.Counts, get(s.People, author), get(s.Repos, repo)} {
			fn(c)
			c.Authors[author] = true
		}
	}

	for _, c := range d.Commits {
		if f.ok(c.Repo, c.Author) {
			s.Days[c.Date.Local().Format(time.DateOnly)]++
			add(c.Repo, c.Author, func(x *Counts) { x.Commits++; x.Add += c.Add; x.Del += c.Del })
		}
	}
	var merge []time.Duration
	for _, p := range d.PRs {
		for _, r := range Reviewers(p, since, until) {
			if f.ok(p.Repo, r) {
				add(p.Repo, r, func(x *Counts) { x.Reviews++ })
			}
		}
		if !f.ok(p.Repo, p.Author) {
			continue
		}
		s.PRList = append(s.PRList, p)
		add(p.Repo, p.Author, func(x *Counts) {
			x.PRs++
			switch p.State {
			case "MERGED":
				x.Merged++
			case "OPEN":
				x.Open++
			}
		})
		if p.Merged != nil {
			merge = append(merge, p.Merged.Sub(p.Created))
		}
	}
	for _, i := range d.Issues {
		if f.ok(i.Repo, i.Author) {
			add(i.Repo, i.Author, func(x *Counts) {
				x.Issues++
				if i.Closed != nil {
					x.ClosedIssues++
				}
			})
		}
	}

	if d.Project != nil {
		s.Project = summarizeProject(d.Project, f, since, until, func(a string) *Counts { return get(s.People, a) })
	}
	slices.SortFunc(s.PRList, func(a, b github.PR) int { return b.Created.Compare(a.Created) })
	if len(merge) > 0 {
		slices.Sort(merge)
		s.MergeTime = merge[len(merge)/2]
	}
	return s
}

// Reviewers counts each person once per PR and ignores replies on one's own PR.
func Reviewers(p github.PR, since, until time.Time) []string {
	var out []string
	for _, r := range p.Reviews {
		if r.Author != p.Author && !r.Date.Before(since) && r.Date.Before(until) && !slices.Contains(out, r.Author) {
			out = append(out, r.Author)
		}
	}
	return out
}

// SortedKeys orders by activity, busiest first.
func SortedKeys(m map[string]*Counts) []string {
	score := func(c *Counts) int { return c.Commits + c.PRs + c.Reviews + c.Issues + c.Tasks }
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return cmp.Or(score(m[b])-score(m[a]), strings.Compare(a, b)) })
	return keys
}

// Without drops everything that belongs to the given repos.
func Without(d github.Data, repos map[string]bool) github.Data {
	d.Commits = slices.DeleteFunc(slices.Clone(d.Commits), func(c github.Commit) bool { return repos[c.Repo] })
	d.PRs = slices.DeleteFunc(slices.Clone(d.PRs), func(p github.PR) bool { return repos[p.Repo] })
	d.Issues = slices.DeleteFunc(slices.Clone(d.Issues), func(i github.Issue) bool { return repos[i.Repo] })
	if d.Project != nil {
		p := *d.Project
		p.Items = slices.DeleteFunc(slices.Clone(p.Items), func(i github.Item) bool { return repos[i.Repo] })
		d.Project = &p
	}
	return d
}
