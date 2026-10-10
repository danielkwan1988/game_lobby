package lobby

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/game"
	"github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
	"github.com/o-daniel-guan/upside-down-lobby/internal/gameserver"
	"github.com/o-daniel-guan/upside-down-lobby/internal/httpx"
	"github.com/o-daniel-guan/upside-down-lobby/internal/relay"
)

type Handler struct {
	lifecycle  [64]sync.Mutex
	rooms      *Repository
	games      *game.Repository
	hub        *relay.Hub
	cfg        config.Config
	logger     *slog.Logger
	upgrader   *websocket.Upgrader
	sessions   *gameserver.Manager
	socketMu   sync.Mutex
	socketWG   sync.WaitGroup
	sockets    map[*websocket.Conn]struct{}
	stopping   bool
	restoreErr error
}

func NewHandler(rooms *Repository, games *game.Repository, hub *relay.Hub, cfg config.Config, logger *slog.Logger, providers ...gameprotocol.Provider) *Handler {
	h := &Handler{
		rooms:    rooms,
		games:    games,
		hub:      hub,
		cfg:      cfg,
		logger:   logger,
		upgrader: relay.Upgrader(cfg.Security.AllowedOrigins),
		sessions: gameserver.NewManager(),
		sockets:  map[*websocket.Conn]struct{}{},
	}
	h.sessions.SetDB(rooms.db)
	if len(providers) > 0 {
		h.sessions.SetProvider(providers[0])
	}
	if err := h.sessions.Load(); err != nil {
		h.restoreErr = err
		logger.Error("restore native sessions failed", slog.String("error", err.Error()))
	}
	return h
}

func (h *Handler) StartupError() error { return h.restoreErr }
func (h *Handler) Shutdown() {
	h.socketMu.Lock()
	h.stopping = true
	for c := range h.sockets {
		_ = c.Close()
	}
	h.socketMu.Unlock()
	h.socketWG.Wait()
}

// Sessions 暴露会话管理器（测试与诊断用）。
func (h *Handler) Sessions() *gameserver.Manager { return h.sessions }

// TickSessions 由服务器定时器驱动：推进全部服务器权威会话并广播变化。
func (h *Handler) TickSessions(now time.Time) {
	for _, session := range h.sessions.TickAll(now) {
		h.broadcastSessionStates(session)
	}
}

// broadcastSessionStates 构造按席位视图并经中继下发。
func (h *Handler) broadcastSessionStates(session *gameserver.Session) {
	states, meta := session.Frames(time.Now())
	if len(states) == 0 {
		h.hub.Broadcast(session.RoomID(), relay.Message{Type: relay.TypeError, Code: "game_service_unavailable", Error: "游戏服务暂时不可用，请稍后重试或联系管理员"})
		return
	}
	h.hub.BroadcastStates(session.RoomID(), states, meta)
	settled, err := session.Settle(func(result map[string]any, seq int) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.hub.RecordNative(ctx, session.RoomID(), result, seq); err != nil {
			return err
		}
		_, err := h.rooms.db.ExecContext(ctx, `UPDATE rooms SET status='finished',finished_at=? WHERE id=? AND match_seq=? AND status='playing'`, time.Now().UTC(), session.RoomID(), seq)
		return err
	})
	if err != nil {
		h.logger.Error("native settlement failed", slog.String("room", session.RoomID()), slog.String("error", err.Error()))
	}
	if settled {
		h.hub.Broadcast(session.RoomID(), relay.Message{Type: relay.TypeRecorded, Room: session.RoomID(), Note: "本局战绩已记录"})
	}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/rooms/{roomId}/invitations", auth.RequireUser(h.invite))
	mux.HandleFunc("POST /api/invitations/{invitationId}/accept", auth.RequireUser(h.acceptInvitation))
	mux.HandleFunc("GET /api/rooms", h.list)
	mux.HandleFunc("POST /api/rooms", auth.RequireAny(h.create))
	mux.HandleFunc("GET /api/rooms/mine", auth.RequireAny(h.mine))
	mux.HandleFunc("GET /api/rooms/by-code/{code}", h.byCode)
	mux.HandleFunc("GET /api/rooms/{roomId}", h.detail)
	mux.HandleFunc("PUT /api/rooms/{roomId}/settings", auth.RequireAny(h.updateSettings))
	mux.HandleFunc("POST /api/rooms/{roomId}/join", auth.RequireAny(h.join))
	mux.HandleFunc("POST /api/rooms/{roomId}/leave", auth.RequireAny(h.leave))
	mux.HandleFunc("POST /api/rooms/{roomId}/start", auth.RequireAny(h.start))
	mux.HandleFunc("POST /api/rooms/{roomId}/restart", auth.RequireAny(h.restart))
	mux.HandleFunc("DELETE /api/rooms/{roomId}", auth.RequireAny(h.destroy))
	mux.HandleFunc("GET /ws/relay", h.relaySocket)
}

