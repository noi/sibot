package slack

import (
	"context"
	"net/url"
	"reflect"
	"testing"

	"github.com/noi/sibot/internal/client/chat"
)

func TestListJoinedChannels(t *testing.T) {
	s := newStubSlack(t, nil)
	s.pages = map[string]map[string]string{"users.conversations": {
		"":   `{"ok":true,"channels":[{"id":"C0GENERAL","name":"general","is_channel":true,"context_team_id":"T1"}],"response_metadata":{"next_cursor":"p2"}}`,
		"p2": `{"ok":true,"channels":[{"id":"G0OPS","name":"ops","is_group":true,"is_private":true}],"response_metadata":{"next_cursor":""}}`,
	}}
	got, private, err := s.client(t, Config{}).ListJoinedChannels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []chat.Conversation{
		{ID: "C0GENERAL", Name: "general", TeamID: "T1", IsMember: true},
		{ID: "G0OPS", Name: "ops", IsPrivate: true, IsMember: true},
	}
	if !private || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v (private %v), want %+v", got, private, want)
	}
	var reqs []recorded
	for _, r := range s.requests() {
		if r.path == "/api/users.conversations" {
			reqs = append(reqs, r)
		}
	}
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	if f := reqs[0].form; f.Get("types") != "public_channel,private_channel" || f.Get("exclude_archived") != "true" || f.Get("user") != "" {
		t.Errorf("form = %v", f)
	}
}

// Without groups:read, Slack refuses the whole call; the public channels
// are still listed.
func TestListJoinedChannelsWithoutGroupsRead(t *testing.T) {
	s := newStubSlack(t, nil)
	s.respond = func(method string, form url.Values) (string, bool) {
		if method != "users.conversations" {
			return "", false
		}
		if form.Get("types") == "public_channel" {
			return `{"ok":true,"channels":[{"id":"C0GENERAL","name":"general","is_channel":true}]}`, true
		}
		return `{"ok":false,"error":"missing_scope","needed":"groups:read"}`, true
	}
	got, private, err := s.client(t, Config{}).ListJoinedChannels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if private || len(got) != 1 || got[0].ID != "C0GENERAL" {
		t.Errorf("got %+v, private %v", got, private)
	}
}

func TestListUsers(t *testing.T) {
	s := newStubSlack(t, nil)
	s.pages = map[string]map[string]string{"users.list": {
		"": `{"ok":true,"members":[
			{"id":"U0ALICE","name":"alice","profile":{"display_name":"Alice","real_name":"Alice Liddell"}},
			{"id":"U0GONE","name":"gone","deleted":true},
			{"id":"U0HELPER","name":"helper","is_bot":true}
		],"response_metadata":{"next_cursor":"p2"}}`,
		"p2": `{"ok":true,"members":[
			{"id":"USLACKBOT","name":"slackbot"},
			{"id":"U0APP","name":"app","is_app_user":true},
			{"id":"W0BOB","name":"bob","profile":{"real_name":"Bob"}}
		],"response_metadata":{"next_cursor":""}}`,
	}}
	got, err := s.client(t, Config{}).ListUsers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []chat.User{{ID: "U0ALICE", Name: "alice", DisplayName: "Alice"}, {ID: "W0BOB", Name: "bob", DisplayName: "Bob"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Without channels:read, the fallback fails too, and the error names the
// scope to add.
func TestListJoinedChannelsWithoutChannelsRead(t *testing.T) {
	s := newStubSlack(t, map[string]string{
		"users.conversations": `{"ok":false,"error":"missing_scope","needed":"channels:read","provided":"chat:write,users:read"}`,
	})
	_, _, err := s.client(t, Config{}).ListJoinedChannels(context.Background())
	if want := "slack users.conversations: missing_scope (needed: channels:read)"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if !isMissingScope(err) {
		t.Errorf("isMissingScope(%v) = false", err)
	}
}
