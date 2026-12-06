package gcpaccess

import (
	"reflect"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/store"
)

const sa = "investigate@sa-project.iam.gserviceaccount.com"

func settings(logging, bigquery bool) store.GCPSettings {
	return store.GCPSettings{ServiceAccount: sa, Services: map[string]store.GCPService{
		"logging":  {Enabled: logging, Settings: map[string][]string{"projects": {"logs-a", "logs-b"}}},
		"bigquery": {Enabled: bigquery, Settings: map[string][]string{"job_project": {"jobs-p"}, "data_projects": {"data-p", "logs-a"}}},
	}}
}

func TestCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range Catalog {
		if seen[s.Key] || seen[s.Host] {
			t.Errorf("%s repeats a key or host", s.Key)
		}
		seen[s.Key], seen[s.Host] = true, true
		if !strings.HasSuffix(s.Host, ".googleapis.com") || !strings.HasPrefix(s.Scope, "https://www.googleapis.com/auth/") {
			t.Errorf("%s: host %q, scope %q", s.Key, s.Host, s.Scope)
		}
		for _, f := range s.Fields {
			if f.Resource != ResourceProject || !strings.HasPrefix(f.Role, "roles/") || len(f.Permissions) == 0 {
				t.Errorf("%s.%s: %+v", s.Key, f.Key, f)
			}
		}
	}
	if got := Hosts(Enabled(settings(false, true))); !reflect.DeepEqual(got, []string{"bigquery.googleapis.com"}) {
		t.Errorf("hosts with BigQuery on = %v", got)
	}
	if got := Scopes(Enabled(settings(true, true))); len(got) != 2 {
		t.Errorf("scopes = %v", got)
	}
	if Enabled(store.GCPSettings{}) != nil {
		t.Error("nothing saved enables something")
	}
}

func TestValidate(t *testing.T) {
	for _, ok := range []store.GCPSettings{
		{},
		{ServiceAccount: sa},
		settings(true, true),
		settings(false, false),
		{Services: map[string]store.GCPService{"logging": {Settings: map[string][]string{"projects": {"p-12345"}}}}},
	} {
		if err := Validate(ok); err != nil {
			t.Errorf("Validate(%+v) = %v", ok, err)
		}
	}
	bad := map[string]func(*store.GCPSettings){
		"service account": func(s *store.GCPSettings) { s.ServiceAccount = "me@example.com" },
		"no account":      func(s *store.GCPSettings) { s.ServiceAccount = "" },
		"unknown service": func(s *store.GCPSettings) { s.Services["storage"] = store.GCPService{} },
		"unknown field":   func(s *store.GCPSettings) { s.Services["logging"].Settings["buckets"] = []string{"b"} },
		"two job projects": func(s *store.GCPSettings) {
			s.Services["bigquery"].Settings["job_project"] = []string{"aaaaaa", "bbbbbb"}
		},
		"bad project":       func(s *store.GCPSettings) { s.Services["logging"].Settings["projects"] = []string{"Logs A"} },
		"project twice":     func(s *store.GCPSettings) { s.Services["logging"].Settings["projects"] = []string{"logs-a", "logs-a"} },
		"enabled, unfilled": func(s *store.GCPSettings) { delete(s.Services["bigquery"].Settings, "data_projects") },
	}
	for name, change := range bad {
		s := settings(true, true)
		change(&s)
		if err := Validate(s); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestNormalize(t *testing.T) {
	in := store.GCPSettings{ServiceAccount: " " + sa + " ", Services: map[string]store.GCPService{
		"logging":  {Enabled: true, Settings: map[string][]string{"projects": {" logs-a ", ""}}},
		"bigquery": {Settings: map[string][]string{"job_project": {""}}},
	}}
	want := store.GCPSettings{ServiceAccount: sa, Services: map[string]store.GCPService{
		"logging": {Enabled: true, Settings: map[string][]string{"projects": {"logs-a"}}},
	}}
	if got := Normalize(in); !reflect.DeepEqual(got, want) {
		t.Errorf("Normalize = %+v", got)
	}
}

func TestIAMCommands(t *testing.T) {
	chk := store.GCPCheck{Findings: []store.GCPFinding{
		{Service: "logging", Field: "projects", Resource: "logs-a", Unneeded: []string{"logging.logEntries.list"}},
		{Service: "bigquery", Field: "data_projects", Resource: "data-p", Missing: []string{"bigquery.tables.getData"}},
	}}
	got := IAMCommands(settings(false, true), "serviceAccount:sibot-bot@sibot-project.iam.gserviceaccount.com", chk)
	want := Commands{
		Setup: []string{
			`gcloud iam service-accounts create investigate --project=sa-project --display-name="sibot investigation"`,
			"gcloud projects add-iam-policy-binding jobs-p --member=serviceAccount:" + sa + " --role=roles/bigquery.jobUser --condition=None",
			"gcloud projects add-iam-policy-binding data-p --member=serviceAccount:" + sa + " --role=roles/bigquery.dataViewer --condition=None",
			"gcloud projects add-iam-policy-binding logs-a --member=serviceAccount:" + sa + " --role=roles/bigquery.dataViewer --condition=None",
			"gcloud iam service-accounts add-iam-policy-binding " + sa + " --project=sa-project --member=serviceAccount:sibot-bot@sibot-project.iam.gserviceaccount.com --role=roles/iam.serviceAccountTokenCreator",
		},
		Cleanup: []string{
			"gcloud projects remove-iam-policy-binding logs-a --member=serviceAccount:" + sa + " --role=roles/logging.viewer",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("IAMCommands =\n%s\n%s\nwant\n%s\n%s", strings.Join(got.Setup, "\n"), strings.Join(got.Cleanup, "\n"), strings.Join(want.Setup, "\n"), strings.Join(want.Cleanup, "\n"))
	}
	if c := IAMCommands(settings(true, false), "", store.GCPCheck{}); !strings.Contains(c.Setup[len(c.Setup)-1], "--member="+LocalPrincipal) {
		t.Errorf("locally: %v", c.Setup)
	}
	if c := IAMCommands(store.GCPSettings{}, "", store.GCPCheck{}); c.Setup != nil {
		t.Errorf("without a service account: %v", c)
	}
}

func TestNarrowed(t *testing.T) {
	other := settings(true, true)
	other.ServiceAccount = "other-investigate@sa-project.iam.gserviceaccount.com"
	for _, tt := range []struct {
		name     string
		old, new store.GCPSettings
		want     bool
	}{
		{"nothing to something", store.GCPSettings{}, settings(true, false), false},
		{"one more", settings(true, false), settings(true, true), false},
		{"one off", settings(true, true), settings(true, false), true},
		{"all off", settings(true, true), settings(false, false), true},
		{"account replaced", settings(true, true), other, true},
		{"account replaced while off", settings(false, false), store.GCPSettings{ServiceAccount: other.ServiceAccount}, false},
	} {
		if got := Narrowed(tt.old, tt.new); got != tt.want {
			t.Errorf("%s: Narrowed = %v", tt.name, got)
		}
	}
}

func TestWithHosts(t *testing.T) {
	got := WithHosts([]string{"api.github.com", "logging.googleapis.com", "bigquery.googleapis.com"}, Enabled(settings(false, true)))
	if want := []string{"api.github.com", "bigquery.googleapis.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("BigQuery only: %v", got)
	}
	got = WithHosts(nil, Enabled(settings(true, true)))
	if want := []string{"logging.googleapis.com", "bigquery.googleapis.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("both: %v", got)
	}
}