// occupantOf converts an authenticated identity into a seat owner. The
// occupant key is always non-null so the unique seat index actually works.
func occupantOf(identity auth.Identity) Occupant {
	occupant := Occupant{
		Key:     identity.OccupantKey(),
		Name:    identity.DisplayName(),
		Avatar:  identity.Avatar(),
		IsGuest: identity.IsGuest,
	}
	if identity.IsGuest {
		session := identity.SessionID()
		occupant.SessionID = &session
	} else {
		userID := identity.UserID()
		occupant.UserID = &userID
	}
	return occupant
}

type createRequest struct {
	GameID     string         `json:"gameId"`
	Mode       string         `json:"mode"`
	Name       string         `json:"name"`
	Password   string         `json:"password"`
	MaxPlayers int            `json:"maxPlayers"`
	Config     map[string]any `json:"config"`
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	var body createRequest
	if err := decodeJSON(r, &body); err != nil {
		httpx.Fail(w, http.StatusBadRequest, "invalid_body", "请求格式错误")
		return
	}

	current, err := h.games.CurrentVersion(r.Context(), body.GameID)
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "game_unavailable", "该游戏暂未上架")
		return
	}
	target, err := h.games.FindGame(r.Context(), body.GameID)
	if err != nil || target.Status != game.StatusPublished {
		httpx.Fail(w, http.StatusConflict, "game_unavailable", "该游戏当前不可创建房间")
		return
	}

	// The game declares what is configurable; the lobby enforces it.
	mode, resolved, err := current.Manifest.ResolveConfig(body.Mode, body.Config)
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "config_rejected", err.Error())
		return
	}
	seats, err := current.Manifest.ResolveSeats(mode, body.MaxPlayers, h.cfg.Room.MaxPlayersPerRoom)
	if err != nil {
		httpx.Fail(w, http.StatusBadRequest, "seats_rejected", err.Error())
		return
	}

	room, err := h.rooms.Create(r.Context(), CreateRequest{
		GameID:      body.GameID,
		GameVersion: current.Version,
		Name:        body.Name,
		Mode:        mode.ID,
		Password:    body.Password,
		MaxPlayers:  seats,
		Config:      resolved,
		Owner:       occupantOf(identity),
	})
	if err == nil {
		h.logger.Info("room created", slog.String("room", room.ID), slog.Int("max", seats))
	}
	if err != nil {
		if errors.Is(err, ErrTooManyRooms) {
			httpx.Fail(w, http.StatusConflict, "too_many_rooms", err.Error())
			return
		}
		httpx.Fail(w, http.StatusInternalServerError, "create_failed", "房间创建失败")
		return
	}
	httpx.JSON(w, http.StatusOK, h.present(r, room, identity))
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	status := Status(r.URL.Query().Get("status"))
	if status == "" {
		status = StatusWaiting
	}
	total, rooms, err := h.rooms.List(r.Context(), r.URL.Query().Get("gameId"), status,
		intQuery(r, "page", 1), intQuery(r, "pageSize", 20))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "list_failed", "房间列表读取失败")
		return
	}
	identity, _ := auth.FromContext(r.Context())
	items := make([]map[string]any, 0, len(rooms))
	for _, room := range rooms {
		items = append(items, h.present(r, room, identity))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"total": total, "rooms": items})
}

