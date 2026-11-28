package main

import (
	"strconv"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The tray menu is described as rows (data) and rendered into the native menu
// once. A refresh that keeps the same rows only changes their text, ticks and
// enabled state in place, so a menu the user has open never closes or jumps
// while CPU and memory tick; a refresh with other rows (an app started, a
// setting that shows more) builds the menu again.

type rowKind int

const (
	item rowKind = iota
	check
	radio
	separator
	header
	submenu
)

type row struct {
	kind    rowKind
	label   string
	tip     string
	checked bool
	off     bool   // shown, but not clickable
	icon    []byte // a small image before the label
	key     string // what the row acts on (an app's name and port): another key is another menu
	accel   string // e.g. "CmdOrCtrl+Q"
	click   func()
	sub     []row
}

func action(label string, click func()) row { return row{kind: item, label: label, click: click} }
func info(label string) row                 { return row{kind: item, label: label, off: true} }
func toggle(label string, on bool, set func(bool)) row {
	return row{kind: check, label: label, checked: on, click: func() { set(!on) }}
}
func choice(label string, on bool, pick func()) row {
	return row{kind: radio, label: label, checked: on, click: pick}
}
func line() row                           { return row{kind: separator} }
func heading(label string) row            { return row{kind: header, label: label, off: true} }
func group(label string, rows ...row) row { return row{kind: submenu, label: label, sub: rows} }
func (r row) withIcon(icon []byte) row    { r.icon = icon; return r }
func (r row) withKey(key string) row      { r.key = key; return r }
func (r row) withTip(tip string) row      { r.tip = tip; return r }
func (r row) withAccel(accel string) row  { r.accel = accel; return r }
func (r row) disabled(off bool) row       { r.off = r.off || off; return r }

// shape is everything a refresh cannot change in place: the kinds, their order
// and nesting, the keys, and which rows have an icon.
func shape(rows []row) string {
	var b strings.Builder
	var walk func([]row)
	walk = func(rs []row) {
		for _, r := range rs {
			b.WriteString(strconv.Itoa(int(r.kind)))
			b.WriteString(r.key)
			if r.icon != nil {
				b.WriteByte('i')
			}
			if r.kind == separator || r.kind == header {
				b.WriteString(r.label) // headers are not relabelled on every platform
			}
			if r.kind == submenu {
				b.WriteByte('[')
				walk(r.sub)
				b.WriteByte(']')
			}
			b.WriteByte(';')
		}
	}
	walk(rows)
	return b.String()
}

// liveMenu is the tray's menu and the rows it shows.
type liveMenu struct {
	tray  *application.SystemTray
	shape string
	items []*application.MenuItem // parallel to rows (nil where the platform shows nothing)

	mu   sync.Mutex
	rows []row // flattened, in render order: a click runs the latest row's action
}

func (l *liveMenu) setRows(flat []row) {
	l.mu.Lock()
	l.rows = flat
	l.mu.Unlock()
}

// clicked runs row i's action off the main thread.
func (l *liveMenu) clicked(i int) {
	l.mu.Lock()
	var click func()
	if i < len(l.rows) {
		click = l.rows[i].click
	}
	l.mu.Unlock()
	if click != nil {
		go click()
	}
}

func flatten(rows []row) []row {
	var out []row
	for _, r := range rows {
		out = append(out, r)
		if r.kind == submenu {
			out = append(out, flatten(r.sub)...)
		}
	}
	return out
}

// show puts rows on screen: in place when only text and state changed, else as
// a new menu. Call it on the main thread.
func (l *liveMenu) show(rows []row) {
	flat := flatten(rows)
	if s := shape(rows); s == l.shape {
		l.mu.Lock()
		prev := l.rows
		l.mu.Unlock()
		for i, r := range flat {
			it := l.items[i]
			if it == nil {
				continue
			}
			if r.kind != separator && it.Label() != r.label {
				it.SetLabel(r.label)
			}
			if it.Tooltip() != r.tip {
				it.SetTooltip(r.tip)
			}
			if (r.kind == check || r.kind == radio) && it.Checked() != r.checked {
				it.SetChecked(r.checked)
			}
			if r.kind != separator && r.kind != header && it.Enabled() == r.off {
				it.SetEnabled(!r.off)
			}
			if r.icon != nil && (i >= len(prev) || len(prev[i].icon) == 0 || &r.icon[0] != &prev[i].icon[0]) {
				it.SetBitmap(r.icon)
			}
		}
		l.setRows(flat)
		return
	}
	m := application.NewMenu()
	l.items = l.items[:0]
	l.render(m, rows)
	l.setRows(flat)
	l.shape = shape(rows)
	l.tray.SetMenu(m)
}

func (l *liveMenu) render(m *application.Menu, rows []row) {
	for _, r := range rows {
		i := len(l.items)
		before := len(menuItems(m))
		var it *application.MenuItem
		switch r.kind {
		case separator:
			m.AddSeparator()
		case header:
			m.AddSectionHeader(r.label)
			if len(menuItems(m)) == before { // no section headers here: a plain disabled row
				m.Add(r.label).SetEnabled(false)
			}
		case check:
			m.AddCheckbox(r.label, r.checked)
		case radio:
			m.AddRadio(r.label, r.checked)
		case submenu:
			sub := m.AddSubmenu(r.label)
			it = m.ItemAt(before)
			l.items = append(l.items, it)
			l.render(sub, r.sub)
		default:
			m.Add(r.label)
		}
		if r.kind != submenu {
			it = m.ItemAt(before)
			l.items = append(l.items, it)
		}
		if it == nil {
			continue
		}
		if r.tip != "" {
			it.SetTooltip(r.tip)
		}
		if r.icon != nil {
			it.SetBitmap(r.icon)
		}
		if r.accel != "" {
			it.SetAccelerator(r.accel)
		}
		if r.off && r.kind != header {
			it.SetEnabled(false)
		}
		if r.kind != separator && r.kind != header && r.kind != submenu {
			it.OnClick(func(*application.Context) { l.clicked(i) })
		}
	}
}

// menuItems are m's rows so far (ItemAt until it runs out).
func menuItems(m *application.Menu) []*application.MenuItem {
	var out []*application.MenuItem
	for i := 0; ; i++ {
		it := m.ItemAt(i)
		if it == nil {
			return out
		}
		out = append(out, it)
	}
}
