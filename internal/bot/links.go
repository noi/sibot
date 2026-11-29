package bot

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/noi/sibot/internal/client/chat"
)

// Bounds on what the message links in a turn's mentions bring along. A
// linked thread keeps its root and its newest replies: the question and
// where the discussion ended up.
const (
	maxLinks        = 3
	maxLinkMessages = 30
	maxLinkChars    = 8000
	// One budget for all of a turn's links, which take up to four calls
	// each.
	readLinksTimeout = 30 * time.Second
)

// Why a link wasn't read, as the agent is told. noteNoAccess covers every
// case where the person who posted the link might not be in the channel,
// so it says nothing about a channel they can't see.
const (
	noteOtherWorkspace = "it is a link to another workspace"
	noteDM             = "sibot doesn't read direct messages or group DMs"
	noteNotMessage     = "it isn't a link to a message"
	noteNoAccess       = "sibot only reads channels that both the person who posted the link and sibot are members of"
	noteBotNotMember   = "sibot isn't a member of that channel; someone in it can invite it"
	noteNotFound       = "the message wasn't found; it may have been deleted"
	noteReadFailed     = "reading it failed"
	noteTooMany        = "only the first 3 links are read"
)

// linked is one link in the mentions: what it points to and, when it was
// read, the messages there; otherwise why not.
type linked struct {
	link chat.Link
	// thread is true when msgs are a thread, root first.
	thread  bool
	msgs    []chat.Message
	omitted int
	note    string
}

// readLinks reads the links in msgs, each the first time it appears, as the
// user who posted it.
func (b *Bot) readLinks(ctx context.Context, log *slog.Logger, msgs []chat.Inbound) []linked {
	ctx, cancel := context.WithTimeout(ctx, readLinksTimeout)
	defer cancel()
	var out []linked
	seen := map[string]bool{}
	read := 0
	for _, m := range msgs {
		for _, l := range m.Links {
			k := l.URL
			if l.Problem == chat.LinkOK {
				k = l.ChannelID + "/" + cmp.Or(l.ThreadTS, l.TS)
			}
			if seen[k] {
				continue
			}
			seen[k] = true
			if read == maxLinks {
				out = append(out, linked{link: l, note: noteTooMany})
				continue
			}
			read++
			out = append(out, b.readLink(ctx, log, m, l))
		}
	}
	return out
}

func (b *Bot) readLink(ctx context.Context, log *slog.Logger, m chat.Inbound, l chat.Link) linked {
	res := linked{link: l}
	log = log.With("link_channel", l.ChannelID, "link_ts", l.TS)
	switch l.Problem {
	case chat.LinkOK:
	case chat.LinkOtherWorkspace:
		res.note = noteOtherWorkspace
		return res
	case chat.LinkDM:
		res.note = noteDM
		return res
	default:
		res.note = noteNotMessage
		return res
	}

	conv, err := b.chat.GetConversation(ctx, l.ChannelID)
	if err != nil {
		log.InfoContext(ctx, "bot: link not read, can't see the channel", "err", err)
		res.note = noteNoAccess
		return res
	}
	member, err := b.chat.HasMember(ctx, l.ChannelID, m.UserID)
	if err != nil || !member {
		log.InfoContext(ctx, "bot: link not read, poster not known to be a member", "err", err)
		res.note = noteNoAccess
		return res
	}
	// The poster is in the channel from here on, so the notes may say
	// what kind of channel it is.
	switch {
	case conv.IsDM:
		res.note = noteDM
		return res
	case conv.TeamID != "" && conv.TeamID != m.TeamID:
		res.note = noteOtherWorkspace
		return res
	case !conv.IsMember:
		res.note = noteBotNotMember
		return res
	}

	root := l.ThreadTS
	if root == "" {
		msg, err := b.chat.GetMessage(ctx, l.ChannelID, l.TS)
		if err != nil {
			return failedRead(ctx, log, res, err)
		}
		if msg.ReplyCount == 0 {
			res.msgs = []chat.Message{truncate(msg, maxLinkChars)}
			return res
		}
		root = l.TS
	}
	got, err := b.chat.ListReplies(ctx, l.ChannelID, root, "", "")
	if err != nil {
		return failedRead(ctx, log, res, err)
	}
	if len(got) == 0 {
		res.note = noteNotFound
		return res
	}
	res.thread = true
	res.msgs, res.omitted = trimLinkedThread(got)
	return res
}

func failedRead(ctx context.Context, log *slog.Logger, res linked, err error) linked {
	if errors.Is(err, chat.ErrNotFound) {
		res.note = noteNotFound
		return res
	}
	log.WarnContext(ctx, "bot: read linked message", "err", err)
	res.note = noteReadFailed
	return res
}

// trimLinkedThread keeps the root, cut to half the character budget, and as
// many of the newest replies as fit in the rest. omitted counts the replies
// left out in between.
func trimLinkedThread(msgs []chat.Message) (kept []chat.Message, omitted int) {
	root := truncate(msgs[0], maxLinkChars/2)
	rest, omitted := trimNewest(msgs[1:], maxLinkMessages-1, maxLinkChars-utf8.RuneCountInString(root.Text))
	return append([]chat.Message{root}, rest...), omitted
}

func truncate(m chat.Message, chars int) chat.Message {
	if utf8.RuneCountInString(m.Text) <= chars {
		return m
	}
	m.Text = string([]rune(m.Text)[:chars-1]) + "…"
	return m
}
