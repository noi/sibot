package slack

import (
	"reflect"
	"testing"

	"github.com/noi/sibot/internal/client/chat"
)

func TestParseLinks(t *testing.T) {
	const host = "sandbox.slack.com"
	tests := []struct {
		name, text string
		want       []chat.Link
	}{
		{
			name: "message",
			text: "<@U0SIBOT> see <https://sandbox.slack.com/archives/C0DEPLOY/p1764396000000100>",
			want: []chat.Link{{URL: "https://sandbox.slack.com/archives/C0DEPLOY/p1764396000000100", ChannelID: "C0DEPLOY", TS: "1764396000.000100"}},
		},
		{
			name: "with a label",
			text: "<https://sandbox.slack.com/archives/C0DEPLOY/p1764396000000100|this>",
			want: []chat.Link{{URL: "https://sandbox.slack.com/archives/C0DEPLOY/p1764396000000100", ChannelID: "C0DEPLOY", TS: "1764396000.000100"}},
		},
		{
			// Slack escapes the & in the text.
			name: "reply in a thread",
			text: "<https://sandbox.slack.com/archives/C0DEPLOY/p1764396200000300?thread_ts=1764396000.000100&amp;cid=C0DEPLOY>",
			want: []chat.Link{{
				URL:       "https://sandbox.slack.com/archives/C0DEPLOY/p1764396200000300?thread_ts=1764396000.000100&cid=C0DEPLOY",
				ChannelID: "C0DEPLOY", TS: "1764396200.000300", ThreadTS: "1764396000.000100",
			}},
		},
		{
			name: "host in another case, private channel",
			text: "<https://Sandbox.Slack.com/archives/G0SECRET/p1764396000000100>",
			want: []chat.Link{{URL: "https://Sandbox.Slack.com/archives/G0SECRET/p1764396000000100", ChannelID: "G0SECRET", TS: "1764396000.000100"}},
		},
		{
			name: "malformed thread_ts is ignored",
			text: "<https://sandbox.slack.com/archives/C0DEPLOY/p1764396000000100?thread_ts=x>",
			want: []chat.Link{{URL: "https://sandbox.slack.com/archives/C0DEPLOY/p1764396000000100?thread_ts=x", ChannelID: "C0DEPLOY", TS: "1764396000.000100"}},
		},
		{
			name: "other workspace",
			text: "<https://elsewhere.slack.com/archives/C0DEPLOY/p1764396000000100>",
			want: []chat.Link{{URL: "https://elsewhere.slack.com/archives/C0DEPLOY/p1764396000000100", Problem: chat.LinkOtherWorkspace}},
		},
		{
			name: "DM",
			text: "<https://sandbox.slack.com/archives/D0ALICE/p1764396000000100>",
			want: []chat.Link{{URL: "https://sandbox.slack.com/archives/D0ALICE/p1764396000000100", ChannelID: "D0ALICE", TS: "1764396000.000100", Problem: chat.LinkDM}},
		},
		{
			name: "channel",
			text: "<https://sandbox.slack.com/archives/C0DEPLOY>",
			want: []chat.Link{{URL: "https://sandbox.slack.com/archives/C0DEPLOY", Problem: chat.LinkNotMessage}},
		},
		{
			name: "not a timestamp",
			text: "<https://sandbox.slack.com/archives/C0DEPLOY/p12>",
			want: []chat.Link{{URL: "https://sandbox.slack.com/archives/C0DEPLOY/p12", Problem: chat.LinkNotMessage}},
		},
		{
			name: "other URLs",
			text: "<https://api.slack.com/methods/chat.postMessage> <https://example.com/archives/C1/p1764396000000100> <#C0DEPLOY|deploy> " +
				"https://sandbox.slack.com/archives/C0DEPLOY/p1764396000000100 (not wrapped, so not a link Slack made)",
		},
		{
			name: "several, duplicates kept",
			text: "<https://sandbox.slack.com/archives/C1/p1764396000000100> and <https://sandbox.slack.com/archives/C1/p1764396000000100|again>",
			want: []chat.Link{
				{URL: "https://sandbox.slack.com/archives/C1/p1764396000000100", ChannelID: "C1", TS: "1764396000.000100"},
				{URL: "https://sandbox.slack.com/archives/C1/p1764396000000100", ChannelID: "C1", TS: "1764396000.000100"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseLinks(tt.text, host); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
	// Before auth.test has said which workspace is the bot's, every link
	// counts as another workspace's.
	got := parseLinks("<https://sandbox.slack.com/archives/C1/p1764396000000100>", "")
	if len(got) != 1 || got[0].Problem != chat.LinkOtherWorkspace {
		t.Errorf("without a host: %+v", got)
	}
}
