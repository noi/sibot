package slack

import (
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/slack-go/slack"
)

// toMrkdwn converts the Markdown an agent writes to Slack mrkdwn. It covers
// what agents actually use: emphasis, strikethrough, code, links, headings,
// lists, quotes and rules. Tables have no mrkdwn equivalent and go into a code
// block as written, so the columns stay legible. Anything else passes through
// as text.
func toMrkdwn(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimLeft(line, " \t")

		if marker, ok := fenceOpen(trimmed); ok {
			indent := len(line) - len(trimmed)
			out = append(out, "```")
			for i++; i < len(lines) && !isFenceClose(lines[i], marker); i++ {
				out = append(out, escapeText(trimIndent(lines[i], indent)))
			}
			out = append(out, "```")
			continue
		}

		if isTableRow(trimmed) {
			out = append(out, "```")
			for ; i < len(lines) && isTableRow(strings.TrimLeft(lines[i], " \t")); i++ {
				out = append(out, escapeText(strings.TrimLeft(lines[i], " \t")))
			}
			i--
			out = append(out, "```")
			continue
		}

		out = append(out, convertLine(line))
	}
	return strings.Join(out, "\n")
}

var (
	headingRe  = regexp.MustCompile(`^#{1,6}[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$`)
	ruleRe     = regexp.MustCompile(`^(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	bulletRe   = regexp.MustCompile(`^[-*+][ \t]+(.*)$`)
	orderedRe  = regexp.MustCompile(`^(\d{1,9})[.)][ \t]+(.*)$`)
	taskRe     = regexp.MustCompile(`^\[([ xX])\][ \t]+(.*)$`)
	slackRefRe = regexp.MustCompile(`^(?:@[UW][A-Z0-9]+|#C[A-Z0-9]+)(?:\|[^<>]*)?$`)
	autolinkRe = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*://|mailto:)[^\s<>]+$`)
	urlEscaper = strings.NewReplacer("&", "&amp;", "|", "%7C", ">", "%3E", "<", "%3C", " ", "%20")
)

func convertLine(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(trimmed)]
	switch {
	case trimmed == "":
		return ""
	case ruleRe.MatchString(trimmed):
		return "──────────"
	}
	if m := headingRe.FindStringSubmatch(trimmed); m != nil {
		if m[1] == "" {
			return ""
		}
		// mrkdwn has no headings; a bold line is the closest. Inner bold
		// would close it early, so the heading text is rendered without it.
		return "*" + inline(m[1], true) + "*"
	}
	if rest, ok := strings.CutPrefix(trimmed, ">"); ok {
		return "> " + convertLine(strings.TrimPrefix(rest, " "))
	}
	if m := bulletRe.FindStringSubmatch(trimmed); m != nil {
		bullet := "•"
		if indent != "" {
			bullet = "◦"
		}
		item := m[1]
		if t := taskRe.FindStringSubmatch(item); t != nil {
			box := "☐"
			if t[1] != " " {
				box = "☑"
			}
			item = box + " " + t[2]
		}
		return indent + bullet + " " + inline(item, false)
	}
	if m := orderedRe.FindStringSubmatch(trimmed); m != nil {
		return indent + m[1] + ". " + inline(m[2], false)
	}
	return indent + inline(trimmed, false)
}

