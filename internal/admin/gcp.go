package admin

import (
	"net/http"
	"time"

	"github.com/noi/sibot/internal/gcpaccess"
	"github.com/noi/sibot/internal/manage"
	"github.com/noi/sibot/internal/store"
)

type gcpJSON struct {
	ServiceAccount string           `json:"serviceAccount"`
	Services       []gcpServiceJSON `json:"services"`
	SharedWith     []botRefJSON     `json:"sharedWith"`
	// Commands are empty without a service account.
	Commands gcpCommandsJSON `json:"commands"`
	// BotPrincipalKnown is false when the commands name a placeholder for
	// the account the bot service runs as.
	BotPrincipalKnown bool         `json:"botPrincipalKnown"`
	Check             gcpCheckJSON `json:"check"`
	// Interrupted is how many running turns the save stopped.
	Interrupted int `json:"interrupted,omitempty"`
}

type gcpServiceJSON struct {
	Key     string         `json:"key"`
	Host    string         `json:"host"`
	Enabled bool           `json:"enabled"`
	Fields  []gcpFieldJSON `json:"fields"`
}

type gcpFieldJSON struct {
	Key      string   `json:"key"`
	Multiple bool     `json:"multiple"`
	Resource string   `json:"resource"`
	Role     string   `json:"role"`
	Values   []string `json:"values"`
}

type botRefJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type gcpCommandsJSON struct {
	Setup   []string `json:"setup"`
	Cleanup []string `json:"cleanup"`
}

type gcpCheckJSON struct {
	Pending     bool             `json:"pending"`
	CheckedAt   *time.Time       `json:"checkedAt"`
	Error       string           `json:"error"`
	Findings    []gcpFindingJSON `json:"findings"`
	TurnError   string           `json:"turnError"`
	TurnErrorAt *time.Time       `json:"turnErrorAt"`
}

type gcpFindingJSON struct {
	Service  string   `json:"service"`
	Field    string   `json:"field"`
	Resource string   `json:"resource"`
	Missing  []string `json:"missing"`
	Unneeded []string `json:"unneeded"`
	Error    string   `json:"error"`
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *Server) gcpView(st manage.GCPState) gcpJSON {
	v := gcpJSON{
		ServiceAccount: st.ServiceAccount, SharedWith: []botRefJSON{},
		BotPrincipalKnown: s.cfg.BotPrincipal != "",
		Check: gcpCheckJSON{
			Pending: st.CheckPending, CheckedAt: timePtr(st.Check.CheckedAt), Error: st.Check.Error,
			Findings: []gcpFindingJSON{}, TurnError: st.Check.TurnError, TurnErrorAt: timePtr(st.Check.TurnErrorAt),
		},
	}
	for _, svc := range gcpaccess.Catalog {
		saved := st.Services[svc.Key]
		sj := gcpServiceJSON{Key: svc.Key, Host: svc.Host, Enabled: saved.Enabled, Fields: []gcpFieldJSON{}}
		for _, f := range svc.Fields {
			sj.Fields = append(sj.Fields, gcpFieldJSON{
				Key: f.Key, Multiple: f.Multiple, Resource: f.Resource, Role: f.Role, Values: nonNil(saved.Settings[f.Key]),
			})
		}
		v.Services = append(v.Services, sj)
	}
	for _, b := range st.SharedWith {
		v.SharedWith = append(v.SharedWith, botRefJSON{ID: b.ID, Name: b.Name})
	}
	for _, f := range st.Check.Findings {
		v.Check.Findings = append(v.Check.Findings, gcpFindingJSON{
			Service: f.Service, Field: f.Field, Resource: f.Resource,
			Missing: nonNil(f.Missing), Unneeded: nonNil(f.Unneeded), Error: f.Error,
		})
	}
	c := gcpaccess.IAMCommands(st.GCPSettings, s.cfg.BotPrincipal, st.Check)
	v.Commands = gcpCommandsJSON{Setup: nonNil(c.Setup), Cleanup: nonNil(c.Cleanup)}
	return v
}

func (s *Server) respondGCP(w http.ResponseWriter, r *http.Request, interrupted int) {
	st, err := s.cfg.Manage.GCP(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v := s.gcpView(st)
	v.Interrupted = interrupted
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) getGCP(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionRead) {
		return
	}
	s.respondGCP(w, r, 0)
}

type gcpSettingsJSON struct {
	ServiceAccount string                         `json:"serviceAccount"`
	Services       map[string]gcpServiceInputJSON `json:"services"`
}

type gcpServiceInputJSON struct {
	Enabled  bool                `json:"enabled"`
	Settings map[string][]string `json:"settings"`
}

func (s *Server) setGCP(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditGCP) {
		return
	}
	var in gcpSettingsJSON
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	set := store.GCPSettings{ServiceAccount: in.ServiceAccount}
	for k, v := range in.Services {
		if set.Services == nil {
			set.Services = map[string]store.GCPService{}
		}
		set.Services[k] = store.GCPService{Enabled: v.Enabled, Settings: v.Settings}
	}
	n, err := s.cfg.Manage.SetGCP(r.Context(), r.PathValue("id"), set)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondGCP(w, r, n)
}

func (s *Server) checkGCP(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(w, r, ActionEditGCP) {
		return
	}
	if err := s.cfg.Manage.RecheckGCP(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondGCP(w, r, 0)
}
