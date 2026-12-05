package main

// Output of the listing commands in the official client's three forms:
// text (a table), json (one line) and json-pretty.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// printJSON writes v as json (one line) or json-pretty.
func printJSON(w io.Writer, v any, format string) error {
	var b []byte
	var err error
	if raw, ok := v.(json.RawMessage); ok {
		var buf bytes.Buffer
		if format == "json-pretty" {
			err = json.Indent(&buf, raw, "", "  ")
		} else {
			err = json.Compact(&buf, raw)
		}
		if err != nil {
			return err
		}
		b = buf.Bytes()
	} else if format == "json-pretty" {
		b, err = json.MarshalIndent(v, "", "  ")
	} else {
		b, err = json.Marshal(v)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}

// table is a text table drawn like the official client's (box lines, a
// double line under the header).
type table struct {
	headers  []string
	rows     [][]string
	noHeader bool
}

func (t *table) add(cells ...string) { t.rows = append(t.rows, cells) }

func (t *table) write(w io.Writer) {
	n := len(t.headers)
	width := make([]int, n)
	for i, h := range t.headers {
		if !t.noHeader {
			width[i] = utf8.RuneCountInString(h)
		}
	}
	for _, r := range t.rows {
		for i := 0; i < n && i < len(r); i++ {
			if l := utf8.RuneCountInString(r[i]); l > width[i] {
				width[i] = l
			}
		}
	}
	line := func(left, fill, mid, right string) {
		var b strings.Builder
		b.WriteString(left)
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(mid)
			}
			b.WriteString(strings.Repeat(fill, width[i]+2))
		}
		b.WriteString(right)
		fmt.Fprintln(w, b.String())
	}
	row := func(cells []string) {
		var b strings.Builder
		b.WriteString("│")
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString("│")
			}
			c := ""
			if i < len(cells) {
				c = cells[i]
			}
			b.WriteString(" " + c + strings.Repeat(" ", width[i]-utf8.RuneCountInString(c)) + " ")
		}
		b.WriteString("│")
		fmt.Fprintln(w, b.String())
	}
	line("┌", "─", "┬", "┐")
	if !t.noHeader {
		row(t.headers)
		line("╞", "═", "╪", "╡")
	}
	for i, r := range t.rows {
		if i > 0 {
			line("├", "─", "┼", "┤")
		}
		row(r)
	}
	line("└", "─", "┴", "┘")
}

// humanBytes is a size as the official client shows one (binary units).
func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	v := float64(n)
	u := -1
	for v >= 1024 && u < len(units)-1 {
		v /= 1024
		u++
	}
	return fmt.Sprintf("%.3f %s", v, units[u])
}

// epochText is a Unix time as the official client's tables show it (UTC).
func epochText(sec int64) string {
	if sec == 0 {
		return ""
	}
	return rfc3339(time.Unix(sec, 0))
}

// fileList renders a snapshot's files as the official client does: the
// names without the server's .didx, .fidx and .blob, sorted, on one line.
func fileList(names []string) string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		for _, ext := range []string{".didx", ".fidx", ".blob"} {
			n = strings.TrimSuffix(n, ext)
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}
