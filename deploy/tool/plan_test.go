package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

type change struct {
	Address, Type               string
	Actions                     []string
	Before, After, AfterUnknown any
}

func planJSON(t *testing.T, changes ...change) string {
	t.Helper()
	type rc struct {
		Address string `json:"address"`
		Type    string `json:"type"`
		Change  struct {
			Actions      []string `json:"actions"`
			Before       any      `json:"before"`
			After        any      `json:"after"`
			AfterUnknown any      `json:"after_unknown"`
		} `json:"change"`
	}
	p := struct {
		FormatVersion   string `json:"format_version"`
		ResourceChanges []rc   `json:"resource_changes"`
	}{FormatVersion: "1.2", ResourceChanges: []rc{}}
	for _, c := range changes {
		var r rc
		r.Address, r.Type = c.Address, c.Type
		r.Change.Actions, r.Change.Before, r.Change.After, r.Change.AfterUnknown = c.Actions, c.Before, c.After, c.AfterUnknown
		p.ResourceChanges = append(p.ResourceChanges, r)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// service is a Cloud Run service as tofu show -json has it, trimmed.
func service(image string, maxInstances int, traffic string) map[string]any {
	return map[string]any{
		"name": "sibot-bot",
		"etag": "abc",
		"template": []any{map[string]any{
			"containers": []any{map[string]any{"image": image, "args": []any{"bot"}}},
			"scaling":    []any{map[string]any{"max_instance_count": maxInstances}},
		}},
		"traffic": []any{map[string]any{"type": traffic, "percent": 100, "revision": ""}},
	}
}

const (
	latest = "TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST"
	pinned = "TRAFFIC_TARGET_ALLOCATION_TYPE_REVISION"
)

func TestClassifyPlan(t *testing.T) {
	unknownEtag := map[string]any{"etag": true}
	tests := []struct {
		name    string
		changes []change
		kind    string
		reasons []string
	}{
		{name: "empty", kind: planNone},
		{
			name: "no-ops and reads",
			changes: []change{
				{Address: "google_cloud_run_v2_service.bot[0]", Type: "google_cloud_run_v2_service", Actions: []string{"no-op"}},
				{Address: "data.google_project.this", Type: "google_project", Actions: []string{"read"}},
			},
			kind: planNone,
		},
		{
			name: "image only",
			changes: []change{
				{Address: "google_cloud_run_v2_service.bot[0]", Type: "google_cloud_run_v2_service", Actions: []string{"update"},
					Before: service("img:a", 1, latest), After: service("img:b", 1, latest), AfterUnknown: unknownEtag},
				{Address: "google_cloud_run_v2_service.admin[0]", Type: "google_cloud_run_v2_service", Actions: []string{"update"},
					Before: service("img:a", 1, latest), After: service("img:b", 1, latest), AfterUnknown: unknownEtag},
			},
			kind: planImage,
		},
		{
			name: "image and traffic back from a rollback",
			changes: []change{
				{Address: "google_cloud_run_v2_service.bot[0]", Type: "google_cloud_run_v2_service", Actions: []string{"update"},
					Before: service("img:a", 1, pinned), After: service("img:b", 1, latest)},
			},
			kind: planImage,
		},
		{
			name: "image and scaling",
			changes: []change{
				{Address: "google_cloud_run_v2_service.bot[0]", Type: "google_cloud_run_v2_service", Actions: []string{"update"},
					Before: service("img:a", 1, latest), After: service("img:b", 2, latest)},
			},
			kind:    planOther,
			reasons: []string{"google_cloud_run_v2_service.bot[0]: template.0.scaling.0.max_instance_count"},
		},
		{
			name: "computed only",
			changes: []change{
				{Address: "google_cloud_run_v2_service.bot[0]", Type: "google_cloud_run_v2_service", Actions: []string{"update"},
					Before: service("img:a", 1, latest), After: service("img:a", 1, latest), AfterUnknown: unknownEtag},
			},
			kind:    planOther,
			reasons: []string{"google_cloud_run_v2_service.bot[0]: update with no known differences"},
		},
		{
			name: "first deploy creates the services",
			changes: []change{
				{Address: "google_cloud_run_v2_service.bot[0]", Type: "google_cloud_run_v2_service", Actions: []string{"create"},
					After: service("img:a", 1, latest)},
				{Address: "google_cloud_run_v2_service_iam_member.bot_public[0]", Type: "google_cloud_run_v2_service_iam_member", Actions: []string{"create"}},
			},
			kind: planOther,
			reasons: []string{
				"google_cloud_run_v2_service.bot[0]: create",
				"google_cloud_run_v2_service_iam_member.bot_public[0]: create",
			},
		},
		{
			name: "replacement",
			changes: []change{
				{Address: "google_cloud_run_v2_service.bot[0]", Type: "google_cloud_run_v2_service", Actions: []string{"delete", "create"},
					Before: service("img:a", 1, latest), After: service("img:b", 1, latest)},
			},
			kind:    planOther,
			reasons: []string{"google_cloud_run_v2_service.bot[0]: delete, create"},
		},
		{
			name: "an image change elsewhere",
			changes: []change{
				{Address: "google_service_account.bot", Type: "google_service_account", Actions: []string{"update"},
					Before: map[string]any{"display_name": "a"}, After: map[string]any{"display_name": "b"}},
			},
			kind:    planOther,
			reasons: []string{"google_service_account.bot: update"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, reasons, err := classifyPlan(strings.NewReader(planJSON(t, tt.changes...)))
			if err != nil {
				t.Fatal(err)
			}
			if kind != tt.kind || !slices.Equal(reasons, tt.reasons) {
				t.Errorf("got %s %q, want %s %q", kind, reasons, tt.kind, tt.reasons)
			}
		})
	}
}

func TestClassifyPlanRejectsOtherJSON(t *testing.T) {
	if _, _, err := classifyPlan(strings.NewReader(`{"resource_changes": []}`)); err == nil {
		t.Error("no error for JSON without format_version")
	}
	if _, _, err := classifyPlan(strings.NewReader(`Plan: 1 to add`)); err == nil {
		t.Error("no error for text")
	}
}

func TestDiffPaths(t *testing.T) {
	var got [][]string
	diffPaths(
		map[string]any{"a": []any{1.0, 2.0}, "gone": "x", "same": "s", "obj": nil},
		map[string]any{"a": []any{1.0, 3.0, 4.0}, "new": "y", "same": "s", "obj": map[string]any{"k": "v"}},
		map[string]any{"a": []any{false, false, true}},
		nil, &got)
	want := [][]string{{"a", "1"}, {"gone"}, {"new"}, {"obj"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestReadOutput(t *testing.T) {
	outputs := `{"deployed_image": {"value": "repo/sibot:abc", "type": "string"}, "subjects": {"value": {"a": 1}}}`
	for _, tt := range []struct {
		name, want string
		err        bool
	}{
		{name: "deployed_image", want: "repo/sibot:abc"},
		{name: "missing", want: ""},
		{name: "subjects", err: true},
	} {
		got, err := readOutput(strings.NewReader(outputs), tt.name)
		if (err != nil) != tt.err || got != tt.want {
			t.Errorf("readOutput(%s) = %q, %v", tt.name, got, err)
		}
	}
	if got, err := readOutput(strings.NewReader(`{}`), "deployed_image"); err != nil || got != "" {
		t.Errorf("empty state: %q, %v", got, err)
	}
}