func (h *Handler) mine(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	rooms, err := h.rooms.ListOwned(r.Context(), occupantOf(identity))
	if err != nil {
		httpx.Fail(w, http.StatusInternalServerError, "list_failed", "房间列表读取失败")
		return
	}
	items := make([]map[string]any, 0, len(rooms))
	for _, room := range rooms {
		items = append(items, h.present(r, room, identity))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"rooms": items})
}

func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	room, ok := h.lookup(w, r)
	if !ok {
		return
	}
	identity, _ := auth.FromContext(r.Context())
	httpx.JSON(w, http.StatusOK, h.present(r, room, identity))
}

func (h *Handler) byCode(w http.ResponseWriter, r *http.Request) {
	room, err := h.rooms.FindByCode(r.Context(), r.PathValue("code"))
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "not_found", "房间不存在或已解散")
		return
	}
	identity, _ := auth.FromContext(r.Context())
	httpx.JSON(w, http.StatusOK, h.present(r, room, identity))
}

type joinRequest struct {
	Password  string `json:"password"`
	Spectator bool   `json:"spectator"`
}

func (h *Handler) join(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	var body joinRequest
	_ = decodeJSON(r, &body)

	room, err := h.rooms.Join(r.Context(), r.PathValue("roomId"), occupantOf(identity), body.Password, true)
	switch {
	case errors.Is(err, ErrRoomNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "房间不存在")
	case errors.Is(err, ErrRoomClosed):
		httpx.Fail(w, http.StatusConflict, "room_closed", "房间已解散")
	case errors.Is(err, ErrWrongPassword):
		httpx.Fail(w, http.StatusForbidden, "wrong_password", "房间密码不正确")
	case errors.Is(err, ErrRoomFull):
		httpx.Fail(w, http.StatusConflict, "room_full", "房间已满")
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "join_failed", "加入房间失败")
	default:
		h.hub.Broadcast(room.ID, relay.Message{Type: relay.TypeNote, Room: room.ID,
			Note: identity.DisplayName() + " 加入了房间"})
		httpx.JSON(w, http.StatusOK, h.present(r, room, identity))
	}
}

func (h *Handler) leave(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.FromContext(r.Context())
	occupant := occupantOf(identity)
	room, err := h.rooms.Leave(r.Context(), r.PathValue("roomId"), occupant)
	if err != nil {
		if errors.Is(err, ErrRoomNotFound) {
			httpx.Fail(w, http.StatusNotFound, "not_found", "房间不存在")
			return
		}
		httpx.Fail(w, http.StatusInternalServerError, "leave_failed", "离开房间失败")
		return
	}
	h.hub.Leave(room.ID, occupant.Key)
	httpx.JSON(w, http.StatusOK, map[string]any{"success": true, "room": h.present(r, room, identity)})
}

