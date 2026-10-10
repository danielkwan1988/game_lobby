package lobby

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/gameserver"
	"github.com/o-daniel-guan/upside-down-lobby/internal/relay"
)

func (h *Handler) nativeSession(room Room) (*gameserver.Session, error) {
	ps := []gameserver.Player{}
	hostSeat := 0
	for _, p := range room.Players {
		if p.IsOwner {
			hostSeat = p.SeatIndex
		}
		if !p.IsSpectator && p.SeatIndex >= 0 {
			ps = append(ps, gameserver.Player{Seat: p.SeatIndex, Key: p.OccupantKey, Name: p.Name, Avatar: p.Avatar})
		}
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].Seat < ps[j].Seat })
	capacity := len(ps)
	h.hub.SetNative(room.ID)
	opts := gameserver.SessionOptions{ID: room.ID, GameID: room.GameID, GameVersion: room.GameVersion, MatchSeq: int(room.MatchSeq), Capacity: capacity, HostSeat: hostSeat, Players: ps, Mode: room.Mode, Config: room.Config, AutoReady: true}
	opts.MaxPlayers = room.MaxPlayers
	return h.sessions.Start(opts)
}

func (h *Handler) handleNative(ctx context.Context, roomID string, member *relay.Member, msg relay.Message) bool {
	reject := func(err error) {
		h.hub.SendTo(roomID, member.Key, relay.Message{Type: relay.TypeError, Code: "action_rejected", Error: err.Error(), ActionID: msg.ActionID})
	}
	switch msg.Type {
	case relay.TypeState, relay.TypeGameOver:
		reject(errors.New("规则与战绩由 Go 服务器计算，客户端不能提交状态或结算"))
		return true
	case relay.TypeHello, relay.TypeResync:
		if s := h.sessions.Get(roomID); s != nil {
			h.broadcastSessionStates(s)
		}
		return true
	case relay.TypeAction:
		s := h.sessions.Get(roomID)
		if s == nil {
			reject(errors.New("服务器尚未创建对局，请由房主在大厅开始游戏"))
			return true
		}
		if member.IsSpectator || !s.Owns(member.Seat, member.Key) {
			reject(errors.New("你不是本局的玩家"))
			return true
		}
		raw := msg.Action
		if len(raw) == 0 {
			raw = msg.Payload
		}
		var a gameserver.Action
		if err := json.Unmarshal(raw, &a); err != nil {
			reject(errors.New("操作格式错误"))
			return true
		}
		if e, ok := a["event"].(map[string]any); ok {
			a = e
		}
		revision, err := s.Execute(member.Seat, a, msg.ActionID, msg.ExpectedRevision, time.Now())
		if err != nil {
			reject(err)
			h.broadcastSessionStates(s)
			return true
		}
		h.hub.SendTo(roomID, member.Key, relay.Message{Type: "action-ack", ActionID: msg.ActionID, Revision: revision})
		h.broadcastSessionStates(s)
		return true
	}
	return false
}

func (h *Handler) isServiceRoom(ctx context.Context, room Room) bool {
	if h.sessions.Get(room.ID) != nil {
		return true
	}
	if h.sessions.Configured(ctx, room.GameID, room.GameVersion) {
		return true
	}
	version, err := h.games.FindVersion(ctx, room.GameID, room.GameVersion)
	return err == nil && version.Manifest.Runtime != nil
}
