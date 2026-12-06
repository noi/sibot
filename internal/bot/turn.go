package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/store"
)

// Texts the bot posts itself. The agent answers in the user's language; these
// are fixed, so they stay short.
const (
	footerThinking = "_Thinking…_"

	noticeNewSession = "New session: this thread's earlier session has ended. I've read the thread again, but not the work done in that session."
	noticeNoContext  = "Couldn't read the earlier messages in this thread, so I only saw the mention."

	msgStoppedQueued = "⚠️ sibot is shutting down, so the messages it hadn't started on yet won't be answered. Send them again once it's back."
	msgStopped       = "⚠️ sibot stopped before the answer was finished. Send your message again once it's back."
	msgStreamFailed  = "⚠️ Lost the connection to the agent before the answer was finished, so I stopped the turn. Send your message again."
	msgStartFailed   = "⚠️ Couldn't start a session with the agent. Try again in a while."
	msgSendFailed    = "⚠️ Couldn't send your message to the agent. Try again in a while."
	msgEmpty         = "⚠️ The agent finished without writing a reply."
	msgEnded         = "⚠️ This session has ended. Mention me to start a new one."
	msgGCPRevoked    = "⚠️ Google Cloud access was turned off, so this turn was stopped. Mention me again to carry on without it."
)

func warning(r agent.StopReason) string {
	switch r {
	case agent.RequiresAction:
		return "⚠️ The agent stopped to wait for an approval or a tool result that sibot can't provide, so there is no answer."
	case agent.BudgetReached:
		return "⚠️ The agent ran out of budget before finishing, so there is no answer."
	case agent.Refusal:
		return "⚠️ The agent declined to answer this."
	case agent.RetriesExhausted:
		return "⚠️ The agent gave up after repeated errors. Try again in a while."
	default:
		return fmt.Sprintf("⚠️ The turn ended without an answer (%s).", r)
	}
}

