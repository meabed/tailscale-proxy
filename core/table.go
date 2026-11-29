package core

// Terminal output for people: aligned tables with room to breathe, and a little
// colour when stdout is a terminal and NO_COLOR is unset. Piped output (and
// --json) stays plain, so scripts and agents read the same text.

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"unicode/utf8"
)

type tone string

const (
	plain tone = ""
	bold  tone = "1"
	dim   tone = "2"
	green tone = "32"
	blue  tone = "34"
	red   tone = "31"
	amber tone = "33"
)

var stdoutColor = sync.OnceValue(func() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
})

// paint is s in tone t (only on a colour terminal).
func paint(t tone, s string) string {
	if t == plain || s == "" || !stdoutColor() {
		return s
	}
	return "\x1b[" + string(t) + "m" + s + "\x1b[0m"
}

// cell is one table cell: its text and its tone.
type cell struct {
	text string
	tone tone
}

func cl(text string, t tone) cell { return cell{text, t} }

// table prints rows in aligned columns, two spaces apart, with an optional
// dim header and a blank line where a group ends.
type table struct {
	head []string
	rows [][]cell
	gaps map[int]bool // a blank line before row i
}

func (t *table) add(cells ...cell) { t.rows = append(t.rows, cells) }

// gap puts a blank line before the next row.
func (t *table) gap() {
	if t.gaps == nil {
		t.gaps = map[int]bool{}
	}
	t.gaps[len(t.rows)] = true
}

func (t *table) print(indent string) {
	cols := len(t.head)
	for _, r := range t.rows {
		cols = max(cols, len(r))
	}
	width := make([]int, cols)
	for i, h := range t.head {
		width[i] = utf8.RuneCountInString(h)
	}
	for _, r := range t.rows {
		for i, c := range r {
			if i < cols-1 { // the last column is never padded
				width[i] = max(width[i], utf8.RuneCountInString(c.text))
			}
		}
	}
	line := func(cells []cell) {
		var b strings.Builder
		b.WriteString(indent)
		for i, c := range cells {
			b.WriteString(paint(c.tone, c.text))
			if i < len(cells)-1 {
				b.WriteString(strings.Repeat(" ", width[i]-utf8.RuneCountInString(c.text)+3))
			}
		}
		fmt.Println(strings.TrimRight(b.String(), " "))
	}
	if len(t.head) > 0 {
		hs := make([]cell, len(t.head))
		for i, h := range t.head {
			hs[i] = cl(h, dim)
		}
		line(hs)
	}
	for i, r := range t.rows {
		if t.gaps[i] && i > 0 {
			fmt.Println()
		}
		line(r)
	}
}

// linkTone colours a link by who reaches it: green this machine, blue online.
func linkTone(provider, state string) tone {
	switch {
	case state != "up" && state != "online":
		return dim
	case provider == "local":
		return green
	}
	return blue
}
