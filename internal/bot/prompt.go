package bot

import (
	"context"
	"html"
	"regexp"
	"strings"
	"unicode"

	"github.com/noi/sibot/internal/client/chat"
)

// formatMessages wraps each message in a <slack_message> tag, which the
// system prompt (agents/assistant.md) tells the agent to read as data. The
// attributes come from Slack, not from the text, so the agent can tell who
// wrote what even when several messages go in one turn.
func (b *Bot) formatMessages(ctx context.Context, msgs []chat.Inbound) string {
	parts := make([]string, 0, len(msgs))
	for _, m := range msgs {
		name := ""
		if u, err := b.chat.GetUser(ctx, m.UserID); err != nil {
			b.log.WarnContext(ctx, "bot: look up user", "user", m.UserID, "err", err)
		} else if u.DisplayName != "" {
			name = u.DisplayName
		} else {
			name = u.Name
		}
		parts = append(parts, formatMessage(m, name))
	}
	return strings.Join(parts, "\n\n")
}

func formatMessage(m chat.Inbound, userName string) string {
	var b strings.Builder
	b.WriteString(`<slack_message user_id="` + attr(m.UserID) + `"`)
	if userName != "" {
		b.WriteString(` user_name="` + attr(userName) + `"`)
	}
	b.WriteString(` ts="` + attr(m.TS) + `">` + "\n")
	b.WriteString(neutralizeTags(m.Text))
	b.WriteString("\n</slack_message>")
	return b.String()
}

// attr escapes an attribute value. Display names are chosen by users, so a
// quote or a newline in one must not end the attribute or the tag.
func attr(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return html.EscapeString(s)
}

var tagLike = regexp.MustCompile(`(?i)<(\s*/?\s*slack_message)`)

// neutralizeTags escapes the "<" of anything in the text that looks like an
// opening or closing slack_message tag, so a message can't close its own tag
// and pass off what follows as a second message or as text outside the
// tags. The rest of the text is left exactly as Slack sent it.
func neutralizeTags(s string) string {
	return tagLike.ReplaceAllString(s, "&lt;$1")
}
