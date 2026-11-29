package slack

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/client/chat"
)

func TestGetConversation(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		want       chat.Conversation
	}{
		{
			name: "channel",
			body: `{"ok":true,"channel":{"id":"C0DEPLOY","is_channel":true,"is_member":true,"context_team_id":"T0SANDBOX"}}`,
			want: chat.Conversation{ID: "C0DEPLOY", TeamID: "T0SANDBOX", IsMember: true},
		},
		{
			name: "bot not in it",
			body: `{"ok":true,"channel":{"id":"C0DEPLOY","is_channel":true,"is_member":false,"context_team_id":"T0SANDBOX"}}`,
			want: chat.Conversation{ID: "C0DEPLOY", TeamID: "T0SANDBOX"},
		},
		{
			name: "group DM",
			body: `{"ok":true,"channel":{"id":"G0MPIM","is_mpim":true,"is_member":true}}`,
			want: chat.Conversation{ID: "G0MPIM", IsDM: true, IsMember: true},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newStubSlack(t, map[string]string{"conversations.info": tt.body})
			got, err := s.client(t, Config{}).GetConversation(context.Background(), "C0DEPLOY")
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if ch := s.only(t, "/api/conversations.info").form.Get("channel"); ch != "C0DEPLOY" {
				t.Errorf("channel = %q", ch)
			}
		})
	}

	s := newStubSlack(t, map[string]string{"conversations.info": `{"ok":false,"error":"channel_not_found"}`})
	if _, err := s.client(t, Config{}).GetConversation(context.Background(), "G0SECRET"); err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Errorf("err = %v", err)
	}
}

func TestHasMember(t *testing.T) {
	s := newStubSlack(t, nil)
	s.pages = map[string]map[string]string{"conversations.members": {
		"":   `{"ok":true,"members":["U0ALICE","U0BOB"],"response_metadata":{"next_cursor":"p2"}}`,
		"p2": `{"ok":true,"members":["U0CAROL"],"response_metadata":{"next_cursor":"p3"}}`,
		"p3": `{"ok":true,"members":["U0DAVE"],"response_metadata":{"next_cursor":""}}`,
	}}
	c := s.client(t, Config{})
	calls := func() int {
		n := 0
		for _, r := range s.requests() {
			if r.path == "/api/conversations.members" {
				n++
			}
		}
		return n
	}

	ok, err := c.HasMember(context.Background(), "C0DEPLOY", "U0CAROL")
	if err != nil || !ok {
		t.Fatalf("U0CAROL: %v, %v", ok, err)
	}
	if n := calls(); n != 2 {
		t.Errorf("%d calls, want it to stop at the page with the user", n)
	}
	reqs := s.requests()
	if f := reqs[0].form; f.Get("channel") != "C0DEPLOY" || f.Get("limit") != "1000" {
		t.Errorf("first request = %v", f)
	}

	ok, err = c.HasMember(context.Background(), "C0DEPLOY", "U0EVE")
	if err != nil || ok {
		t.Errorf("U0EVE: %v, %v", ok, err)
	}
	if n := calls(); n != 5 {
		t.Errorf("%d calls in all, want every page read for a non-member", n)
	}
}

func TestHasMemberBounded(t *testing.T) {
	s := newStubSlack(t, map[string]string{"conversations.members": `{"ok":true,"members":["U0BOB"],"response_metadata":{"next_cursor":"again"}}`})
	ok, err := s.client(t, Config{}).HasMember(context.Background(), "C0HUGE", "U0ALICE")
	if err == nil || ok {
		t.Errorf("got %v, %v; want an error past the page limit", ok, err)
	}
	if n := len(s.requests()); n != membersMaxPages {
		t.Errorf("%d calls, want %d", n, membersMaxPages)
	}
}

func TestHasMemberError(t *testing.T) {
	s := newStubSlack(t, map[string]string{"conversations.members": `{"ok":false,"error":"missing_scope","needed":"groups:read"}`})
	if _, err := s.client(t, Config{}).HasMember(context.Background(), "G0SECRET", "U0ALICE"); err == nil || !strings.Contains(err.Error(), "missing_scope") {
		t.Errorf("err = %v", err)
	}
}

func TestGetMessage(t *testing.T) {
	s := newStubSlack(t, map[string]string{"conversations.history": `{"ok":true,"messages":[
		{"type":"message","user":"U0ALICE","text":"deploy failed","ts":"1764390000.000100","thread_ts":"1764390000.000100","reply_count":4}]}`})
	c := s.client(t, Config{})
	got, err := c.GetMessage(context.Background(), "C0DEPLOY", "1764390000.000100")
	if err != nil {
		t.Fatal(err)
	}
	if want := (chat.Message{TS: "1764390000.000100", UserID: "U0ALICE", Text: "deploy failed", ReplyCount: 4}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	f := s.only(t, "/api/conversations.history").form
	for key, want := range map[string]string{
		"channel": "C0DEPLOY", "latest": "1764390000.000100", "oldest": "1764390000.000100", "inclusive": "1", "limit": "1",
	} {
		if got := f.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestGetMessageNotFound(t *testing.T) {
	for name, body := range map[string]string{
		"none":    `{"ok":true,"messages":[]}`,
		"other":   `{"ok":true,"messages":[{"type":"message","user":"U0BOB","text":"older","ts":"1764380000.000100"}]}`,
		"deleted": `{"ok":true,"messages":[{"type":"message","subtype":"tombstone","text":"This message was deleted.","ts":"1764390000.000100"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newStubSlack(t, map[string]string{"conversations.history": body})
			_, err := s.client(t, Config{}).GetMessage(context.Background(), "C0DEPLOY", "1764390000.000100")
			if !errors.Is(err, chat.ErrNotFound) {
				t.Errorf("err = %v, want ErrNotFound", err)
			}
		})
	}
	s := newStubSlack(t, map[string]string{"conversations.history": `{"ok":false,"error":"not_in_channel"}`})
	_, err := s.client(t, Config{}).GetMessage(context.Background(), "C0DEPLOY", "1764390000.000100")
	if err == nil || errors.Is(err, chat.ErrNotFound) {
		t.Errorf("err = %v, want an API error", err)
	}
}
