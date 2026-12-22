package mail

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// htmlText returns the text of an HTML message: what a reader sees, one line per block and table
// row, table cells apart by a tab. Addresses of links and pictures are not text.
func htmlText(s string) string {
	var b strings.Builder
	space := false // white space is due before the next word
	line := func() {
		if t := b.String(); t != "" && !strings.HasSuffix(t, "\n\n") {
			b.WriteByte('\n')
		}
		space = false
	}
	z := html.NewTokenizer(strings.NewReader(s))
	hidden, pre := 0, 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(b.String())
		case html.TextToken:
			if hidden > 0 {
				continue
			}
			t := z.Token().Data
			if pre > 0 {
				b.WriteString(t)
				continue
			}
			for i, w := range strings.FieldsFunc(t, isHTMLSpace) {
				if space || i > 0 || strings.IndexFunc(t, isHTMLSpace) == 0 {
					if have := b.String(); have != "" && !strings.HasSuffix(have, "\n") && !strings.HasSuffix(have, "\t") {
						b.WriteByte(' ')
					}
				}
				b.WriteString(w)
				space = false
			}
			space = space || t != "" && isHTMLSpace(rune(t[len(t)-1]))
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			t := z.Token()
			open := t.Type == html.StartTagToken
			switch t.DataAtom {
			case atom.Script, atom.Style, atom.Head, atom.Title:
				if open {
					hidden++
				} else if t.Type == html.EndTagToken && hidden > 0 {
					hidden--
				}
			case atom.Body: // also where the end tag of head was left out
				hidden = 0
			case atom.Pre:
				if open {
					pre++
				} else if pre > 0 {
					pre--
				}
				line()
			case atom.Br:
				if t.Type != html.EndTagToken {
					b.WriteByte('\n')
					space = false
				}
			case atom.Td, atom.Th:
				if t.Type == html.EndTagToken {
					b.WriteByte('\t')
				}
			case atom.P, atom.Div, atom.Tr, atom.Table, atom.Ul, atom.Ol, atom.Blockquote, atom.H1, atom.H2, atom.H3, atom.H4,
				atom.H5, atom.H6, atom.Hr, atom.Section, atom.Article:
				if have := b.String(); have != "" && !strings.HasSuffix(have, "\n") {
					line()
				}
			case atom.Li:
				if have := b.String(); have != "" && !strings.HasSuffix(have, "\n") {
					line()
				}
				if open {
					b.WriteString("- ")
				}
			}
		}
	}
}

// isHTMLSpace reports the white space HTML folds; a no-break space is not among it.
func isHTMLSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' }
