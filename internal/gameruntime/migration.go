package gameruntime

import (
	"context"
	"encoding/json"
	"fmt"

	p "github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
)

func (m *Manager) MigrateSessions(ctx context.Context) error {
	rows, err := m.db.QueryContext(ctx, `SELECT s.snapshot FROM game_sessions s JOIN rooms r ON r.id=s.room_id WHERE r.status IN ('playing','finished') AND r.match_seq=s.match_seq`)
	if err != nil {
		return err
	}
	pending := []struct{ GameID, Version, Engine string }{}
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var v struct {
			EngineVersion string `json:"engineVersion"`
			Options       struct {
				GameID      string     `json:"gameId"`
				GameVersion string     `json:"gameVersion"`
				Runtime     *p.Binding `json:"runtime"`
			} `json:"options"`
		}
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			rows.Close()
			return err
		}
		if v.Options.Runtime == nil {
			pending = append(pending, struct{ GameID, Version, Engine string }{v.Options.GameID, v.Options.GameVersion, v.EngineVersion})
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, v := range pending {
		if m.Configured(ctx, v.GameID, v.Version) {
			continue
		}
		var current string
		if err = m.db.QueryRowContext(ctx, `SELECT current_version FROM games WHERE id=?`, v.GameID).Scan(&current); err != nil {
			return err
		}
		b, err := m.Binding(ctx, v.GameID, current)
		if err != nil {
			return fmt.Errorf("请先导入并配置 %s 的独立服务以迁移旧对局: %w", v.GameID, err)
		}
		if b.Runtime.EngineVersion != v.Engine {
			return fmt.Errorf("%s 旧对局引擎版本不兼容", v.GameID)
		}
		b.GameVersion = v.Version
		if err = m.Register(ctx, b); err != nil {
			return err
		}
	}
	return nil
}
