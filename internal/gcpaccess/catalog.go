// Package gcpaccess is how bots investigate Google Cloud: the catalog of
// services a bot can be given, and what each needs.
//
// A bot acts as its own investigation service account, which sibot
// impersonates; the access token goes in the bot's vault as an
// environment-variable credential, substituted only on requests to the
// hosts of the bot's enabled services, so it never enters the sandbox. The
// agent calls the services' REST APIs with curl.
//
// Adding a service is one Service in Catalog, plus its labels in the admin
// UI and its fixed prompt section.
package gcpaccess

import (
	"fmt"
	"slices"
	"strings"

	"github.com/noi/sibot/internal/client/gcp"
	"github.com/noi/sibot/internal/store"
)

// Service is one Google Cloud service a bot can be given.
type Service struct {
	// Key names it in the store and the API.
	Key string
	// Host is the API host the token is substituted on, and the
	// environment allows.
	Host string
	// Scope is the OAuth scope of the token for it.
	Scope string
	// Fields are its settings.
	Fields []Field
}

// Field is a setting naming the resources a service reaches, each of which
// the service account must be granted Role on.
type Field struct {
	Key string
	// Multiple fields take a list; the others one value.
	Multiple bool
	// Resource is the kind of resource it names: "project" for now.
	Resource string
	// Role is what the service account needs on each resource.
	Role string
	// Permissions are the ones of Role the check tests for.
	Permissions []string
}

const ResourceProject = "project"

// Catalog lists the services, in the order they are shown and appear in the
// prompt.
var Catalog = []Service{
	{
		Key:   "logging",
		Host:  "logging.googleapis.com",
		Scope: "https://www.googleapis.com/auth/logging.read",
		Fields: []Field{{
			Key: "projects", Multiple: true, Resource: ResourceProject,
			Role: "roles/logging.viewer", Permissions: []string{"logging.logEntries.list"},
		}},
	},
	{
		Key:  "bigquery",
		Host: "bigquery.googleapis.com",
		// Queries need the full BigQuery scope: bigquery.readonly can't
		// create jobs. The roles keep them to reading.
		Scope: "https://www.googleapis.com/auth/bigquery",
		Fields: []Field{
			{
				Key: "job_project", Resource: ResourceProject,
				Role: "roles/bigquery.jobUser", Permissions: []string{"bigquery.jobs.create"},
			},
			{
				Key: "data_projects", Multiple: true, Resource: ResourceProject,
				Role:        "roles/bigquery.dataViewer",
				Permissions: []string{"bigquery.datasets.get", "bigquery.tables.list", "bigquery.tables.getData"},
			},
		},
	},
}

// Lookup returns the service with the key.
func Lookup(key string) (Service, bool) {
	i := slices.IndexFunc(Catalog, func(s Service) bool { return s.Key == key })
	if i < 0 {
		return Service{}, false
	}
	return Catalog[i], true
}

// Enabled returns the catalog's services that set turns on, in catalog
// order.
func Enabled(set store.GCPSettings) []Service {
	var out []Service
	for _, s := range Catalog {
		if set.Services[s.Key].Enabled {
			out = append(out, s)
		}
	}
	return out
}

// Hosts are the hosts of the services, in catalog order.
func Hosts(svcs []Service) []string {
	var out []string
	for _, s := range svcs {
		out = append(out, s.Host)
	}
	return out
}

// AllHosts are the hosts of every service in the catalog.
func AllHosts() []string { return Hosts(Catalog) }

// Scopes are the scopes of the services.
func Scopes(svcs []Service) []string {
	var out []string
	for _, s := range svcs {
		if !slices.Contains(out, s.Scope) {
			out = append(out, s.Scope)
		}
	}
	return out
}

// MaxResources bounds the values of one field.
const MaxResources = 20