func (b *Bot) runTurn(ctx context.Context, key store.ThreadKey, msgs []chat.Inbound) {
	log := b.log.With("thread", key.String())
	ch, ok := b.settings.Load().channel(key.ChannelID)
	if !ok {
		return
	}

	th, err := b.store.GetThread(ctx, key)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.ErrorContext(ctx, "bot: look up thread", "err", err)
		return
	}
	active := err == nil && !th.Archived()
	var notes []string
	if !active && err == nil {
		notes = append(notes, noticeNewSession)
	}

	ref, err := b.chat.Post(ctx, key.ChannelID, key.RootTS, chat.Content{Footer: footerThinking})
	if err != nil {
		log.ErrorContext(ctx, "bot: post reply", "err", err)
		return
	}
	r := b.newReply(ctx, ref)
	finish := func(c chat.Content) {
		fctx, cancel := detached(ctx)
		defer cancel()
		if err := r.finish(fctx, c); err != nil {
			log.ErrorContext(fctx, "bot: final edit of reply", "err", err)
		}
	}

	links := b.readLinks(ctx, log, msgs)
	prompt := func(oldest string, fresh bool) string {
		tc, err := b.readThread(ctx, key, oldest, fresh, msgs)
		if err != nil {
			log.WarnContext(ctx, "bot: read thread", "err", err)
			if !slices.Contains(notes, noticeNoContext) {
				notes = append(notes, noticeNoContext)
			}
		}
		return b.formatMessages(ctx, tc, links, msgs)
	}
	// Access narrowed from here on stops this turn.
	started := time.Now()
	if b.gcp != nil {
		b.gcp.BeforeTurn(ctx)
	}
	var text string
	if active {
		text = prompt(th.SeenTS, false)
	} else {
		text = prompt("", true)
	}
	sid := th.SessionID
	if !active {
		if sid, err = b.startSession(ctx, key, ch, msgs[0].UserID); err != nil {
			log.ErrorContext(ctx, "bot: start session", "err", err)
			finish(chat.Content{Markdown: msgStartFailed})
			return
		}
	}
	log = log.With("session", sid)
	b.touch(ctx, log, key)
	if active {
		b.refreshRepos(ctx, log, sid)
	}
	// The session can change below, when the old one turns out to be gone.
	var current atomic.Value
	current.Store(sid)
	stopRefresh := b.keepReposFresh(ctx, log, func() agent.SessionID { return current.Load().(agent.SessionID) })
	defer stopRefresh()

	events, err := b.agent.RunTurn(ctx, sid, agent.UserMessage{Text: text})
	if err != nil && active && b.sessionGone(ctx, sid) {
		// Ended on the server (terminated, or archived outside sibot):
		// carry on in a new session rather than make the user mention again.
		log.InfoContext(ctx, "bot: session has ended, starting a new one", "err", err)
		if merr := b.store.MarkThreadArchived(ctx, key); merr != nil {
			log.ErrorContext(ctx, "bot: mark thread archived", "err", merr)
		}
		notes = append(notes, noticeNewSession)
		if sid, err = b.startSession(ctx, key, ch, msgs[0].UserID); err != nil {
			log.ErrorContext(ctx, "bot: start session", "err", err)
			finish(chat.Content{Markdown: msgStartFailed, Footer: footer(notes, nil)})
			return
		}
		log = log.With("session", sid)
		current.Store(sid)
		text = prompt("", true)
		events, err = b.agent.RunTurn(ctx, sid, agent.UserMessage{Text: text})
	}
	if err != nil {
		log.ErrorContext(ctx, "bot: run turn", "err", err)
		finish(chat.Content{Markdown: msgSendFailed, Footer: footer(notes, nil)})
		return
	}
	if err := b.store.MarkThreadSeen(ctx, key, msgs[len(msgs)-1].TS); err != nil {
		log.WarnContext(ctx, "bot: mark thread seen", "err", err)
	}

	res := b.stream(events, r, notes)
	stopRefresh()
	// An interrupt ends the turn like any other, so the store says why.
	revoked := res.ended != nil && b.gcp != nil && b.gcp.RevokedSince(ctx, started)
	switch {
	case res.ended != nil && res.ended.Reason.IsReply():
		body := res.text()
		switch {
		case revoked:
			body = strings.TrimSpace(body + "\n\n" + msgGCPRevoked)
		case strings.TrimSpace(body) == "":
			body = msgEmpty
		}
		finish(chat.Content{Markdown: body, Footer: footer(notes, &res.ended.Usage)})
	case res.ended != nil:
		log.WarnContext(ctx, "bot: turn ended without a reply", "reason", res.ended.Reason)
		body := warning(res.ended.Reason)
		if res.ended.Reason == agent.OtherReason && b.sessionGone(ctx, sid) {
			if err := b.store.MarkThreadArchived(ctx, key); err != nil {
				log.ErrorContext(ctx, "bot: mark thread archived", "err", err)
			}
			body = msgEnded
		} else if revoked {
			body = msgGCPRevoked
		}
		finish(chat.Content{Markdown: body, Footer: footer(notes, &res.ended.Usage)})
	case res.failed != nil:
		log.ErrorContext(ctx, "bot: event stream failed", "err", res.failed)
		b.interrupt(ctx, log, sid)
		finish(chat.Content{Markdown: msgStreamFailed, Footer: footer(notes, nil)})
	default:
		// The channel closed without an end: ctx is done, sibot is stopping.
		// Stop the turn too; its answer would have nowhere to go.
		log.InfoContext(ctx, "bot: stopping a turn in progress")
		b.interrupt(ctx, log, sid)
		finish(chat.Content{Markdown: msgStopped, Footer: footer(notes, nil)})
		return
	}
	if err := b.store.FinishTurn(ctx, key); err != nil {
		log.WarnContext(ctx, "bot: record finished turn", "err", err)
	}
}

func (b *Bot) touch(ctx context.Context, log *slog.Logger, key store.ThreadKey) {
	if err := b.store.TouchThread(ctx, key); err != nil {
		log.WarnContext(ctx, "bot: touch thread", "err", err)
	}
}

func (b *Bot) interrupt(ctx context.Context, log *slog.Logger, id agent.SessionID) {
	ctx, cancel := detached(ctx)
	defer cancel()
	if err := b.agent.Interrupt(ctx, id); err != nil {
		log.WarnContext(ctx, "bot: interrupt session", "err", err)
	}
}

