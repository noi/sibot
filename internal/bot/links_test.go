package bot

import (
	"fmt"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/client/chat"
)

const (
	linkedChannel = "C2"
	linkedRoot    = "1690000000.000100"
)

func link(ts, threadTS string) chat.Link {
	url := "https://sandbox.slack.com/archives/" + linkedChannel + "/p" + strings.ReplaceAll(ts, ".", "")
	if threadTS != "" {
		url += "?thread_ts=" + threadTS + "&cid=" + linkedChannel
	}
	return chat.Link{URL: url, ChannelID: linkedChannel, TS: ts, ThreadTS: threadTS}
}

// withLinkedThread sets up C2, which the bot and U1 are in, with a thread of
// a root and two replies, and a message without replies.
func withLinkedThread(h *harness) {
	h.chat.SetUser(chat.User{ID: "U2", Name: "bob", DisplayName: "Bob"})
	h.chat.SetConversation(chat.Conversation{ID: linkedChannel, TeamID: team, IsMember: true}, "U1", "U2")
	h.chat.AddReply(linkedChannel, linkedRoot, chat.Message{TS: linkedRoot, UserID: "U2", Text: "should we roll back?"})
	h.chat.AddReply(linkedChannel, linkedRoot, chat.Message{TS: "1690000000.000200", UserID: "U1", Text: "yes, at 5pm"})
	h.chat.AddReply(linkedChannel, linkedRoot, chat.Message{TS: "1690000000.000300", UserID: "U2", Text: "done"})
	h.chat.AddReply(linkedChannel, "1690000100.000100", chat.Message{TS: "1690000100.000100", UserID: "U2", Text: "lunch?"})
}

func (h *harness) mentionWithLinks(links ...chat.Link) string {
	h.t.Helper()
	h.deliver(chat.Inbound{TS: rootTS, Text: "<@UBOT> what happened here?", Links: links})
	h.idle()
	turns := h.ag.Turns()
	if len(turns) == 0 {
		h.t.Fatal("no turn")
	}
	return turns[len(turns)-1].Message.Text
}

func TestLinkToThreadReply(t *testing.T) {
	h := newHarness(t)
	withLinkedThread(h)
	h.start()
	got := h.mentionWithLinks(link("1690000000.000200", linkedRoot))

	l := link("1690000000.000200", linkedRoot)
	wantOpen := `<slack_link url="` + attr(l.URL) + `" channel_id="C2" ts="` + linkedRoot + `" thread="true">` + "\n"
	if !strings.HasPrefix(got, wantOpen) {
		t.Fatalf("message sent = %q, want it to start with %q", got, wantOpen)
	}
	if n := strings.Count(got, `linked="true"`); n != 3 {
		t.Errorf("%d linked messages, want the whole thread: %q", n, got)
	}
	if i, j, k := strings.Index(got, "roll back"), strings.Index(got, "at 5pm"), strings.Index(got, "</slack_link>"); i < 0 || i > j || j > k {
		t.Errorf("thread not in order inside the tag: %q", got)
	}
	if !strings.Contains(got, `<slack_message user_id="U2" user_name="Bob" ts="`+linkedRoot+`" linked="true">`) {
		t.Errorf("linked root = %q", got)
	}
	mention := got[strings.Index(got, "</slack_link>"):]
	if !strings.Contains(mention, "what happened here?") || strings.Contains(mention, "linked=") {
		t.Errorf("the mention doesn't come last on its own: %q", got)
	}
	if q := h.chat.MessageQueries(); len(q) != 0 {
		t.Errorf("GetMessage calls = %v, want none for a link with thread_ts", q)
	}
}

func TestLinkToRootReadsThread(t *testing.T) {
	h := newHarness(t)
	withLinkedThread(h)
	h.start()
	got := h.mentionWithLinks(link(linkedRoot, ""))
	if !strings.Contains(got, `thread="true"`) || strings.Count(got, `linked="true"`) != 3 {
		t.Errorf("message sent = %q", got)
	}
}

