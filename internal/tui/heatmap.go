package tui

import (
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// levels maps a day count to 0..4 using quartiles of the active days, like GitHub,
// so one huge day doesn't flatten everything else to the lowest shade.
func levels(days map[string]int) func(int) int {
	var vals []int
	for _, n := range days {
		if n > 0 {
			vals = append(vals, n)
		}
	}
	slices.Sort(vals)
	return func(n int) int {
		if n <= 0 {
			return 0
		}
		lvl := 1
		for _, q := range []int{1, 2, 3} {
			if n > vals[len(vals)*q/4] {
				lvl++
			}
		}
		return min(lvl, 4)
	}
}

var (
	shades    = []string{"236", "22", "28", "34", "46"}
	dayLabels = []string{"   ", "Seg", "   ", "Qua", "   ", "Sex", "   "}
	months    = []string{"Jan", "Fev", "Mar", "Abr", "Mai", "Jun", "Jul", "Ago", "Set", "Out", "Nov", "Dez"}
)

// heatmap shows the last maxWeeks weeks of [since, until).
func heatmap(days map[string]int, since, until time.Time, maxWeeks int) string {
	start := since.AddDate(0, 0, -int(since.Weekday()))
	weeks := int(until.Sub(start).Hours()/24/7) + 1
	if weeks > maxWeeks {
		start = start.AddDate(0, 0, 7*(weeks-maxWeeks))
		weeks = maxWeeks
	}
	level := levels(days)

	label := []rune(strings.Repeat(" ", 4+weeks*2+2))
	prev := time.Month(0)
	for w := range weeks {
		if m := start.AddDate(0, 0, 7*w+6).Month(); m != prev { // the week a month starts in
			copy(label[4+w*2:], []rune(months[m-1]))
			prev = m
		}
	}
	var b strings.Builder
	b.WriteString(string(label) + "\n")
	for d := range 7 {
		b.WriteString(dayLabels[d] + " ")
		for w := range weeks {
			day := start.AddDate(0, 0, 7*w+d)
			if day.Before(since) || !day.Before(until) {
				b.WriteString("  ")
				continue
			}
			c := lipgloss.Color(shades[level(days[day.Format(time.DateOnly)])])
			b.WriteString(lipgloss.NewStyle().Foreground(c).Render("■") + " ")
		}
		b.WriteString("\n")
	}
	b.WriteString("    menos ")
	for _, s := range shades {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(s)).Render("■") + " ")
	}
	b.WriteString("mais")
	return b.String()
}