// inline converts span-level Markdown. With plainBold, **strong** keeps only
// its text (for contexts that are already bold).
func inline(s string, plainBold bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]):
			b.WriteString(escapeText(s[i+1 : i+2]))
			i += 2

		case c == '`':
			n := runLen(s, i, '`')
			j := strings.Index(s[i+n:], strings.Repeat("`", n))
			if j < 0 {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
			code := s[i+n : i+n+j]
			if n > 1 {
				code = strings.TrimSpace(code)
			}
			b.WriteString("`" + escapeText(code) + "`")
			i += n + j + n

		case c == '!' && i+1 < len(s) && s[i+1] == '[':
			text, url, end, ok := parseLink(s, i+1)
			if !ok {
				b.WriteByte('!')
				i++
				continue
			}
			if text == "" {
				text = url
			}
			b.WriteString(slackLink(url, escapeText(text)))
			i = end

		case c == '[':
			text, url, end, ok := parseLink(s, i)
			if !ok {
				b.WriteString("[")
				i++
				continue
			}
			b.WriteString(slackLink(url, inline(text, true)))
			i = end

		case c == '<':
			if j := strings.IndexByte(s[i:], '>'); j > 0 {
				inner := s[i+1 : i+j]
				// User and channel references are kept so the agent can
				// mention people; <!here>, <!channel> and the like are
				// escaped so model output can never ping a whole channel.
				if autolinkRe.MatchString(inner) || slackRefRe.MatchString(inner) {
					b.WriteString("<" + inner + ">")
					i += j + 1
					continue
				}
			}
			b.WriteString("&lt;")
			i++

		case c == '>':
			b.WriteString("&gt;")
			i++
		case c == '&':
			b.WriteString("&amp;")
			i++

		case c == '~' && strings.HasPrefix(s[i:], "~~"):
			if j := findClose(s, i+2, "~~"); j >= 0 {
				b.WriteString("~" + inline(s[i+2:j], plainBold) + "~")
				i = j + 2
				continue
			}
			b.WriteString("~~")
			i += 2

		case c == '*' || c == '_':
			n := runLen(s, i, c)
			// Underscores inside words (snake_case) are not emphasis.
			if c == '_' && isWordByte(prevByte(s, i)) {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
			if out, end, ok := emphasis(s, i, c, min(n, 3), plainBold); ok {
				b.WriteString(out)
				i = end
				continue
			}
			b.WriteString(s[i : i+n])
			i += n

		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// emphasis converts the span opened by n (1–3) copies of c at s[i]. Runs
// that don't close the same way stay literal rather than being guessed at.
func emphasis(s string, i int, c byte, n int, plainBold bool) (string, int, bool) {
	delim := strings.Repeat(string(c), n)
	j := findClose(s, i+n, delim)
	if j < 0 || (c == '_' && isWordByte(nextByte(s, j+n))) {
		return "", 0, false
	}
	inner := inline(s[i+n:j], plainBold)
	switch {
	case n == 1, n == 3 && plainBold:
		inner = "_" + inner + "_"
	case n == 3:
		inner = "*_" + inner + "_*"
	case !plainBold:
		inner = "*" + inner + "*"
	}
	return inner, j + n, true
}

// findClose returns the index of the delimiter closing an emphasis span whose
// content starts at from, or -1. Content can't start or end with a space,
// and a single-character delimiter doesn't match inside a longer run.
func findClose(s string, from int, delim string) int {
	if from >= len(s) || s[from] == ' ' || s[from] == '\t' {
		return -1
	}
	for j := from + 1; j+len(delim) <= len(s); j++ {
		if s[j] == '`' {
			// Don't close inside a code span.
			n := runLen(s, j, '`')
			if k := strings.Index(s[j+n:], strings.Repeat("`", n)); k >= 0 {
				j += n + k + n - 1
				continue
			}
		}
		if s[j:j+len(delim)] != delim || s[j-1] == ' ' || s[j-1] == '\t' {
			continue
		}
		if s[j-1] == delim[0] || nextByte(s, j+len(delim)) == delim[0] {
			continue
		}
		return j
	}
	return -1
}

// parseLink parses [text](url "title") starting at the '['.
func parseLink(s string, open int) (text, url string, end int, ok bool) {
	depth := 0
	closeText := -1
	for j := open; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				closeText = j
			}
		}
		if closeText >= 0 {
			break
		}
	}
	if closeText < 0 || closeText+1 >= len(s) || s[closeText+1] != '(' {
		return "", "", 0, false
	}
	depth = 0
	for j := closeText + 1; j < len(s); j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				dest := strings.TrimSpace(s[closeText+2 : j])
				if k := strings.IndexAny(dest, " \t"); k >= 0 {
					dest = dest[:k] // drop the title
				}
				dest = strings.TrimSuffix(strings.TrimPrefix(dest, "<"), ">")
				if dest == "" {
					return "", "", 0, false
				}
				return s[open+1 : closeText], dest, j + 1, true
			}
		}
	}
	return "", "", 0, false
}

func slackLink(url, text string) string {
	url = urlEscaper.Replace(url)
	if text == "" || text == url {
		return "<" + url + ">"
	}
	return "<" + url + "|" + text + ">"
}

// escapeText escapes the three characters Slack reserves for its own markup.
func escapeText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func fenceOpen(trimmed string) (string, bool) {
	for _, c := range []byte{'`', '~'} {
		if n := runLen(trimmed, 0, c); n >= 3 {
			// A backtick fence's info string can't contain backticks; if it
			// does, it's inline code on one line, not a fence.
			if c == '`' && strings.Contains(trimmed[n:], "`") {
				return "", false
			}
			return trimmed[:n], true
		}
	}
	return "", false
}

