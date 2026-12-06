package gcpaccess

import (
	"slices"
	"strings"

	"github.com/noi/sibot/internal/store"
)

// LocalPrincipal stands in for whoever runs sibot locally, whose
// Application Default Credentials impersonate the service account.
const LocalPrincipal = "user:YOUR_EMAIL"

// Commands are the gcloud commands that set up a bot's IAM by hand, which
// sibot never does itself: create the service account, grant it each
// enabled service's role on each resource, and let botPrincipal (the
// account sibot's bot service runs as, "serviceAccount:<email>") mint its
// tokens. Cleanup revokes the roles the check found held for disabled
// services. Every value in them was validated, so they need no quoting.
type Commands struct {
	Setup, Cleanup []string
}

func IAMCommands(set store.GCPSettings, botPrincipal string, chk store.GCPCheck) Commands {
	sa := set.ServiceAccount
	name, rest, ok := strings.Cut(sa, "@")
	if !ok {
		return Commands{}
	}
	project := strings.TrimSuffix(rest, ".iam.gserviceaccount.com")
	member := "serviceAccount:" + sa
	if botPrincipal == "" {
		botPrincipal = LocalPrincipal
	}
	var c Commands
	c.Setup = append(c.Setup, "gcloud iam service-accounts create "+name+" --project="+project+` --display-name="sibot investigation"`)
	for _, s := range Enabled(set) {
		for _, f := range s.Fields {
			for _, r := range set.Services[s.Key].Settings[f.Key] {
				c.Setup = appendNew(c.Setup, grant("add", f, r, member))
			}
		}
	}
	c.Setup = append(c.Setup, "gcloud iam service-accounts add-iam-policy-binding "+sa+" --project="+project+
		" --member="+botPrincipal+" --role=roles/iam.serviceAccountTokenCreator")
	for _, fd := range chk.Findings {
		if len(fd.Unneeded) == 0 {
			continue
		}
		f, ok := field(fd.Service, fd.Field)
		if !ok {
			continue
		}
		c.Cleanup = appendNew(c.Cleanup, grant("remove", f, fd.Resource, member))
	}
	return c
}

func grant(verb string, f Field, resource, member string) string {
	switch f.Resource {
	case ResourceProject:
		cmd := "gcloud projects " + verb + "-iam-policy-binding " + resource + " --member=" + member + " --role=" + f.Role
		if verb == "add" {
			cmd += " --condition=None"
		}
		return cmd
	}
	return ""
}

func field(service, key string) (Field, bool) {
	s, ok := Lookup(service)
	if !ok {
		return Field{}, false
	}
	i := slices.IndexFunc(s.Fields, func(f Field) bool { return f.Key == key })
	if i < 0 {
		return Field{}, false
	}
	return s.Fields[i], true
}

func appendNew(list []string, s string) []string {
	if s == "" || slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}
