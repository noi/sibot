package slack

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"github.com/noi/sibot/internal/client/chat"
)

const testBotUserID = "U0SIBOT"

// loadEnvelope parses a fixture the way socketmode.Client does before it
// emits an EventTypeEventsAPI event.
func loadEnvelope(t *testing.T, name string) (socketmode.Request, slackevents.EventsAPIEvent) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var req socketmode.Request
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatal(err)
	}
	ev, err := slackevents.ParseEvent(req.Payload, slackevents.OptionNoVerifyToken())
	if err != nil {
		t.Fatal(err)
	}
	return req, ev
}

func TestToInbound(t *testing.T) {
	tests := []struct {
		fixture string
		want    chat.Inbound
		drop    bool
	}{
		{
			fixture: "app_mention_root",
			want: chat.Inbound{
				EventID: "Ev0MENTION01", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				TS: "1764396000.000100", UserID: "U0ALICE",
				Text: "<@U0SIBOT> summarize this channel & list *open* questions",
			},
		},
		{
			// Same event_id as the original: deduping is left to the caller.
			fixture: "app_mention_root_retry",
			want: chat.Inbound{
				EventID: "Ev0MENTION01", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				TS: "1764396000.000100", UserID: "U0ALICE",
				Text: "<@U0SIBOT> summarize this channel & list *open* questions",
			},
		},
		{
			fixture: "app_mention_in_thread",
			want: chat.Inbound{
				EventID: "Ev0MENTION02", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				ThreadTS: "1764396000.000100", TS: "1764396300.000300", UserID: "U0BOB",
				Text: "<@U0SIBOT> and what about next week?",
			},
		},
		{
			fixture: "app_mention_with_link",
			want: chat.Inbound{
				EventID: "Ev0MENTION03", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				TS: "1764396400.000400", UserID: "U0ALICE",
				Text: "<@U0SIBOT> what was decided in <https://sandbox.slack.com/archives/C0DEPLOY/p1764390000000100?thread_ts=1764390000.000100&amp;cid=C0DEPLOY|this thread>?",
				Links: []chat.Link{{
					URL:       "https://sandbox.slack.com/archives/C0DEPLOY/p1764390000000100?thread_ts=1764390000.000100&cid=C0DEPLOY",
					ChannelID: "C0DEPLOY", TS: "1764390000.000100", ThreadTS: "1764390000.000100",
				}},
			},
		},
		{
			fixture: "message_im_root",
			want: chat.Inbound{
				EventID: "Ev0IM01", TeamID: "T0SANDBOX", ChannelID: "D0ALICE",
				TS: "1764398000.000100", UserID: "U0ALICE", Text: "can you draft the release notes?", IsDM: true,
			},
		},
		{
			fixture: "message_im_thread_reply",
			want: chat.Inbound{
				EventID: "Ev0IM02", TeamID: "T0SANDBOX", ChannelID: "D0ALICE",
				ThreadTS: "1764398000.000100", TS: "1764398100.000300", UserID: "U0ALICE", Text: "shorter, please", IsDM: true,
			},
		},
		{
			fixture: "message_im_with_link",
			want: chat.Inbound{
				EventID: "Ev0IM03", TeamID: "T0SANDBOX", ChannelID: "D0ALICE",
				TS: "1764398200.000400", UserID: "U0ALICE", IsDM: true,
				Text: "what happened in <https://sandbox.slack.com/archives/C0DEPLOY/p1764390000000100>?",
				Links: []chat.Link{{
					URL:       "https://sandbox.slack.com/archives/C0DEPLOY/p1764390000000100",
					ChannelID: "C0DEPLOY", TS: "1764390000.000100",
				}},
			},
		},
		{
			fixture: "message_im_file_share",
			want: chat.Inbound{
				EventID: "Ev0IM04", TeamID: "T0SANDBOX", ChannelID: "D0ALICE",
				TS: "1764398300.000500", UserID: "U0ALICE", Text: "what does this error mean?", IsDM: true,
			},
		},
		{fixture: "message_im_from_self", drop: true},
		{fixture: "message_im_changed", drop: true},
		{fixture: "message_im_deleted", drop: true},
		// Group DMs are out of scope; an app_mention in a DM would be the
		// twin of a message.im (Slack says it doesn't send one).
		{fixture: "message_mpim", drop: true},
		{fixture: "app_mention_in_dm", drop: true},
		{fixture: "app_mention_edited", drop: true},
		{fixture: "app_mention_from_bot", drop: true},
		// An app set up with the old instructions is still subscribed to
		// message.channels; only a mention reaches the handler, also in a
		// thread the bot answered in.
		{fixture: "message_thread_reply", drop: true},
		{fixture: "message_thread_broadcast", drop: true},
		{fixture: "message_unknown_thread", drop: true},
		// Its app_mention twin (app_mention_in_thread) is the one that counts.
		{fixture: "message_thread_reply_with_mention", drop: true},
		{fixture: "message_top_level", drop: true},
		{fixture: "message_from_self", drop: true},
		{fixture: "message_changed", drop: true},
		{fixture: "message_deleted", drop: true},
	}
	c := &Client{botUserID: testBotUserID, host: "sandbox.slack.com"}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			_, ev := loadEnvelope(t, tt.fixture)
			got, ok := c.toInbound(ev)
			if tt.drop {
				if ok {
					t.Fatalf("want dropped, got %+v", got)
				}
				return
			}
			if !ok {
				t.Fatal("dropped")
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}