func (b *Bot) startSession(ctx context.Context, key store.ThreadKey, ch Channel, startedBy string) (agent.SessionID, error) {
	meta := map[string]string{
		"slack_team":      key.TeamID,
		"slack_channel":   key.ChannelID,
		"slack_thread_ts": key.RootTS,
	}
	title := "Slack thread " + key.ChannelID + " " + key.RootTS
	var repos []agent.RepoResource
	if b.repos != nil {
		var err error
		// Without its repositories the session would answer from the wrong
		// premises, so no session rather than one without them.
		if repos, err = b.repos.SessionResources(ctx); err != nil {
			return "", fmt.Errorf("repository tokens: %w", err)
		}
	}
	s, err := b.agent.CreateSession(ctx, agent.CreateSessionInput{
		Agent:              ch.Session.Agent,
		EnvironmentID:      ch.Session.EnvironmentID,
		MemoryStoreID:      ch.Session.MemoryStoreID,
		MemoryAccess:       ch.Session.MemoryAccess,
		MemoryInstructions: ch.Session.MemoryInstructions,
		Repositories:       repos,
		VaultIDs:           ch.Session.VaultIDs,
		Metadata:           meta,
		Title:              title,
	})
	if err != nil {
		return "", err
	}
	_, err = b.store.CreateThread(ctx, key, s.ID, startedBy)
	if err == nil {
		return s.ID, nil
	}
	// Ours is unused either way: archive it rather than leak it.
	if aerr := b.agent.ArchiveSession(ctx, s.ID); aerr != nil {
		b.log.WarnContext(ctx, "bot: archive unused session", "session", s.ID, "err", aerr)
	}
	if !errors.Is(err, store.ErrThreadActive) {
		return "", err
	}
	// Another sibot process on the same database attached a session first.
	th, err := b.store.GetThread(ctx, key)
	if err != nil {
		return "", err
	}
	return th.SessionID, nil
}

// sessionGone reports whether the session can take no more turns.
func (b *Bot) sessionGone(ctx context.Context, id agent.SessionID) bool {
	s, err := b.agent.GetSession(ctx, id)
	if errors.Is(err, agent.ErrNotFound) {
		return true
	}
	if err != nil {
		b.log.WarnContext(ctx, "bot: get session", "session", id, "err", err)
		return false
	}
	return s.Status == agent.StatusTerminated || s.Status == agent.StatusArchived
}

type result struct {
	done   []string // finished messages, in order
	cur    string   // the message being streamed, if any
	curID  string
	ended  *agent.TurnEnded
	failed error
}

func (r *result) text() string {
	parts := r.done
	if r.cur != "" {
		parts = append(parts[:len(parts):len(parts)], r.cur)
	}
	return strings.Join(parts, "\n\n")
}

// stream reads the turn's events, editing the reply as text arrives, until
// the channel closes.
func (b *Bot) stream(events <-chan agent.Event, r *reply, notes []string) *result {
	res := &result{}
	status := footerThinking
	show := func() {
		r.set(chat.Content{Markdown: res.text(), Footer: footer(append([]string{status}, notes...), nil)})
	}
	for ev := range events {
		switch e := ev.(type) {
		case agent.TextDelta:
			if e.MessageID != res.curID {
				res.curID, res.cur = e.MessageID, ""
			}
			res.cur += e.Text
			show()
		case agent.MessageDone:
			// Authoritative: replaces whatever its deltas added up to.
			if e.MessageID == res.curID {
				res.curID, res.cur = "", ""
			}
			if e.Text != "" {
				res.done = append(res.done, e.Text)
			}
			show()
		case agent.ToolUse:
			status = "_Using `" + strings.ReplaceAll(e.Name, "`", "") + "`…_"
			show()
		case agent.ToolResult:
			status = footerThinking
			show()
		case agent.TurnEnded:
			res.ended = &e
		case agent.StreamFailed:
			res.failed = e.Err
		case agent.Unknown:
			b.log.Debug("bot: unknown agent event", "type", e.Type)
		}
	}
	return res
}

func footer(notes []string, usage *agent.Usage) string {
	parts := append([]string(nil), notes...)
	if usage != nil && (usage.InputTokens > 0 || usage.OutputTokens > 0) {
		parts = append(parts, fmt.Sprintf("%d in · %d out tokens", usage.InputTokens, usage.OutputTokens))
	}
	return strings.Join(parts, " · ")
}

// repoTokenRefresh is how often a running turn's repository tokens are
// renewed. GitHub's installation tokens last an hour.
const repoTokenRefresh = 45 * time.Minute

// refreshRepos renews the session's repository tokens before a turn. A
// failure is logged: the tokens may well still be valid.
func (b *Bot) refreshRepos(ctx context.Context, log *slog.Logger, sid agent.SessionID) {
	if b.repos == nil {
		return
	}
	if err := b.repos.Refresh(ctx, sid); err != nil {
		log.WarnContext(ctx, "bot: renew repository tokens", "err", err)
	}
}

// keepReposFresh renews the tokens during a turn long enough for them to
// expire. The returned func stops it.
func (b *Bot) keepReposFresh(ctx context.Context, log *slog.Logger, sid func() agent.SessionID) func() {
	if b.repos == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var once sync.Once
	go func() {
		defer close(done)
		t := time.NewTicker(b.repoRefresh)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				b.refreshRepos(ctx, log, sid())
			}
		}
	}()
	// Called twice: after the stream ends, and deferred for early returns.
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}
