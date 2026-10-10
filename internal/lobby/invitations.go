package lobby

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
)

func (r *Repository) Invite(ctx context.Context, roomID string, sender uint64, receivers []uint64) error {
	if len(receivers) == 0 || len(receivers) > 50 {
		return errors.New("请选择1至50位好友")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `UPDATE rooms SET updated_at=updated_at WHERE id=?`, roomID)
	if err != nil {
		return err
	}
	var n int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM rooms WHERE id=? AND status='waiting'`, roomID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotWaiting
	}
	var member int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM room_players WHERE room_id=? AND user_id=? AND is_spectator=0 AND status<>'left'`, roomID, sender).Scan(&member); err != nil {
		return err
	}
	if member != 1 {
		return errors.New("只有房间内的玩家可以邀请好友")
	}
	var roomName, who string
	var seq int
	if err = tx.QueryRowContext(ctx, `SELECT name,match_seq FROM rooms WHERE id=?`, roomID).Scan(&roomName, &seq); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(nickname,''),username,'') FROM users WHERE id=?`, sender).Scan(&who); err != nil {
		return err
	}
	seen := map[uint64]bool{}
	for _, receiver := range receivers {
		if seen[receiver] {
			continue
		}
		seen[receiver] = true
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM friendships WHERE status='accepted' AND ((requester_id=? AND addressee_id=?) OR (requester_id=? AND addressee_id=?))`, sender, receiver, receiver, sender).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return errors.New("只能邀请自己的好友")
		}
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM room_invitations WHERE room_id=? AND sender_id=? AND receiver_id=? AND match_seq=? AND status='pending'`, roomID, sender, receiver, seq).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		id := uuid.NewString()
		if _, err = tx.ExecContext(ctx, `INSERT INTO room_invitations (id,room_id,sender_id,receiver_id,match_seq,status) VALUES (?,?,?,?,?,'pending')`, id, roomID, sender, receiver, seq); err != nil {
			return err
		}
		if _, err = message.Insert(ctx, tx, sender, &receiver, message.TypeRoomInvitation, "邀请游戏", who+" 邀请你加入房间「"+roomName+"」。", id, "pending", map[string]any{"invitationId": id, "roomId": roomID, "roomName": roomName}); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE rooms SET expires_at=?,updated_at=? WHERE id=?`, r.now().UTC().Add(r.idleWindow), r.now().UTC(), roomID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) AcceptInvitation(ctx context.Context, id string, occupant Occupant) (Room, error) {
	if occupant.UserID == nil {
		return Room{}, errors.New("请先登录")
	}
	var roomID, state string
	var seq int
	var sender uint64
	if err := r.db.QueryRowContext(ctx, `SELECT room_id,status,match_seq,sender_id FROM room_invitations WHERE id=? AND receiver_id=?`, id, *occupant.UserID).Scan(&roomID, &state, &seq, &sender); err != nil {
		return Room{}, errors.New("邀请不存在或不属于你")
	}
	if state == "accepted" {
		return r.Find(ctx, roomID)
	}
	if state != "pending" {
		return Room{}, errors.New("邀请已失效")
	}
	defer r.lockRoom(roomID)()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Room{}, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `UPDATE rooms SET updated_at=updated_at WHERE id=?`, roomID)
	if err != nil {
		return Room{}, err
	}
	var n int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM rooms WHERE id=? AND status='waiting' AND match_seq=? AND expires_at>?`, roomID, seq, r.now().UTC()).Scan(&n); err != nil {
		return Room{}, err
	}
	if n != 1 {
		return Room{}, errors.New("房间已开始、重开或销毁，邀请已失效")
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM friendships WHERE status='accepted' AND ((requester_id=? AND addressee_id=?) OR (requester_id=? AND addressee_id=?))`, sender, *occupant.UserID, *occupant.UserID, sender).Scan(&count); err != nil {
		return Room{}, err
	}
	if count == 0 {
		return Room{}, errors.New("邀请者已不是你的好友")
	}
	var existing int
	err = tx.QueryRowContext(ctx, `SELECT seat_index FROM room_players WHERE room_id=? AND occupant_key=? AND is_spectator=0 AND status<>'left'`, roomID, occupant.Key).Scan(&existing)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Room{}, err
	}
	if errors.Is(err, sql.ErrNoRows) {
		var capacity int
		if err = tx.QueryRowContext(ctx, `SELECT max_players FROM rooms WHERE id=?`, roomID).Scan(&capacity); err != nil {
			return Room{}, err
		}
		rows, e := tx.QueryContext(ctx, `SELECT seat_index FROM room_players WHERE room_id=? AND status<>'left' AND is_spectator=0`, roomID)
		if e != nil {
			return Room{}, e
		}
		taken := map[int]bool{}
		for rows.Next() {
			var seat int
			if err = rows.Scan(&seat); err != nil {
				rows.Close()
				return Room{}, err
			}
			taken[seat] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return Room{}, err
		}
		seat := -1
		for i := 0; i < capacity; i++ {
			if !taken[i] {
				seat = i
				break
			}
		}
		if seat < 0 {
			return Room{}, ErrRoomFull
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM room_players WHERE room_id=? AND occupant_key=?`, roomID, occupant.Key); err != nil {
			return Room{}, err
		}
		var lowest sql.NullInt64
		if err = tx.QueryRowContext(ctx, `SELECT MIN(seat_index) FROM room_players WHERE room_id=?`, roomID).Scan(&lowest); err != nil {
			return Room{}, err
		}
		free := min(-1, int(lowest.Int64)-1)
		if _, err = tx.ExecContext(ctx, `UPDATE room_players SET seat_index=? WHERE room_id=? AND seat_index=? AND status='left'`, free, roomID, seat); err != nil {
			return Room{}, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO room_players (room_id,occupant_key,user_id,seat_index,player_name,avatar_url,is_guest,is_spectator,status) VALUES (?,?,?,?,?,?,0,0,'waiting')`, roomID, occupant.Key, *occupant.UserID, seat, occupant.Name, occupant.Avatar); err != nil {
			return Room{}, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE room_invitations SET status='accepted' WHERE id=?`, id); err != nil {
		return Room{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE messages SET action_status='accepted',status='read',read_at=? WHERE reference_id=? AND receiver_id=? AND category='room_invitation'`, time.Now().UTC(), id, *occupant.UserID); err != nil {
		return Room{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE rooms SET current_players=(SELECT COUNT(*) FROM room_players WHERE room_id=? AND is_spectator=0 AND status<>'left'),expires_at=?,updated_at=? WHERE id=?`, roomID, r.now().UTC().Add(r.idleWindow), r.now().UTC(), roomID); err != nil {
		return Room{}, err
	}
	if err = tx.Commit(); err != nil {
		return Room{}, err
	}
	return r.Find(ctx, roomID)
}

func (h *Handler) invite(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	var body struct {
		UserIDs []uint64 `json:"userIds"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&body) != nil {
		httpx.Fail(w, 400, "invalid_body", "请求格式错误")
		return
	}
	if err := h.rooms.Invite(r.Context(), r.PathValue("roomId"), me.UserID(), body.UserIDs); err != nil {
		httpx.Fail(w, 409, "invite_failed", err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]bool{"success": true})
}
func (h *Handler) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	me, _ := auth.FromContext(r.Context())
	room, err := h.rooms.AcceptInvitation(r.Context(), r.PathValue("invitationId"), occupantOf(me))
	if err != nil {
		httpx.Fail(w, 409, "invite_join_failed", err.Error())
		return
	}
	httpx.JSON(w, 200, h.present(r, room, me))
}
