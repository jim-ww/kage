package site

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// BaseURL is where the site is published, for the absolute links of the
// Markdown versions.
const BaseURL = "https://jim-ww.github.io/kage/"

// markdown converts a page's HTML, as the pages here write it, to Markdown.
func markdown(page, body string) (string, error) {
	nodes, err := html.ParseFragment(strings.NewReader(body), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return "", err
	}
	c := converter{page: page}
	for _, n := range nodes {
		c.block(n)
	}
	out := regexp.MustCompile(`\n{3,}`).ReplaceAllString(c.b.String(), "\n\n")
	return strings.TrimSpace(out) + "\n", nil
}

type converter struct {
	page string // the page's file, links resolve against
	b    strings.Builder
}

func (c *converter) para(s string) {
	if s = strings.TrimSpace(s); s != "" {
		c.b.WriteString(s + "\n\n")
	}
}

func class(n *html.Node) string {
	for _, a := range n.Attr {
		if a.Key == "class" {
			return a.Val
		}
	}
	return ""
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func (c *converter) block(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		c.para(c.inlineText(n.Data))
		return
	case html.ElementNode:
	default:
		return
	}
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4:
		level := int(n.Data[1] - '0')
		c.para(strings.Repeat("#", level) + " " + c.inline(n))
	case atom.P:
		c.para(c.inline(n))
	case atom.Pre:
		c.b.WriteString("```\n" + strings.TrimRight(text(n), "\n") + "\n```\n\n")
	case atom.Ul, atom.Ol:
		i := 0
		for li := n.FirstChild; li != nil; li = li.NextSibling {
			if li.DataAtom != atom.Li {
				continue
			}
			i++
			bullet := "- "
			if n.DataAtom == atom.Ol {
				bullet = fmt.Sprintf("%d. ", i)
			}
			c.b.WriteString(bullet + c.inline(li) + "\n")
		}
		c.b.WriteString("\n")
	case atom.Table:
		c.table(n)
	case atom.Img, atom.Input, atom.Label:
	case atom.Div:
		switch class(n) {
		case "note":
			var inner converter
			inner.page = c.page
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				inner.block(ch)
			}
			for _, line := range strings.Split(strings.TrimSpace(inner.b.String()), "\n") {
				c.b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
			}
			c.b.WriteString("\n")
			return
		case "opt-head":
			// A reference entry: its name, then its type and default.
			var name, meta string
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				if ch.DataAtom == atom.A {
					name = text(ch)
				} else {
					meta += c.inline(ch)
				}
			}
			c.para("### `" + name + "`")
			c.para(meta)
			return
		}
		fallthrough
	default:
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			c.block(ch)
		}
	}
}

func (c *converter) table(n *html.Node) {
	var rows [][]string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.DataAtom == atom.Tr {
			var row []string
			for td := n.FirstChild; td != nil; td = td.NextSibling {
				if td.DataAtom == atom.Td || td.DataAtom == atom.Th {
					row = append(row, strings.ReplaceAll(c.inline(td), "|", `\|`))
				}
			}
			rows = append(rows, row)
			return
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	if len(rows) == 0 {
		return
	}
	header := rows[0]
	hasHeader := n.FirstChild != nil && strings.Contains(renderNode(n), "<th")
	if !hasHeader {
		header = make([]string, len(rows[0]))
	} else {
		rows = rows[1:]
	}
	c.b.WriteString("| " + strings.Join(header, " | ") + " |\n")
	c.b.WriteString("|" + strings.Repeat(" --- |", len(header)) + "\n")
	for _, r := range rows {
		c.b.WriteString("| " + strings.Join(r, " | ") + " |\n")
	}
	c.b.WriteString("\n")
}

func renderNode(n *html.Node) string {
	var b strings.Builder
	html.Render(&b, n)
	return b.String()
}

var space = regexp.MustCompile(`\s+`)

func (c *converter) inlineText(s string) string {
	return space.ReplaceAllString(s, " ")
}

// inline is n's content as one line of Markdown.
func (c *converter) inline(n *html.Node) string {
	var b strings.Builder
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		switch ch.Type {
		case html.TextNode:
			b.WriteString(c.inlineText(ch.Data))
			continue
		case html.ElementNode:
		default:
			continue
		}
		switch ch.DataAtom {
		case atom.Code, atom.Kbd:
			b.WriteString("`" + text(ch) + "`")
		case atom.Strong, atom.B:
			b.WriteString("**" + strings.TrimSpace(c.inline(ch)) + "**")
		case atom.Em, atom.I:
			b.WriteString("*" + strings.TrimSpace(c.inline(ch)) + "*")
		case atom.A:
			label := strings.TrimSpace(c.inline(ch))
			if href := c.url(attr(ch, "href")); href != "" {
				b.WriteString("[" + label + "](" + href + ")")
			} else {
				b.WriteString(label)
			}
		case atom.Br:
			b.WriteString(" ")
		case atom.P, atom.Ul, atom.Ol, atom.Div:
			b.WriteString(" " + c.inline(ch) + " ")
		case atom.Li:
			b.WriteString(" " + c.inline(ch) + ";")
		default:
			b.WriteString(c.inline(ch))
		}
	}
	return strings.TrimSpace(space.ReplaceAllString(b.String(), " "))
}

// url makes a link of the site absolute, to the Markdown version of the
// page it's on.
func (c *converter) url(href string) string {
	switch {
	case href == "":
		return ""
	case strings.Contains(href, "://"):
		return href
	case strings.HasPrefix(href, "#"):
		return BaseURL + c.page + ".html.md" + href
	}
	page, frag, _ := strings.Cut(href, "#")
	u := BaseURL + page
	if strings.HasSuffix(page, ".html") {
		u += ".md"
	}
	if frag != "" {
		u += "#" + frag
	}
	return u
}

// text is n's text, as is.
func text(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		b.WriteString(text(ch))
	}
	return b.String()
}
