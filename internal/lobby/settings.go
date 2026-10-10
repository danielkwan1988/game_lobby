package lobby

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
	"github.com/o-daniel-guan/upside-down-lobby/internal/relay"
)

var ErrSettingsLocked = errors.New("请在准备阶段或本局结算后修改设置")
var ErrOccupiedSeats = errors.New("人数不能少于已入座的玩家数，请先让多出的玩家离开座位")

func roomLockIndex(id string) uint {
	var hash uint
	for _, c := range id {
		hash = hash*31 + uint(c)
	}
	return hash % 64
}

func (r *Repository) lockRoom(id string) func() {
	lock := &r.roomLocks[roomLockIndex(id)]
	lock.Lock()
	return lock.Unlock
}

type settingsRequest struct {
	Mode       string         `json:"mode"`
	MaxPlayers int            `json:"maxPlayers"`
	Config     map[string]any `json:"config"`
}

func (r *Repository) UpdateSettings(ctx context.Context, id string, owner Occupant, mode string, capacity int, config map[string]any) (Room, bool, error) {
	defer r.lockRoom(id)()
	room, err := r.Find(ctx, id)
	if err != nil {
		return Room{}, false, err
	}
	if !room.OwnedBy(owner) {
		return Room{}, false, ErrNotOwner
	}
	if room.Status != StatusWaiting && room.Status != StatusFinished {
		return Room{}, false, ErrSettingsLocked
	}
	players := []Player{}
	for _, p := range room.Players {
		if !p.IsSpectator {
			players = append(players, p)
		}
	}
	if capacity < len(players) {
		return Room{}, false, fmt.Errorf("%w（当前 %d 人）", ErrOccupiedSeats, len(players))
	}
	if capacity < 1 {
		return Room{}, false, ErrRoomFull
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return Room{}, false, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Room{}, false, err
	}
	defer tx.Rollback()
	now := r.now().UTC()
	result, err := tx.ExecContext(ctx, `UPDATE rooms SET mode=?,max_players=?,config=?,status='waiting',started_at=NULL,finished_at=NULL,updated_at=?,expires_at=? WHERE id=? AND status IN ('waiting','finished')`, mode, capacity, string(raw), now, now.Add(r.idleWindow), id)
	if err != nil {
		return Room{}, false, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return Room{}, false, ErrSettingsLocked
	}
	reseat := false
	for _, p := range players {
		if p.SeatIndex >= capacity {
			reseat = true
		}
	}
	if reseat {
		sort.Slice(players, func(i, j int) bool { return players[i].SeatIndex < players[j].SeatIndex })
		var lowest int
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MIN(seat_index),0) FROM room_players WHERE room_id=?`, id).Scan(&lowest); err != nil {
			return Room{}, false, err
		}
		base := min(lowest, 0) - len(players) - 1
		for i, p := range players {
			if _, err = tx.ExecContext(ctx, `UPDATE room_players SET seat_index=? WHERE id=?`, base-i, p.ID); err != nil {
				return Room{}, false, err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE room_players SET seat_index=?-id WHERE room_id=? AND status='left' AND seat_index>=0`, base-len(players)-1, id); err != nil {
			return Room{}, false, err
		}
		for i, p := range players {
			if _, err = tx.ExecContext(ctx, `UPDATE room_players SET seat_index=? WHERE id=?`, i, p.ID); err != nil {
				return Room{}, false, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return Room{}, false, err
	}
	updated, err := r.Find(ctx, id)
	return updated, reseat, err
}

func (h *Handler) updateSettings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("roomId")
	lock := &h.lifecycle[roomLockIndex(id)]
	lock.Lock()
	defer lock.Unlock()
	identity, _ := auth.FromContext(r.Context())
	room, err := h.rooms.Find(r.Context(), id)
	if err != nil {
		httpx.Fail(w, 404, "not_found", "房间不存在")
		return
	}
	if !room.OwnedBy(occupantOf(identity)) {
		httpx.Fail(w, 403, "not_owner", "只有房主可以修改房间设置")
		return
	}
	var body settingsRequest
	if decodeJSON(r, &body) != nil {
		httpx.Fail(w, 400, "invalid_body", "请求格式错误")
		return
	}
	version, err := h.games.FindVersion(r.Context(), room.GameID, room.GameVersion)
	if err != nil {
		httpx.Fail(w, 404, "game_unavailable", "房间游戏版本不可用")
		return
	}
	mode, config, err := version.Manifest.ResolveConfig(body.Mode, body.Config)
	if err != nil {
		httpx.Fail(w, 400, "config_rejected", err.Error())
		return
	}
	capacity, err := version.Manifest.ResolveSeats(mode, body.MaxPlayers, h.cfg.Room.MaxPlayersPerRoom)
	if err != nil {
		httpx.Fail(w, 400, "seats_rejected", err.Error())
		return
	}
	updated, reseat, err := h.rooms.UpdateSettings(r.Context(), id, occupantOf(identity), mode.ID, capacity, config)
	if err != nil {
		httpx.Fail(w, 409, "settings_rejected", err.Error())
		return
	}
	h.sessions.Close(id)
	h.hub.ClearNative(id)
	h.hub.Broadcast(id, relay.Message{Type: "room-settings-updated", Room: id})
	if reseat {
		h.hub.ReconnectRoom(id)
	}
	httpx.JSON(w, 200, h.present(r, updated, identity))
}
