package auth

import (
	"context"
	"errors"
	"strings"
)

func (r *Repository) UpdateGuestProfile(ctx context.Context, id string, nickname, avatar *string) (GuestSession, error) {
	s, err := r.FindGuestSession(ctx, id)
	if err != nil {
		return s, err
	}
	if nickname != nil {
		s.Nickname = strings.TrimSpace(*nickname)
		if s.Nickname == "" || len([]rune(s.Nickname)) > 24 {
			return s, errors.New("昵称需要1至24字")
		}
	}
	if avatar != nil {
		s.AvatarURL = strings.TrimSpace(*avatar)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return s, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE guest_sessions SET nickname=?,avatar_url=? WHERE session_id=?`, s.Nickname, s.AvatarURL, id); err != nil {
		return s, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE room_players SET player_name=?,avatar_url=? WHERE session_id=?`, s.Nickname, s.AvatarURL, id); err != nil {
		return s, err
	}
	return s, tx.Commit()
}