func TestLinkToSingleMessage(t *testing.T) {
	h := newHarness(t)
	withLinkedThread(h)
	h.start()
	got := h.mentionWithLinks(link("1690000100.000100", ""))
	if !strings.Contains(got, `ts="1690000100.000100">`) || strings.Contains(got, `thread="true"`) ||
		strings.Count(got, `linked="true"`) != 1 || !strings.Contains(got, "lunch?") {
		t.Errorf("message sent = %q", got)
	}
	for _, q := range h.chat.ReplyQueries() {
		if q.ChannelID == linkedChannel {
			t.Errorf("read the linked channel's thread: %+v", q)
		}
	}
}

// Each check that fails leaves the link out with a note saying why, and
// nothing of the linked channel in the message.
func TestLinkChecks(t *testing.T) {
	other := chat.Link{URL: "https://elsewhere.slack.com/archives/C9/p1690000000000100", Problem: chat.LinkOtherWorkspace}
	dm := chat.Link{URL: "https://sandbox.slack.com/archives/D1/p1690000000000100", ChannelID: "D1", TS: linkedRoot, Problem: chat.LinkDM}
	channelOnly := chat.Link{URL: "https://sandbox.slack.com/archives/C2", Problem: chat.LinkNotMessage}
	tests := []struct {
		name string
		conv *chat.Conversation // nil: a channel the bot can't see
		// members of the channel; U1 posts the link.
		members []string
		link    chat.Link
		note    string
		// checked is true when the link gets as far as the membership check.
		checked bool
	}{
		{name: "other workspace by URL", link: other, note: noteOtherWorkspace},
		{name: "DM by ID", link: dm, note: noteDM},
		{name: "not a message", link: channelOnly, note: noteNotMessage},
		{name: "channel the bot can't see", link: link(linkedRoot, ""), note: noteNoAccess},
		{
			name: "poster not a member", conv: &chat.Conversation{ID: linkedChannel, TeamID: team, IsMember: true},
			members: []string{"U2"}, link: link(linkedRoot, ""), note: noteNoAccess, checked: true,
		},
		{
			// Says nothing about the bot's membership to someone who isn't in the channel.
			name: "neither is a member", conv: &chat.Conversation{ID: linkedChannel, TeamID: team},
			members: []string{"U2"}, link: link(linkedRoot, ""), note: noteNoAccess, checked: true,
		},
		{
			name: "bot not a member", conv: &chat.Conversation{ID: linkedChannel, TeamID: team},
			members: []string{"U1"}, link: link(linkedRoot, ""), note: noteBotNotMember, checked: true,
		},
		{
			name: "group DM", conv: &chat.Conversation{ID: linkedChannel, IsDM: true, IsMember: true},
			members: []string{"U1"}, link: link(linkedRoot, ""), note: noteDM, checked: true,
		},
		{
			name: "channel of another team", conv: &chat.Conversation{ID: linkedChannel, TeamID: "T9", IsMember: true},
			members: []string{"U1"}, link: link(linkedRoot, ""), note: noteOtherWorkspace, checked: true,
		},
		{
			name: "message not found", conv: &chat.Conversation{ID: linkedChannel, TeamID: team, IsMember: true},
			members: []string{"U1"}, link: link("1690000999.000100", ""), note: noteNotFound, checked: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.chat.AddReply(linkedChannel, linkedRoot, chat.Message{TS: linkedRoot, UserID: "U2", Text: "secret plans"})
			if tt.conv != nil {
				h.chat.SetConversation(*tt.conv, tt.members...)
			}
			h.start()
			got := h.mentionWithLinks(tt.link)

			want := fmt.Sprintf("[sibot: the link %s in the mention wasn't read: %s.]", attr(tt.link.URL), tt.note)
			if !strings.Contains(got, want) {
				t.Errorf("message sent = %q, want the note %q", got, want)
			}
			if strings.Contains(got, "secret plans") || strings.Contains(got, "<slack_link") {
				t.Errorf("linked content leaked: %q", got)
			}
			if checked := len(h.chat.MemberQueries()) > 0; checked != tt.checked {
				t.Errorf("membership checked = %v, want %v", checked, tt.checked)
			}
			if tt.note != noteNotFound && len(h.chat.MessageQueries()) > 0 {
				t.Errorf("read the message although a check failed: %v", h.chat.MessageQueries())
			}
			for _, q := range h.chat.ReplyQueries() {
				if q.ChannelID == linkedChannel {
					t.Errorf("read the linked thread although a check failed: %+v", q)
				}
			}
			if strings.Count(got, "what happened here?") != 1 {
				t.Errorf("the mention didn't go along: %q", got)
			}
		})
	}
}