func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	lock := &h.lifecycle[roomLockIndex(r.PathValue("roomId"))]
	lock.Lock()
	defer lock.Unlock()
	identity, _ := auth.FromContext(r.Context())
	roomID := r.PathValue("roomId")

	room, err := h.rooms.Find(r.Context(), roomID)
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "not_found", "房间不存在")
		return
	}
	minPlayers := 2
	if current, err := h.games.FindVersion(r.Context(), room.GameID, room.GameVersion); err == nil {
		if mode, ok := current.Manifest.Mode(room.Mode); ok && mode.MinPlayers > 0 {
			minPlayers = mode.MinPlayers
		}
	}

	started, err := h.rooms.Start(r.Context(), roomID, occupantOf(identity), minPlayers)
	switch {
	case errors.Is(err, ErrNotOwner):
		httpx.Fail(w, http.StatusForbidden, "not_owner", "只有房主可以开始游戏")
	case errors.Is(err, ErrNotEnoughPlayer):
		httpx.Fail(w, http.StatusConflict, "not_enough_players", err.Error())
	case errors.Is(err, ErrNotWaiting):
		httpx.Fail(w, http.StatusConflict, "not_waiting", "房间状态不允许开始游戏")
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "start_failed", "开始游戏失败")
	default:
		if h.isServiceRoom(r.Context(), started) {
			s, err := h.nativeSession(started)
			if err != nil {
				_, _ = h.rooms.Restart(r.Context(), roomID, occupantOf(identity))
				httpx.Fail(w, http.StatusInternalServerError, "engine_start_failed", err.Error())
				return
			}
			h.broadcastSessionStates(s)
		}
		_ = h.rooms.Touch(r.Context(), started.ID)
		_ = h.games.IncrementPlayCount(r.Context(), started.GameID)
		payload := h.present(r, started, identity)
		h.hub.Broadcast(started.ID, relay.Message{Type: relay.TypeNote, Room: started.ID, Note: "战局开始"})
		httpx.JSON(w, http.StatusOK, payload)
	}
}

func (h *Handler) restart(w http.ResponseWriter, r *http.Request) {
	lock := &h.lifecycle[roomLockIndex(r.PathValue("roomId"))]
	lock.Lock()
	defer lock.Unlock()
	identity, _ := auth.FromContext(r.Context())
	room, err := h.rooms.Restart(r.Context(), r.PathValue("roomId"), occupantOf(identity))
	switch {
	case errors.Is(err, ErrRoomNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "房间不存在")
	case errors.Is(err, ErrNotOwner):
		httpx.Fail(w, http.StatusForbidden, "not_owner", "只有房主可以重开")
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "restart_failed", "重开失败")
	default:
		h.sessions.Close(room.ID)
		h.hub.ClearNative(room.ID)
		h.hub.Broadcast(room.ID, relay.Message{Type: relay.TypeNote, Room: room.ID, Note: "房主已重开一局"})
		httpx.JSON(w, http.StatusOK, h.present(r, room, identity))
	}
}

func (h *Handler) destroy(w http.ResponseWriter, r *http.Request) {
	lock := &h.lifecycle[roomLockIndex(r.PathValue("roomId"))]
	lock.Lock()
	defer lock.Unlock()
	identity, _ := auth.FromContext(r.Context())
	roomID := r.PathValue("roomId")
	err := h.rooms.Destroy(r.Context(), roomID, occupantOf(identity), "manual")
	switch {
	case errors.Is(err, ErrRoomNotFound):
		httpx.Fail(w, http.StatusNotFound, "not_found", "房间不存在")
	case errors.Is(err, ErrNotOwner):
		httpx.Fail(w, http.StatusForbidden, "not_owner", "只有房主可以解散房间")
	case err != nil:
		httpx.Fail(w, http.StatusInternalServerError, "destroy_failed", "解散失败")
	default:
		h.hub.CloseRoom(roomID, "房主已解散房间")
		h.sessions.Close(roomID)
		httpx.JSON(w, http.StatusOK, map[string]bool{"success": true})
	}
}

