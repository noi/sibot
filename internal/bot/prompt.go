package bot

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"

	"github.com/noi/sibot/internal/client/chat"
)

// entry is one message as the agent sees it: a mention to answer, or, with
// context or linked set, a message from the thread or from a link that is
// there to read only.
type entry struct {
	UserID, BotID, TS, Text string
	Context, Linked, Own    bool
}

func mentionEntry(m chat.Inbound) entry {
	return entry{UserID: m.UserID, TS: m.TS, Text: m.Text}
}

func contextEntry(m chat.Message) entry {
	return entry{UserID: m.UserID, BotID: m.BotID, TS: m.TS, Text: m.Text, Context: true, Own: m.Self}
}

func linkedEntry(m chat.Message) entry {
	return entry{UserID: m.UserID, BotID: m.BotID, TS: m.TS, Text: m.Text, Linked: true, Own: m.Self}
}

// formatMessages wraps the thread's context, then what the mentions link
// to, then the mentions, each message in a <slack_message> tag, which the
// system prompt (agents/assistant.md) tells the agent to read as data. The
// messages of each link are wrapped together in a <slack_link> tag naming
// where they come from. The attributes come from Slack, not from the text,
// so the agent can tell who wrote what and which messages it is asked to
// answer.
func (b *Bot) formatMessages(ctx context.Context, tc threadContext, links []linked, msgs []chat.Inbound) string {
	names := map[string]string{}
	name := func(e entry) string {
		if e.UserID == "" || e.Own {
			return ""
		}
		n, ok := names[e.UserID]
		if !ok {
			n = b.userName(ctx, e.UserID)
			names[e.UserID] = n
		}
		return n
	}
	var parts []string
	if tc.omitted > 0 {
		parts = append(parts, fmt.Sprintf("[sibot: %d earlier messages in this thread were left out.]", tc.omitted))
	}
	for _, m := range tc.msgs {
		e := contextEntry(m)
		parts = append(parts, formatMessage(e, name(e)))
	}
	for _, l := range links {
		if l.note != "" {
			parts = append(parts, fmt.Sprintf("[sibot: the link %s in the mention wasn't read: %s.]", attr(l.link.URL), l.note))
			continue
		}
		parts = append(parts, formatLink(l, name))
	}
	for _, m := range msgs {
		e := mentionEntry(m)
		parts = append(parts, formatMessage(e, name(e)))
	}
	return strings.Join(parts, "\n\n")
}

func formatLink(l linked, name func(entry) string) string {
	var b strings.Builder
	b.WriteString(`<slack_link url="` + attr(l.link.URL) + `" channel_id="` + attr(l.link.ChannelID) + `"`)
	b.WriteString(` ts="` + attr(l.msgs[0].TS) + `"`)
	if l.thread {
		b.WriteString(` thread="true"`)
	}
	if l.omitted > 0 {
		fmt.Fprintf(&b, ` omitted="%d"`, l.omitted)
	}
	b.WriteString(">\n")
	for _, m := range l.msgs {
		e := linkedEntry(m)
		b.WriteString(formatMessage(e, name(e)) + "\n")
	}
	b.WriteString("</slack_link>")
	return b.String()
}

func (b *Bot) userName(ctx context.Context, userID string) string {
	u, err := b.chat.GetUser(ctx, userID)
	if err != nil {
		b.log.WarnContext(ctx, "bot: look up user", "user", userID, "err", err)
		return ""
	}
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.Name
}

func formatMessage(e entry, userName string) string {
	var b strings.Builder
	b.WriteString("<slack_message")
	if e.UserID != "" {
		b.WriteString(` user_id="` + attr(e.UserID) + `"`)
	}
	if e.UserID == "" && e.BotID != "" {
		b.WriteString(` bot_id="` + attr(e.BotID) + `"`)
	}
	if userName != "" {
		b.WriteString(` user_name="` + attr(userName) + `"`)
	}
	b.WriteString(` ts="` + attr(e.TS) + `"`)
	if e.Context {
		b.WriteString(` context="true"`)
	}
	if e.Linked {
		b.WriteString(` linked="true"`)
	}
	if e.Own {
		b.WriteString(` from_you="true"`)
	}
	b.WriteString(">\n")
	b.WriteString(neutralizeTags(e.Text))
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

var tagLike = regexp.MustCompile(`(?i)<(\s*/?\s*slack_(?:message|link))`)

// neutralizeTags escapes the "<" of anything in the text that looks like an
// opening or closing slack_message or slack_link tag, so a message can't
// close its own tag and pass off what follows as a second message, as
// another link's content or as text outside the tags. The rest of the text is left exactly as Slack sent it.
func neutralizeTags(s string) string {
	return tagLike.ReplaceAllString(s, "&lt;$1")
}
