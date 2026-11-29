package slack

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
		check   bool
		drop    bool
	}{
		{
			fixture: "app_mention_root",
			want: chat.Inbound{
				EventID: "Ev0MENTION01", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				TS: "1764396000.000100", UserID: "U0ALICE",
				Text: "<@U0SIBOT> summarize this channel & list *open* questions", Mention: true,
			},
		},
		{
			// Same event_id as the original: deduping is left to the caller.
			fixture: "app_mention_root_retry",
			want: chat.Inbound{
				EventID: "Ev0MENTION01", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				TS: "1764396000.000100", UserID: "U0ALICE",
				Text: "<@U0SIBOT> summarize this channel & list *open* questions", Mention: true,
			},
		},
		{
			fixture: "app_mention_in_thread",
			want: chat.Inbound{
				EventID: "Ev0MENTION02", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				ThreadTS: "1764396000.000100", TS: "1764396300.000300", UserID: "U0BOB",
				Text: "<@U0SIBOT> and what about next week?", Mention: true,
			},
		},
		{fixture: "app_mention_edited", drop: true},
		{fixture: "app_mention_from_bot", drop: true},
		{
			fixture: "message_thread_reply",
			check:   true,
			want: chat.Inbound{
				EventID: "Ev0MESSAGE01", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				ThreadTS: "1764396000.000100", TS: "1764396400.000400", UserID: "U0ALICE",
				Text: "thanks, can you shorten it?",
			},
		},
		{
			fixture: "message_thread_broadcast",
			check:   true,
			want: chat.Inbound{
				EventID: "Ev0MESSAGE03", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				ThreadTS: "1764396000.000100", TS: "1764396700.000700", UserID: "U0BOB",
				Text: "posting this to the channel too",
			},
		},
		{
			// Thread membership is decided later, by knownThread.
			fixture: "message_unknown_thread",
			check:   true,
			want: chat.Inbound{
				EventID: "Ev0MESSAGE04", TeamID: "T0SANDBOX", ChannelID: "C0GENERAL",
				ThreadTS: "1764390000.000900", TS: "1764397000.001000", UserID: "U0ALICE",
				Text: "a reply in a thread the bot never joined",
			},
		},
		{fixture: "message_thread_reply_with_mention", drop: true},
		{fixture: "message_top_level", drop: true},
		{fixture: "message_from_self", drop: true},
		{fixture: "message_changed", drop: true},
		{fixture: "message_deleted", drop: true},
	}
	c := &Client{botUserID: testBotUserID}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			_, ev := loadEnvelope(t, tt.fixture)
			got, check, ok := c.toInbound(ev)
			if tt.drop {
				if ok {
					t.Fatalf("want dropped, got %+v", got)
				}
				return
			}
			if !ok {
				t.Fatal("dropped")
			}
			if got != tt.want {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
			if check != tt.check {
				t.Errorf("checkThread = %v, want %v", check, tt.check)
			}
		})
	}
}

func TestKnownThread(t *testing.T) {
	var asked []string
	c := &Client{
		threads: newThreadSet(),
		known: func(_ context.Context, ch, ts string) bool {
			asked = append(asked, ch+"/"+ts)
			return ts == "1.0"
		},
	}
	c.threads.add("C1", "2.0")
	ctx := context.Background()

	if !c.knownThread(ctx, "C1", "2.0") {
		t.Error("thread the bot posted in: not known")
	}
	for range 2 {
		if !c.knownThread(ctx, "C1", "1.0") {
			t.Error("thread known to KnownThread: not known")
		}
	}
	if c.knownThread(ctx, "C1", "3.0") {
		t.Error("unknown thread: known")
	}
	// The second lookup of 1.0 is answered from memory.
	if want := []string{"C1/1.0", "C1/3.0"}; len(asked) != len(want) || asked[0] != want[0] || asked[1] != want[1] {
		t.Errorf("KnownThread asked %v, want %v", asked, want)
	}
}
