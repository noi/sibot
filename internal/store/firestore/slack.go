package firestore

import (
	"context"
	"fmt"
	"time"

	fs "cloud.google.com/go/firestore"

	"github.com/noi/sibot/internal/store"
)

// slackDoc holds the tokens sealed with the master key (store.TokenAAD).
type slackDoc struct {
	TeamID      string `firestore:"teamId"`
	TeamName    string `firestore:"teamName"`
	TeamDomain  string `firestore:"teamDomain"`
	BotUserID   string `firestore:"botUserId"`
	BotUserName string `firestore:"botUserName"`
	AppID       string `firestore:"appId"`
	BotToken    []byte `firestore:"botToken"`
	AppToken    []byte `firestore:"appToken"`
	// SigningSecret and AppToken are empty when not set.
	SigningSecret []byte    `firestore:"signingSecret"`
	KeyID         string    `firestore:"keyId"`
	UpdatedAt     time.Time `firestore:"updatedAt"`
}

func (s *Store) slackRef(botID string) *fs.DocumentRef { return s.c.Collection(colSlack).Doc(botID) }

func (s *Store) slackAppRef(appID string) *fs.DocumentRef {
	return s.c.Collection(colSlackApps).Doc(appID)
}

func (s *Store) SaveSlack(ctx context.Context, botID string, app store.SlackApp, tok store.SlackTokens) error {
	op := "save Slack tokens of bot " + botID
	if s.key == nil {
		return fmt.Errorf("store: %s: %w", op, store.ErrNoKey)
	}
	if err := store.CheckSlack(app, tok); err != nil {
		return fmt.Errorf("store: %s: %w", op, err)
	}
	if botID == "" {
		return fmt.Errorf("store: %s: %w", op, store.ErrNotFound)
	}
	d := slackDoc{
		TeamID: app.TeamID, TeamName: app.TeamName, TeamDomain: app.TeamDomain,
		BotUserID: app.BotUserID, BotUserName: app.BotUserName, AppID: app.AppID,
		BotToken:      s.key.Seal([]byte(tok.BotToken), store.TokenAAD(botID, store.FieldBotToken)),
		AppToken:      s.sealOptional(tok.AppToken, botID, store.FieldAppToken),
		SigningSecret: s.sealOptional(tok.SigningSecret, botID, store.FieldSigningSecret),
		KeyID:         s.key.ID(), UpdatedAt: s.nowMs(),
	}
	return s.tx(ctx, op, func(_ context.Context, tx *fs.Transaction) error {
		if _, err := liveBot(tx, s.botRef(botID)); err != nil {
			return err
		}
		claim, err := tx.Get(s.slackAppRef(app.AppID))
		if err == nil {
			var n nameDoc
			if err := claim.DataTo(&n); err != nil {
				return err
			}
			if n.BotID != botID {
				return store.ErrSlackAppTaken
			}
		} else if !notFound(err) {
			return err
		}
		old, err := tx.Get(s.slackRef(botID))
		var prev slackDoc
		if err == nil {
			if err := old.DataTo(&prev); err != nil {
				return err
			}
		} else if !notFound(err) {
			return err
		}
		if prev.AppID != "" && prev.AppID != app.AppID {
			if err := tx.Delete(s.slackAppRef(prev.AppID)); err != nil {
				return err
			}
		}
		if err := tx.Set(s.slackAppRef(app.AppID), nameDoc{BotID: botID}); err != nil {
			return err
		}
		return tx.Set(s.slackRef(botID), d)
	})
}

func (s *Store) slack(ctx context.Context, op, botID string) (slackDoc, error) {
	if botID == "" {
		return slackDoc{}, fmt.Errorf("store: %s: %w", op, store.ErrNotFound)
	}
	snap, err := s.slackRef(botID).Get(ctx)
	if err != nil {
		return slackDoc{}, wrap(op, err)
	}
	var d slackDoc
	if err := snap.DataTo(&d); err != nil {
		return slackDoc{}, wrap(op, err)
	}
	return d, nil
}

func (s *Store) GetSlackApp(ctx context.Context, botID string) (store.SlackApp, error) {
	d, err := s.slack(ctx, "get Slack app of bot "+botID, botID)
	if err != nil {
		return store.SlackApp{}, err
	}
	return store.SlackApp{
		TeamID: d.TeamID, TeamName: d.TeamName, TeamDomain: d.TeamDomain,
		BotUserID: d.BotUserID, BotUserName: d.BotUserName, AppID: d.AppID, UpdatedAt: d.UpdatedAt,
		AppTokenSet: len(d.AppToken) > 0, SigningSecretSet: len(d.SigningSecret) > 0,
	}, nil
}

func (s *Store) GetSlackTokens(ctx context.Context, botID string) (store.SlackTokens, error) {
	op := "get Slack tokens of bot " + botID
	if s.key == nil {
		return store.SlackTokens{}, fmt.Errorf("store: %s: %w", op, store.ErrNoKey)
	}
	d, err := s.slack(ctx, op, botID)
	if err != nil {
		return store.SlackTokens{}, err
	}
	b, err := s.key.Open(d.BotToken, store.TokenAAD(botID, store.FieldBotToken))
	if err != nil {
		return store.SlackTokens{}, fmt.Errorf("store: open Slack bot token of bot %s: %w", botID, err)
	}
	a, err := s.openOptional(d.AppToken, botID, store.FieldAppToken)
	if err != nil {
		return store.SlackTokens{}, fmt.Errorf("store: open Slack app token of bot %s: %w", botID, err)
	}
	sec, err := s.openOptional(d.SigningSecret, botID, store.FieldSigningSecret)
	if err != nil {
		return store.SlackTokens{}, fmt.Errorf("store: open Slack signing secret of bot %s: %w", botID, err)
	}
	return store.SlackTokens{BotToken: string(b), AppToken: a, SigningSecret: sec}, nil
}

func (s *Store) sealOptional(v, botID, field string) []byte {
	if v == "" {
		return nil
	}
	return s.key.Seal([]byte(v), store.TokenAAD(botID, field))
}

func (s *Store) openOptional(sealed []byte, botID, field string) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	v, err := s.key.Open(sealed, store.TokenAAD(botID, field))
	return string(v), err
}

type settingsDoc struct {
	ThreadIdleArchiveMs int64  `firestore:"threadIdleArchiveMs"`
	DefaultModel        string `firestore:"defaultModel"`
}

func (s *Store) settingsRef() *fs.DocumentRef { return s.c.Collection(colConfig).Doc("settings") }

func (s *Store) GetSettings(ctx context.Context) (store.Settings, error) {
	snap, err := s.settingsRef().Get(ctx)
	if notFound(err) {
		return store.DefaultSettings(), nil
	}
	if err != nil {
		return store.Settings{}, wrap("get settings", err)
	}
	var d settingsDoc
	if err := snap.DataTo(&d); err != nil {
		return store.Settings{}, wrap("get settings", err)
	}
	return store.Settings{ThreadIdleArchive: time.Duration(d.ThreadIdleArchiveMs) * time.Millisecond, DefaultModel: d.DefaultModel}, nil
}

func (s *Store) SaveSettings(ctx context.Context, set store.Settings) error {
	if err := store.CheckSettings(set); err != nil {
		return fmt.Errorf("store: save settings: %w", err)
	}
	_, err := s.settingsRef().Set(ctx, settingsDoc{ThreadIdleArchiveMs: set.ThreadIdleArchive.Milliseconds(), DefaultModel: set.DefaultModel})
	return wrap("save settings", err)
}
