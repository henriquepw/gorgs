package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
)

type Commit struct {
	Repo, Author, OID string
	Date              time.Time
	Add, Del          int
}

type Review struct {
	Author string
	Date   time.Time
}

type PR struct {
	Repo, Author, Title, State string
	Number, Add, Del, Comments int
	Created                    time.Time
	Merged                     *time.Time
	Reviews                    []Review
}

type Issue struct {
	Repo, Author string
	Number       int
	Created      time.Time
	Closed       *time.Time
}

type Item struct {
	Kind, Repo, Title, Author string
	Number                    int
	Created                   time.Time
	Closed                    *time.Time
	Assignees                 []string
	Status, Priority, Target  string // Target is YYYY-MM-DD, empty when unset
}

type Project struct {
	Title                string
	Statuses, Priorities []string // board order
	Items                []Item
}

type Data struct {
	Commits []Commit
	PRs     []PR
	Issues  []Issue
	Project *Project
}

type pageInfo struct {
	HasNextPage bool
	EndCursor   string
}

// actor is nil when the GitHub account was deleted.
type actor struct{ Login string }

func (a *actor) name() string {
	if a == nil {
		return "ghost"
	}
	return a.Login
}

// repoQuery pages commits, PRs and issues together; @include drops a connection once it is done.
const repoQuery = `query($owner:String!,$name:String!,$since:GitTimestamp!,$c:Boolean!,$p:Boolean!,$i:Boolean!,$cc:String,$pc:String,$ic:String){
repository(owner:$owner,name:$name){
defaultBranchRef @include(if:$c){target{... on Commit{history(first:100,after:$cc,since:$since){pageInfo{hasNextPage endCursor}
nodes{oid committedDate additions deletions author{name user{login}}}}}}}
pullRequests(first:50,after:$pc,orderBy:{field:UPDATED_AT,direction:DESC}) @include(if:$p){pageInfo{hasNextPage endCursor}
nodes{number title state createdAt updatedAt mergedAt additions deletions author{login} comments{totalCount}
reviews(first:100){nodes{author{login} submittedAt}}}}
issues(first:100,after:$ic,orderBy:{field:UPDATED_AT,direction:DESC}) @include(if:$i){pageInfo{hasNextPage endCursor}
nodes{number createdAt updatedAt closedAt author{login}}}}}`

const projectQuery = `query($org:String!,$number:Int!,$cursor:String){organization(login:$org){projectV2(number:$number){title
status:field(name:"Status"){... on ProjectV2SingleSelectField{options{name}}}
priority:field(name:"Priority"){... on ProjectV2SingleSelectField{options{name}}}
items(first:100,after:$cursor){pageInfo{hasNextPage endCursor} nodes{type
content{... on Issue{number title createdAt closedAt repository{name} author{login} assignees(first:10){nodes{login}}}
... on PullRequest{number title createdAt closedAt repository{name} author{login} assignees(first:10){nodes{login}}}
... on DraftIssue{title createdAt creator{login} assignees(first:10){nodes{login}}}}
fieldValues(first:20){nodes{
... on ProjectV2ItemFieldSingleSelectValue{name field{... on ProjectV2FieldCommon{name}}}
... on ProjectV2ItemFieldDateValue{date field{... on ProjectV2FieldCommon{name}}}}}}}}}}`

// graphql shells out to `gh api` so auth comes from the user's gh login.
func graphql(out any, query string, vars map[string]any) error {
	args := []string{"api", "graphql", "-f", "query=" + query}
	for k, v := range vars {
		switch v := v.(type) {
		case nil:
			args = append(args, "-F", k+"=null")
		case int, bool:
			args = append(args, "-F", fmt.Sprintf("%s=%v", k, v))
		default:
			args = append(args, "-f", fmt.Sprintf("%s=%v", k, v))
		}
	}
	var err error
	for range 5 { // the network drops parallel requests now and then
		var b []byte
		if b, err = exec.Command("gh", args...).Output(); err == nil {
			return json.Unmarshal(b, out)
		}
		if e, ok := err.(*exec.ExitError); ok {
			err = errors.New(strings.TrimSpace(string(e.Stderr)))
		}
		time.Sleep(2 * time.Second)
	}
	return err
}