// Validate checks set against the catalog: a known service account shape,
// only known services and fields, valid project IDs, and every field of an
// enabled service filled in. A disabled service may keep any valid
// settings, or none.
func Validate(set store.GCPSettings) error {
	if set.ServiceAccount != "" && !gcp.ValidServiceAccount(set.ServiceAccount) {
		return fmt.Errorf("service account %q: want name@project.iam.gserviceaccount.com", set.ServiceAccount)
	}
	if set.AnyEnabled() && set.ServiceAccount == "" {
		return fmt.Errorf("a service account is required to turn a service on")
	}
	for key, svc := range set.Services {
		s, ok := Lookup(key)
		if !ok {
			return fmt.Errorf("unknown service %q", key)
		}
		for fk, vals := range svc.Settings {
			i := slices.IndexFunc(s.Fields, func(f Field) bool { return f.Key == fk })
			if i < 0 {
				return fmt.Errorf("%s: unknown setting %q", key, fk)
			}
			f := s.Fields[i]
			if !f.Multiple && len(vals) > 1 {
				return fmt.Errorf("%s.%s: takes one value", key, fk)
			}
			if len(vals) > MaxResources {
				return fmt.Errorf("%s.%s: more than %d values", key, fk, MaxResources)
			}
			seen := map[string]bool{}
			for _, v := range vals {
				if !gcp.ValidProjectID(v) {
					return fmt.Errorf("%s.%s: %q is not a project ID", key, fk, v)
				}
				if seen[v] {
					return fmt.Errorf("%s.%s: %q listed twice", key, fk, v)
				}
				seen[v] = true
			}
		}
		if svc.Enabled {
			for _, f := range s.Fields {
				if len(svc.Settings[f.Key]) == 0 {
					return fmt.Errorf("%s.%s: required to turn %s on", key, f.Key, key)
				}
			}
		}
	}
	return nil
}

// Normalize drops empty settings and trims values, so what is saved compares
// equal however it was sent.
func Normalize(set store.GCPSettings) store.GCPSettings {
	out := store.GCPSettings{ServiceAccount: strings.TrimSpace(set.ServiceAccount)}
	for key, svc := range set.Services {
		n := store.GCPService{Enabled: svc.Enabled}
		for fk, vals := range svc.Settings {
			var clean []string
			for _, v := range vals {
				if v = strings.TrimSpace(v); v != "" {
					clean = append(clean, v)
				}
			}
			if len(clean) > 0 {
				if n.Settings == nil {
					n.Settings = map[string][]string{}
				}
				n.Settings[fk] = clean
			}
		}
		if n.Enabled || n.Settings != nil {
			if out.Services == nil {
				out.Services = map[string]store.GCPService{}
			}
			out.Services[key] = n
		}
	}
	return out
}

// EnvVar is the environment variable the sandbox sees the token's
// placeholder in.
const EnvVar = "GCP_ACCESS_TOKEN"

// UnsetToken is the credential's secret until the bot service mints the
// first token, right before the bot's next turn: the admin service never
// mints one.
const UnsetToken = "unset"

// Narrowed reports whether going from old to new takes access away: a
// service turned off, or the service account replaced while a service was
// on. Running turns keep the access they started with, so they are stopped.
func Narrowed(old, new store.GCPSettings) bool {
	was := Enabled(old)
	if len(was) > 0 && old.ServiceAccount != new.ServiceAccount {
		return true
	}
	for _, s := range was {
		if !new.Services[s.Key].Enabled {
			return true
		}
	}
	return false
}

// WithHosts returns hosts with the catalog's hosts that aren't in enabled
// dropped and those in enabled added: the catalog's hosts in an
// environment belong to the GCP settings.
func WithHosts(hosts []string, enabled []Service) []string {
	want := Hosts(enabled)
	all := AllHosts()
	var out []string
	for _, h := range hosts {
		if !slices.Contains(all, h) || slices.Contains(want, h) {
			out = append(out, h)
		}
	}
	for _, h := range want {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}