// relaySocket upgrades to the shared relay. One endpoint serves every game and
// every room, replacing the port-per-room scheme that could not sit behind a
// single reverse proxy.
func (h *Handler) relaySocket(w http.ResponseWriter, r *http.Request) {
	identity, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.Fail(w, http.StatusUnauthorized, "unauthorized", "请先登录或以游客身份进入")
		return
	}
	roomID := r.URL.Query().Get("room")
	if roomID == "" {
		httpx.Fail(w, http.StatusBadRequest, "room_required", "缺少 room 参数")
		return
	}
	room, err := h.rooms.Find(r.Context(), roomID)
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "not_found", "房间不存在")
		return
	}
	if room.Status == StatusDestroyed {
		httpx.Fail(w, http.StatusConflict, "room_closed", "房间已解散")
		return
	}

	occupant := occupantOf(identity)
	var seat = -1
	var spectator = true
	for _, player := range room.Players {
		if player.OccupantKey == occupant.Key {
			seat = player.SeatIndex
			spectator = player.IsSpectator
			break
		}
	}
	if seat == -1 && !spectator {
		httpx.Fail(w, http.StatusForbidden, "not_in_room", "请先加入房间")
		return
	}
	if seat == -1 {
		// 先尝试 RejoinSeat（左席离席后重连，恢复原席位）
		rejoined, joinErr := h.rooms.RejoinSeat(r.Context(), roomID, occupant.Key)
		if joinErr == nil {
			for _, player := range rejoined.Players {
				if player.OccupantKey == occupant.Key {
					seat = player.SeatIndex
					spectator = player.IsSpectator
				}
			}
		}
	}
	// JoinSeat 失败或非重连 -> 普通入房（可能被分配观战席位）
	if seat == -1 {
		joined, err := h.rooms.Join(r.Context(), roomID, occupant, r.URL.Query().Get("password"), true)
		if err != nil {
			httpx.Fail(w, http.StatusForbidden, "not_in_room", "请先加入房间")
			return
		}
		for _, player := range joined.Players {
			if player.OccupantKey == occupant.Key {
				seat = player.SeatIndex
				spectator = player.IsSpectator
			}
		}
	}

	socket, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.logger.Warn("relay upgrade failed", slog.String("error", err.Error()))
		return
	}
	h.socketMu.Lock()
	if h.stopping {
		h.socketMu.Unlock()
		_ = socket.Close()
		return
	}
	h.sockets[socket] = struct{}{}
	h.socketWG.Add(1)
	h.socketMu.Unlock()
	defer func() { h.socketMu.Lock(); delete(h.sockets, socket); h.socketMu.Unlock(); h.socketWG.Done() }()

	unlockRoom := h.rooms.lockRoom(roomID)
	room, err = h.rooms.Find(r.Context(), roomID)
	if err != nil || room.Status == StatusDestroyed {
		unlockRoom()
		_ = socket.Close()
		return
	}
	found := false
	for _, player := range room.Players {
		if player.OccupantKey == occupant.Key {
			seat, spectator, found = player.SeatIndex, player.IsSpectator, true
			break
		}
	}
	if !found {
		unlockRoom()
		_ = socket.Close()
		return
	}
	hostSeat := 0
	for _, player := range room.Players {
		if player.IsOwner {
			hostSeat = player.SeatIndex
			break
		}
	}

	conn := relay.NewSocketConn(socket)
	member := relay.NewMember(occupant.Key, seat, occupant.Name, occupant.Avatar,
		occupant.IsGuest, spectator, conn)
	if h.isServiceRoom(r.Context(), room) {
		h.hub.SetNative(roomID)
	}
	if err := h.hub.Join(roomID, member, hostSeat); err != nil {
		unlockRoom()
		_ = conn.WriteJSON(relay.Message{Type: relay.TypeError, Code: "join_failed", Error: err.Error()})
		socket.Close()
		return
	}
	unlockRoom()
	_ = h.rooms.MarkConnection(r.Context(), roomID, occupant.Key, "playing")
	if s := h.sessions.Get(roomID); s != nil {
		h.broadcastSessionStates(s)
	}

	done := make(chan struct{})
	go relay.Keepalive(socket, done)

	defer func() {
		close(done)
		if h.hub.LeaveMember(roomID, member) {
			_ = h.rooms.MarkConnection(r.Context(), roomID, occupant.Key, "disconnected")
		}
		socket.Close()
	}()

	for {
		var message relay.Message
		if err := conn.ReadJSON(&message); err != nil {
			return
		}
		if h.isServiceRoom(r.Context(), room) && h.handleNative(r.Context(), roomID, member, message) {
			continue
		}
		if err := h.hub.Dispatch(r.Context(), roomID, member, message); err != nil {
			if errors.Is(err, relay.ErrRoomGone) {
				return
			}
			h.logger.Debug("relay dispatch failed",
				slog.String("room", roomID), slog.String("error", err.Error()))
		} else if !member.IsSpectator && (message.Type == relay.TypeChat || message.Type == relay.TypeAction) {
			_ = h.rooms.Touch(r.Context(), roomID)
		}
		if message.Type == relay.TypeGameOver && !h.isServiceRoom(r.Context(), room) {
			if _, err := h.rooms.Finish(r.Context(), roomID); err != nil {
				h.logger.Warn("finish room failed", slog.String("error", err.Error()))
			}
		}
	}
}

