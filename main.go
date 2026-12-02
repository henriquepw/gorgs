package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/henriquepw/gorgs/internal/cache"
	"github.com/henriquepw/gorgs/internal/tui"
)

func main() {
	since := flag.String("since", time.Now().AddDate(-1, 0, 0).Format(time.DateOnly), "start date (YYYY-MM-DD)")
	until := flag.String("until", time.Now().Format(time.DateOnly), "end date, inclusive (YYYY-MM-DD)")
	exclude := flag.String("exclude", "", "comma-separated repos to skip")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: gorgs [flags] [org]")
		flag.PrintDefaults()
	}
	flag.Parse()
	from, err1 := time.ParseInLocation(time.DateOnly, *since, time.Local)
	to, err2 := time.ParseInLocation(time.DateOnly, *until, time.Local)
	if err1 != nil || err2 != nil || to.Before(from) {
		fmt.Fprintln(os.Stderr, "invalid period, use YYYY-MM-DD with since <= until")
		os.Exit(2)
	}
	db, err := cache.Open()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cache:", err)
		os.Exit(1)
	}
	defer db.Close()
	m := tui.New(db, flag.Arg(0), strings.Split(*exclude, ","), from, to.AddDate(0, 0, 1))
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