// FetchRepo takes commits since commitSince and PRs/issues updated at or after since.
func FetchRepo(org, repo string, commitSince, since time.Time) (cs []Commit, prs []PR, is []Issue, err error) {
	vars := map[string]any{"owner": org, "name": repo, "since": commitSince.Format(time.RFC3339),
		"c": true, "p": true, "i": true, "cc": nil, "pc": nil, "ic": nil}
	for vars["c"] == true || vars["p"] == true || vars["i"] == true {
		var r struct {
			Data struct {
				Repository struct {
					DefaultBranchRef *struct {
						Target struct {
							History struct {
								PageInfo pageInfo
								Nodes    []struct {
									OID                  string
									CommittedDate        time.Time
									Additions, Deletions int
									Author               struct {
										Name string
										User *actor
									}
								}
							}
						}
					}
					PullRequests *struct {
						PageInfo pageInfo
						Nodes    []struct {
							Number               int
							Title, State         string
							CreatedAt, UpdatedAt time.Time
							MergedAt             *time.Time
							Additions, Deletions int
							Author               *actor
							Comments             struct{ TotalCount int }
							Reviews              struct {
								Nodes []struct {
									Author      *actor
									SubmittedAt time.Time
								}
							}
						}
					}
					Issues *struct {
						PageInfo pageInfo
						Nodes    []struct {
							Number               int
							CreatedAt, UpdatedAt time.Time
							ClosedAt             *time.Time
							Author               *actor
						}
					}
				}
			}
		}
		if err := graphql(&r, repoQuery, vars); err != nil {
			return cs, prs, is, err
		}
		repoData := r.Data.Repository
		next := func(flag, cursor string, page pageInfo, more bool) {
			vars[flag] = more && page.HasNextPage
			vars[cursor] = page.EndCursor
		}

		if ref := repoData.DefaultBranchRef; ref != nil {
			h := ref.Target.History
			for _, n := range h.Nodes {
				author := n.Author.Name
				if n.Author.User != nil {
					author = n.Author.User.Login
				}
				cs = append(cs, Commit{repo, author, n.OID, n.CommittedDate, n.Additions, n.Deletions})
			}
			next("c", "cc", h.PageInfo, true)
		} else {
			vars["c"] = false // skipped or empty repo
		}

		if c := repoData.PullRequests; c != nil {
			more := true
			for _, n := range c.Nodes {
				if more = !n.UpdatedAt.Before(since); !more {
					break
				}
				p := PR{repo, n.Author.name(), n.Title, n.State, n.Number, n.Additions, n.Deletions, n.Comments.TotalCount, n.CreatedAt, n.MergedAt, nil}
				for _, rv := range n.Reviews.Nodes {
					p.Reviews = append(p.Reviews, Review{rv.Author.name(), rv.SubmittedAt})
				}
				prs = append(prs, p)
			}
			next("p", "pc", c.PageInfo, more)
		}

		if c := repoData.Issues; c != nil {
			more := true
			for _, n := range c.Nodes {
				if more = !n.UpdatedAt.Before(since); !more {
					break
				}
				is = append(is, Issue{repo, n.Author.name(), n.Number, n.CreatedAt, n.ClosedAt})
			}
			next("i", "ic", c.PageInfo, more)
		}
	}
	return cs, prs, is, nil
}

func FetchProject(org string, number int) (*Project, error) {
	type options struct{ Options []struct{ Name string } }
	names := func(o *options) (out []string) {
		if o != nil {
			for _, x := range o.Options {
				out = append(out, x.Name)
			}
		}
		return out
	}
	p := &Project{}
	vars := map[string]any{"org": org, "number": number, "cursor": nil}
	for {
		var r struct {
			Data struct {
				Organization struct {
					ProjectV2 *struct {
						Title            string
						Status, Priority *options
						Items            struct {
							PageInfo pageInfo
							Nodes    []struct {
								Type    string
								Content *struct {
									Number          int
									Title           string
									CreatedAt       time.Time
									ClosedAt        *time.Time
									Repository      *struct{ Name string }
									Author, Creator *actor
									Assignees       struct{ Nodes []actor }
								}
								FieldValues struct {
									Nodes []struct {
										Name, Date string
										Field      struct{ Name string }
									}
								}
							}
						}
					}
				}
			}
		}
		if err := graphql(&r, projectQuery, vars); err != nil {
			return p, err
		}
		pv := r.Data.Organization.ProjectV2
		if pv == nil {
			return nil, fmt.Errorf("project %d not found in %s", number, org)
		}
		p.Title, p.Statuses, p.Priorities = pv.Title, names(pv.Status), names(pv.Priority)
		for _, n := range pv.Items.Nodes {
			c := n.Content
			if c == nil { // item from a repo the user can't read
				continue
			}
			it := Item{Kind: n.Type, Title: c.Title, Number: c.Number, Created: c.CreatedAt, Closed: c.ClosedAt}
			if c.Repository != nil {
				it.Repo = c.Repository.Name
			}
			if c.Author == nil {
				c.Author = c.Creator
			}
			it.Author = c.Author.name()
			for _, a := range c.Assignees.Nodes {
				it.Assignees = append(it.Assignees, a.Login)
			}
			for _, f := range n.FieldValues.Nodes {
				switch f.Field.Name {
				case "Status":
					it.Status = f.Name
				case "Priority":
					it.Priority = f.Name
				case "Target date":
					it.Target = f.Date
				}
			}
			p.Items = append(p.Items, it)
		}
		if !pv.Items.PageInfo.HasNextPage {
			return p, nil
		}
		vars["cursor"] = pv.Items.PageInfo.EndCursor
	}
}

func ListRepos(org string, exclude []string) ([]string, error) {
	out, err := exec.Command("gh", "repo", "list", org, "--limit", "1000", "--json", "name", "--jq", ".[].name").Output()
	if err != nil {
		return nil, fmt.Errorf("gh repo list %s: %w", org, err)
	}
	return slices.DeleteFunc(strings.Fields(string(out)), func(r string) bool { return slices.Contains(exclude, r) }), nil
}

func ListOrgs() ([]string, error) {
	out, err := exec.Command("gh", "api", "user/orgs", "--paginate", "--jq", ".[].login").Output()
	if err != nil {
		return nil, fmt.Errorf("gh api user/orgs: %w", err)
	}
	return strings.Fields(string(out)), nil
}

type ProjectRef struct {
	Number int
	Title  string
}

// ListProjects returns the org's open projects.
// ponytail: first page only, paginate when an org outgrows it.
func ListProjects(org string) ([]ProjectRef, error) {
	var r struct {
		Data struct {
			Organization struct {
				ProjectsV2 struct {
					Nodes []struct {
						Number int
						Title  string
						Closed bool
					}
				}
			}
		}
	}
	q := `query($org:String!){organization(login:$org){projectsV2(first:100,orderBy:{field:TITLE,direction:ASC}){nodes{number title closed}}}}`
	if err := graphql(&r, q, map[string]any{"org": org}); err != nil {
		return nil, err
	}
	var out []ProjectRef
	for _, n := range r.Data.Organization.ProjectsV2.Nodes {
		if !n.Closed {
			out = append(out, ProjectRef{n.Number, n.Title})
		}
	}
	return out, nil
}
