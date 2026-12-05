package admin

import (
	"context"
	"fmt"
	"time"

	"github.com/noi/sibot/internal/fleet"
	"github.com/noi/sibot/internal/store"
)

// botStatus is what the admin UI shows for a bot, from what the fleet last
// saved. The fleet may run in another process, and applies a start or stop
// within seconds of it being saved, so:
//
//   - a disabled bot shows as stopped, even while its turns wrap up;
//   - an enabled bot the fleet hasn't reported running (yet, or for longer
//     than fleet.StatusStale, as when no fleet runs) shows as starting.
func (s *Server) botStatus(b store.Bot, statuses map[string]store.BotStatus) (store.RunState, string) {
	if !b.Enabled {
		return store.Stopped, ""
	}
	st, ok := statuses[b.ID]
	if !ok {
		return store.Starting, "waiting for the bot service to start it"
	}
	if s.now().Sub(st.ReportedAt) > fleet.StatusStale {
		return store.Starting, fmt.Sprintf("no report from the bot service since %s", st.ReportedAt.UTC().Format(time.RFC3339))
	}
	if st.State == store.Stopped {
		return store.Starting, ""
	}
	return st.State, st.Message
}

func (s *Server) statuses(ctx context.Context) map[string]store.BotStatus {
	m, err := s.cfg.Store.ListBotStatus(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "admin: list bot status", "err", err)
		return nil
	}
	return m
}

// waitStopped waits, up to StopWait, until the fleet reports the bot stopped
// or stops reporting it, so its turns can wrap up before its resources go.
func (s *Server) waitStopped(ctx context.Context, id string) {
	deadline := s.now().Add(s.cfg.StopWait)
	for {
		st, ok := s.statuses(ctx)[id]
		if !ok || st.State == store.Stopped || s.now().Sub(st.ReportedAt) > fleet.StatusStale || !s.now().Before(deadline) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}