func TestLinksCappedAndDeduped(t *testing.T) {
	h := newHarness(t)
	h.chat.SetConversation(chat.Conversation{ID: linkedChannel, TeamID: team, IsMember: true}, "U1")
	var links []chat.Link
	for i := range maxLinks + 2 {
		ts := fmt.Sprintf("169000%04d.000100", i)
		h.chat.AddReply(linkedChannel, ts, chat.Message{TS: ts, UserID: "U1", Text: fmt.Sprintf("message %d", i)})
		links = append(links, link(ts, ""))
	}
	// The same message again, once as written and once with thread_ts.
	links = append([]chat.Link{links[0], link(links[0].TS, links[0].TS)}, links...)
	h.start()
	got := h.mentionWithLinks(links...)

	if n := strings.Count(got, "<slack_link "); n != maxLinks {
		t.Errorf("%d links read, want %d: %q", n, maxLinks, got)
	}
	if n := strings.Count(got, "message 0\n"); n != 1 {
		t.Errorf("the repeated link was read %d times", n)
	}
	if n := strings.Count(got, noteTooMany); n != 2 {
		t.Errorf("%d links noted as over the limit, want 2: %q", n, got)
	}
	if n := len(h.chat.MessageQueries()); n != maxLinks {
		t.Errorf("%d messages fetched, want %d", n, maxLinks)
	}
}

func TestLinkedThreadTrimmed(t *testing.T) {
	h := newHarness(t)
	h.chat.SetConversation(chat.Conversation{ID: linkedChannel, TeamID: team, IsMember: true}, "U1")
	h.chat.AddReply(linkedChannel, linkedRoot, chat.Message{TS: linkedRoot, UserID: "U1", Text: "root question"})
	for i := range maxLinkMessages + 10 {
		h.chat.AddReply(linkedChannel, linkedRoot, chat.Message{TS: fmt.Sprintf("1690000001.%06d", i), UserID: "U1", Text: fmt.Sprintf("reply %d", i)})
	}
	h.start()
	got := h.mentionWithLinks(link(linkedRoot, ""))

	if n := strings.Count(got, `linked="true"`); n != maxLinkMessages {
		t.Errorf("%d linked messages, want %d", n, maxLinkMessages)
	}
	if !strings.Contains(got, `omitted="11"`) || !strings.Contains(got, "root question") ||
		strings.Contains(got, "reply 10\n") || !strings.Contains(got, "reply 11\n") || !strings.Contains(got, fmt.Sprintf("reply %d\n", maxLinkMessages+9)) {
		t.Errorf("message sent = %q", got)
	}
}

func TestTrimLinkedThreadChars(t *testing.T) {
	long := strings.Repeat("x", maxLinkChars)
	kept, omitted := trimLinkedThread([]chat.Message{{Text: long}, {Text: "old"}, {Text: strings.Repeat("y", maxLinkChars/2)}, {Text: "new"}})
	if len(kept) != 2 || omitted != 2 || kept[1].Text != "new" {
		t.Fatalf("kept %d, omitted %d", len(kept), omitted)
	}
	if n := len([]rune(kept[0].Text)); n != maxLinkChars/2 || !strings.HasSuffix(kept[0].Text, "…") {
		t.Errorf("root cut to %d characters: %q…", n, kept[0].Text[:10])
	}

	single := truncate(chat.Message{Text: long + "z"}, maxLinkChars)
	if n := len([]rune(single.Text)); n != maxLinkChars {
		t.Errorf("single message cut to %d characters, want %d", n, maxLinkChars)
	}
}