func (h *Handler) lookup(w http.ResponseWriter, r *http.Request) (Room, bool) {
	room, err := h.rooms.Find(r.Context(), r.PathValue("roomId"))
	if err != nil {
		httpx.Fail(w, http.StatusNotFound, "not_found", "房间不存在")
		return Room{}, false
	}
	return room, true
}

// present hides internals (password hashes, guest session ids) and adds the
// viewer-specific flags the UI needs.
func (h *Handler) present(r *http.Request, room Room, identity auth.Identity) map[string]any {
	occupant := occupantOf(identity)
	isOwner := room.OwnedBy(occupant)
	seated := false
	spectating := false
	seat := -1
	for _, player := range room.Players {
		if player.OccupantKey == occupant.Key {
			seated = true
			spectating = player.IsSpectator
			seat = player.SeatIndex
			break
		}
	}

	payload := map[string]any{
		"id":             room.ID,
		"code":           room.Code,
		"gameId":         room.GameID,
		"gameVersion":    room.GameVersion,
		"name":           room.Name,
		"ownerName":      room.OwnerName,
		"ownerIsGuest":   room.OwnerIsGuest,
		"status":         room.Status,
		"mode":           room.Mode,
		"hasPassword":    room.HasPassword,
		"maxPlayers":     room.MaxPlayers,
		"currentPlayers": room.CurrentPlayers,
		"config":         room.Config,
		"players":        room.Players,
		"createdAt":      room.CreatedAt,
		"expiresAt":      room.ExpiresAt,
		"online":         h.hub.Occupancy(room.ID),
		"viewer": map[string]any{
			"seat":         seat,
			"occupantKey":  occupant.Key,
			"isOwner":      isOwner,
			"isSeated":     seated,
			"isSpectating": spectating,
			"canStart":     isOwner && (room.Status == StatusWaiting || room.Status == StatusFinished),
			"canDestroy":   isOwner,
			"canRestart":   isOwner && room.Status == StatusFinished,
		},
	}
	if current, err := h.games.FindVersion(r.Context(), room.GameID, room.GameVersion); err == nil {
		payload["modes"] = current.Manifest.Modes
		payload["gameName"] = current.Manifest.Name
		payload["gameNameEn"] = current.Manifest.NameEn
		if room.Status == StatusPlaying || room.Status == StatusFinished {
			payload["entryUrl"] = "/games/" + room.GameID + "/" + current.Version + "/" + current.Entry
			// 服务器权威能力：游戏包含 server/engine.cjs 时前端走瘦客户端模式
			if h.isServiceRoom(r.Context(), room) {
				payload["serverEngine"] = true
			}
		}
	}
	return payload
}

func decodeJSON(r *http.Request, target any) error {
	if r.Body == nil {
		return errors.New("empty body")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func intQuery(r *http.Request, key string, fallback int) int {
	if value := strings.TrimSpace(r.URL.Query().Get(key)); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			return parsed
		}
	}
	return fallback
}