func isFenceClose(line, marker string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, marker) && strings.Trim(t, marker[:1]) == ""
}

func isTableRow(trimmed string) bool {
	return strings.HasPrefix(trimmed, "|")
}

func trimIndent(line string, n int) string {
	for i := 0; i < n && len(line) > 0 && (line[0] == ' ' || line[0] == '\t'); i++ {
		line = line[1:]
	}
	return line
}

func runLen(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

func prevByte(s string, i int) byte {
	if i == 0 {
		return ' '
	}
	return s[i-1]
}

func nextByte(s string, i int) byte {
	if i >= len(s) {
		return ' '
	}
	return s[i]
}

func isWordByte(b byte) bool {
	return b >= 0x80 || b == '_' || ('0' <= b && b <= '9') || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

func isASCIIPunct(b byte) bool {
	return strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", b) >= 0
}

// Slack's limits: 3000 characters per section text, 50 blocks per message.
// The section limit leaves room for the truncation note.
const (
	sectionLimit   = 2900
	maxBlocks      = 50
	truncationNote = "\n_…(truncated)_"
)

// buildBlocks lays the body out as section blocks and the footer as a context
// block under it. fallback is the top-level text Slack shows in notifications.
func buildBlocks(body, footer string) (blocks []slack.Block, fallback string) {
	var sections []string
	if strings.TrimSpace(body) != "" {
		sections = splitSections(body, sectionLimit)
	}
	room := maxBlocks
	if strings.TrimSpace(footer) != "" {
		room--
	}
	if len(sections) > room {
		sections = sections[:room]
		sections[room-1] = closeOpenFence(sections[room-1]) + truncationNote
	}
	for _, s := range sections {
		blocks = append(blocks, slack.NewSectionBlock(slack.NewTextBlockObject(slack.MarkdownType, s, false, false), nil, nil))
	}
	if strings.TrimSpace(footer) != "" {
		footer = truncateUnits(footer, sectionLimit)
		blocks = append(blocks, slack.NewContextBlock("", slack.NewTextBlockObject(slack.MarkdownType, footer, false, false)))
	}

	switch {
	case len(sections) == 0:
		fallback = footer
	case len(sections) == 1:
		fallback = sections[0]
	default:
		fallback = closeOpenFence(sections[0]) + "…"
	}
	return blocks, fallback
}

// splitSections cuts s at line breaks into pieces of at most limit UTF-16
// units (how Slack counts). A code block that straddles a cut is closed and
// reopened so both halves still render as code.
func splitSections(s string, limit int) []string {
	const fence = "```"
	var (
		out    []string
		cur    strings.Builder
		curLen int
		inCode bool
	)
	flush := func() {
		if curLen == 0 {
			return
		}
		text := cur.String()
		if inCode {
			text += "\n" + fence
		}
		out = append(out, text)
		cur.Reset()
		curLen = 0
		if inCode {
			cur.WriteString(fence)
			curLen = len(fence)
		}
	}
	write := func(line string) {
		n := units(line)
		if curLen > 0 {
			n++
		}
		reserve := 0
		if inCode {
			reserve = len(fence) + 1
		}
		if curLen+n+reserve > limit {
			flush()
			n = units(line)
			if curLen > 0 {
				n++
			}
		}
		if curLen > 0 {
			cur.WriteByte('\n')
		}
		cur.WriteString(line)
		curLen += n
	}

	for _, line := range strings.Split(s, "\n") {
		for units(line) > limit-2*(len(fence)+1) {
			head := truncateUnits(line, limit-2*(len(fence)+1))
			write(head)
			line = line[len(head):]
		}
		write(line)
		if line == fence {
			inCode = !inCode
		}
	}
	if curLen > 0 {
		out = append(out, cur.String())
	}
	return out
}

func closeOpenFence(s string) string {
	n := 0
	for _, line := range strings.Split(s, "\n") {
		if line == "```" {
			n++
		}
	}
	if n%2 == 1 {
		return s + "\n```"
	}
	return s
}

func units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// truncateUnits returns the longest prefix of s of at most limit UTF-16
// units, cut on a rune boundary.
func truncateUnits(s string, limit int) string {
	n := 0
	for i, r := range s {
		n += utf16.RuneLen(r)
		if n > limit {
			return s[:i]
		}
	}
	return s
}
