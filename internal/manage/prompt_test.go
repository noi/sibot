package manage

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/gcpaccess"
	"github.com/noi/sibot/internal/store"
)

// Every catalog service has a section in every language, and its
// placeholders are the service's fields, each used.
func TestGCPSections(t *testing.T) {
	for _, lang := range Languages {
		p, _ := part(FixedVersion, lang)
		if p.gcp == "" || !strings.Contains(p.gcp, "$"+gcpaccess.EnvVar) {
			t.Errorf("%s: the GCP section doesn't name $%s", lang, gcpaccess.EnvVar)
		}
		for _, s := range gcpaccess.Catalog {
			sec := p.services[s.Key]
			if sec == "" {
				t.Errorf("%s: no section for %s", lang, s.Key)
				continue
			}
			var used []string
			for _, m := range placeholder.FindAllStringSubmatch(sec, -1) {
				used = append(used, m[1])
			}
			for _, f := range s.Fields {
				if !slices.Contains(used, f.Key) {
					t.Errorf("%s: the %s section doesn't name %s", lang, s.Key, f.Key)
				}
			}
			for _, u := range used {
				if !slices.ContainsFunc(s.Fields, func(f gcpaccess.Field) bool { return f.Key == u }) {
					t.Errorf("%s: the %s section names an unknown field %s", lang, s.Key, u)
				}
			}
			if !strings.Contains(sec, s.Host) {
				t.Errorf("%s: the %s section doesn't name %s", lang, s.Key, s.Host)
			}
		}
		if bq := p.services["bigquery"]; !strings.Contains(bq, "maximumBytesBilled") {
			t.Errorf("%s: the BigQuery section doesn't set maximumBytesBilled", lang)
		}
	}
}

func TestComposeWithGCP(t *testing.T) {
	both := gcpSettings(true, true)
	both.Services["logging"] = store.GCPService{Enabled: true, Settings: map[string][]string{"projects": {"logs-a", "logs-b"}}}
	for _, lang := range Languages {
		if got := composePrompt("Be nice.", lang, store.GCPSettings{}); got != "Be nice."+separator+FixedPart(1, lang) {
			t.Errorf("%s: without GCP the fixed part isn't version 1's", lang)
		}
		for name, set := range map[string]store.GCPSettings{
			"both": both, "logging": gcpSettings(true, false), "bigquery": gcpSettings(false, true), "none": gcpSettings(false, false),
		} {
			sys := composePrompt("Be nice.", lang, set)
			bot, v, l, ok := splitPrompt(sys)
			if !ok || bot != "Be nice." || v != FixedVersion || l != lang {
				t.Errorf("%s/%s: splitPrompt = %q, %d, %q, %v", lang, name, bot, v, l, ok)
			}
			if bot, _, _, _ := splitPrompt(strings.TrimPrefix(sys, "Be nice."+separator)); bot != "" {
				t.Errorf("%s/%s: without a bot part: %q", lang, name, bot)
			}
			if _, _, _, ok := splitPrompt(sys + separator + "extra"); ok {
				t.Errorf("%s/%s: text after the sections still splits", lang, name)
			}
		}
		sys := composePrompt("Be nice.", lang, both)
		for _, want := range []string{"logs-a, logs-b", "projects/jobs-p/queries", "data-p"} {
			if !strings.Contains(sys, want) {
				t.Errorf("%s: prompt lacks %q", lang, want)
			}
		}
		// The bigquery section before logging's is out of catalog order.
		p, _ := part(FixedVersion, lang)
		swapped := "Be nice." + separator + p.core + separator + p.gcp + separator +
			render(p.services["bigquery"], both.Services["bigquery"].Settings) + separator +
			render(p.services["logging"], both.Services["logging"].Settings)
		if _, _, _, ok := splitPrompt(swapped); ok {
			t.Errorf("%s: sections out of order still split", lang)
		}
	}
}

// Toggling a service makes an agent version with its section, which the
// admin UI shows as current.
func TestSetGCPPrompt(t *testing.T) {
	ctx := context.Background()
	s, st, api := newService(t)
	b := create(t, s, "alpha")
	b, _ = st.GetBot(ctx, b.ID)

	if _, err := s.SetGCP(ctx, b.ID, gcpSettings(true, false)); err != nil {
		t.Fatal(err)
	}
	def, v, _ := api.Agent(b.AgentID)
	if v != 2 || !strings.Contains(def.System, "logs-p") || !strings.HasPrefix(def.System, DefaultPrompt("en")) {
		t.Errorf("version %d:\n%s", v, def.System)
	}
	ag, err := s.Agent(ctx, b.ID)
	if err != nil || ag.FixedOutdated || !strings.Contains(ag.Fixed, "Cloud Logging") || ag.Versions[0].Summary != "Google Cloud access changed" {
		t.Errorf("agent state: outdated %v, summary %q, err %v", ag.FixedOutdated, ag.Versions[0].Summary, err)
	}
	if ag.Versions[0].Prompt != DefaultPrompt("en") {
		t.Errorf("bot part = %q", ag.Versions[0].Prompt)
	}
	spec, err := s.SessionSpec(ctx, b.ID)
	g, _ := st.GetGCP(ctx, b.ID)
	if err != nil || len(spec.VaultIDs) != 1 || spec.VaultIDs[0] != g.VaultID {
		t.Errorf("session spec vaults = %v, %v", spec.VaultIDs, err)
	}

	// Saving the same settings again makes no version.
	if _, err := s.SetGCP(ctx, b.ID, gcpSettings(true, false)); err != nil {
		t.Fatal(err)
	}
	if _, v, _ := api.Agent(b.AgentID); v != 2 {
		t.Errorf("an unchanged save made version %d", v)
	}

	// A prompt edit keeps the section.
	if _, err := s.SaveAgent(ctx, b.ID, AgentEdit{Model: "claude-opus-5-5", Prompt: "Be brief."}, 2); err != nil {
		t.Fatal(err)
	}
	if def, _, _ := api.Agent(b.AgentID); !strings.Contains(def.System, "logs-p") || !strings.HasPrefix(def.System, "Be brief.") {
		t.Errorf("after an edit:\n%s", def.System)
	}

	// Off again: the section goes, and so does the vault from new sessions.
	if _, err := s.SetGCP(ctx, b.ID, gcpSettings(false, false)); err != nil {
		t.Fatal(err)
	}
	def, _, _ = api.Agent(b.AgentID)
	if def.System != "Be brief."+separator+FixedPart(FixedVersion, "en") {
		t.Errorf("after turning off:\n%s", def.System)
	}
	if spec, _ := s.SessionSpec(ctx, b.ID); spec.VaultIDs != nil {
		t.Errorf("session spec vaults with everything off = %v", spec.VaultIDs)
	}
}
