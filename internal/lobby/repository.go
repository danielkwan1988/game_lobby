package lobby

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrRoomNotFound    = errors.New("room not found")
	ErrRoomFull        = errors.New("room is full")
	ErrRoomClosed      = errors.New("room is no longer joinable")
	ErrWrongPassword   = errors.New("room password is incorrect")
	ErrNotOwner        = errors.New("only the room owner may do that")
	ErrAlreadyJoined   = errors.New("already seated in this room")
	ErrTooManyRooms    = errors.New("room quota exhausted")
	ErrNotWaiting      = errors.New("room is not in the waiting state")
	ErrNotEnoughPlayer = errors.New("not enough players to start")
	ErrSeatTaken       = errors.New("seat already taken")
)

const codeAlphabet = "ACDEFGHJKLMNPQRTUVWXY34679"

type Status string

const (
	StatusWaiting   Status = "waiting"
	StatusPlaying   Status = "playing"
	StatusFinished  Status = "finished"
	StatusDestroyed Status = "destroyed"
)

// Occupant identifies whoever holds a seat: a registered user or a guest.
type Occupant struct {
	Key       string
	UserID    *uint64
	SessionID *string
	Name      string
	Avatar    string
	IsGuest   bool
}

type Player struct {
	ID          uint64  `json:"id"`
	OccupantKey string  `json:"occupantKey"`
	UserID      *uint64 `json:"userId"`
	SeatIndex   int     `json:"seatIndex"`
	Name        string  `json:"name"`
	Avatar      string  `json:"avatar"`
	Team        string  `json:"team"`
	IsGuest     bool    `json:"isGuest"`
	IsSpectator bool    `json:"isSpectator"`
	Status      string  `json:"status"`
	IsOwner     bool    `json:"isOwner"`
}

type Room struct {
	ID             string         `json:"id"`
	Code           string         `json:"code"`
	GameID         string         `json:"gameId"`
	GameVersion    string         `json:"gameVersion"`
	Name           string         `json:"name"`
	OwnerID        *uint64        `json:"ownerId"`
	OwnerSessionID *string        `json:"-"`
	OwnerName      string         `json:"ownerName"`
	OwnerIsGuest   bool           `json:"ownerIsGuest"`
	Status         Status         `json:"status"`
	Mode           string         `json:"mode"`
	HasPassword    bool           `json:"hasPassword"`
	MaxPlayers     int            `json:"maxPlayers"`
	CurrentPlayers int            `json:"currentPlayers"`
	Config         map[string]any `json:"config"`
	Players        []Player       `json:"players"`
	MatchSeq       int            `json:"matchSeq"`
	StartedAt      *time.Time     `json:"startedAt"`
	FinishedAt     *time.Time     `json:"finishedAt"`
	CreatedAt      time.Time      `json:"createdAt"`
	UpdatedAt      time.Time      `json:"updatedAt"`
	ExpiresAt      *time.Time     `json:"expiresAt"`
}

// OwnedBy reports whether the occupant owns this room. Guest owners are matched
// on their session id because owner_id stays NULL for them.
func (r Room) OwnedBy(occupant Occupant) bool {
	if occupant.IsGuest {
		return r.OwnerSessionID != nil && occupant.SessionID != nil && *r.OwnerSessionID == *occupant.SessionID
	}
	return r.OwnerID != nil && occupant.UserID != nil && *r.OwnerID == *occupant.UserID
}

type CreateRequest struct {
	GameID      string
	GameVersion string
	Name        string
	Mode        string
	Password    string
	MaxPlayers  int
	Config      map[string]any
	Owner       Occupant
}

type Repository struct {
	roomLocks  [64]sync.Mutex
	db         *sql.DB
	idleWindow time.Duration
	maxRooms   int
	bcryptCost int
	now        func() time.Time
}

func NewRepository(db *sql.DB, idleHours, maxRoomsPerUser, bcryptCost int) *Repository {
	if idleHours <= 0 {
		idleHours = 24
	}
	if maxRoomsPerUser <= 0 {
		maxRoomsPerUser = 10
	}
	if bcryptCost < bcrypt.MinCost || bcryptCost > bcrypt.MaxCost {
		bcryptCost = 10
	}
	return &Repository{
		db:         db,
		idleWindow: time.Duration(min(idleHours, 24)) * time.Hour,
		maxRooms:   maxRoomsPerUser,
		bcryptCost: bcryptCost,
		now:        time.Now,
	}
}

func (r *Repository) Create(ctx context.Context, request CreateRequest) (Room, error) {
	if err := r.assertQuota(ctx, request.Owner); err != nil {
		return Room{}, err
	}

	id, err := randomToken(32)
	if err != nil {
		return Room{}, err
	}
	code, err := r.allocateCode(ctx)
	if err != nil {
		return Room{}, err
	}

	var passwordHash any
	if request.Password != "" {
		hashed, err := bcrypt.GenerateFromPassword([]byte(request.Password), r.bcryptCost)
		if err != nil {
			return Room{}, err
		}
		passwordHash = string(hashed)
	}

	configJSON := "null"
	if request.Config != nil {
		raw, err := json.Marshal(request.Config)
		if err != nil {
			return Room{}, err
		}
		configJSON = string(raw)
	}

	name := strings.TrimSpace(request.Name)
	if name == "" {
		name = request.Owner.Name + "的房间"
	}
	if len([]rune(name)) > 40 {
		name = string([]rune(name)[:40])
	}

	expires := r.now().UTC().Add(r.idleWindow)
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO rooms (id, code, game_id, game_version, name, owner_id, owner_session_id,
			owner_name, owner_is_guest, status, mode, password_hash, max_players, current_players,
			config, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'waiting', ?, ?, ?, 0, ?, ?)`,
		id, code, request.GameID, request.GameVersion, name,
		request.Owner.UserID, request.Owner.SessionID, request.Owner.Name, request.Owner.IsGuest,
		request.Mode, passwordHash, request.MaxPlayers, configJSON, expires)
	if err != nil {
		return Room{}, fmt.Errorf("insert room: %w", err)
	}

	if _, err := r.seat(ctx, id, request.Owner, request.MaxPlayers, false); err != nil {
		return Room{}, err
	}
	return r.Find(ctx, id)
}

// Join seats an occupant, falling back to spectator once the table is full.
func (r *Repository) Join(ctx context.Context, roomID string, occupant Occupant, password string, allowSpectator bool) (Room, error) {
	defer r.lockRoom(roomID)()
	room, err := r.Find(ctx, roomID)
	if err != nil {
		return Room{}, err
	}
	if room.Status == StatusDestroyed {
		return Room{}, ErrRoomClosed
	}
	if room.HasPassword && !room.OwnedBy(occupant) {
		if err := r.verifyPassword(ctx, roomID, password); err != nil {
			return Room{}, err
		}
	}

	// A mid-match leaver keeps their row (status='left'); revive it before
	// seating logic can treat the occupant as a stranger and hit the occupant
	// unique key with a duplicate insert.
	if err := r.reviveLeaver(ctx, roomID, occupant.Key, room.MaxPlayers); err != nil {
		return Room{}, err
	}
	// The Players slice above predates the revival: re-read so the occupant
	// shows up as seated instead of falling through to a duplicate INSERT.
	room, err = r.Find(ctx, roomID)
	if err != nil {
		return Room{}, err
	}

	for _, player := range room.Players {
		if player.OccupantKey == occupant.Key {
			// A spectator who joined mid-match stays stuck otherwise: promote
			// back to a real seat once the room is waiting and not full.
			if player.IsSpectator && room.Status == StatusWaiting && room.CurrentPlayers < room.MaxPlayers {
				if err := r.promoteSpectator(ctx, roomID, player, room.MaxPlayers); err != nil {
					return Room{}, err
				}
			}
			return r.Find(ctx, roomID)
		}
	}

	spectator := room.CurrentPlayers >= room.MaxPlayers || room.Status != StatusWaiting
	if spectator && !allowSpectator {
		if room.Status != StatusWaiting {
			return Room{}, ErrRoomClosed
		}
		return Room{}, ErrRoomFull
	}
	if _, err := r.seat(ctx, roomID, occupant, room.MaxPlayers, spectator); err != nil {
		return Room{}, err
	}
	return r.Find(ctx, roomID)
}

// seat allocates the lowest free index. occupant_key keeps the unique index
// meaningful because MySQL ignores NULLs in unique constraints.
func (r *Repository) seat(ctx context.Context, roomID string, occupant Occupant, maxPlayers int, spectator bool) (int, error) {
	if err := r.recycleLeftSeats(ctx, roomID); err != nil {
		return 0, err
	}
	index := 0
	if spectator {
		index = -1
		var lowest sql.NullInt64
		if err := r.db.QueryRowContext(ctx,
			`SELECT MIN(seat_index) FROM room_players WHERE room_id = ?`, roomID).Scan(&lowest); err != nil {
			return 0, err
		}
		if lowest.Valid && lowest.Int64 <= -1 {
			index = int(lowest.Int64) - 1
		}
	} else {
		taken := map[int]bool{}
		rows, err := r.db.QueryContext(ctx,
			`SELECT seat_index FROM room_players WHERE room_id = ? AND is_spectator = 0 AND status <> 'left'`, roomID)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var seat int
			if err := rows.Scan(&seat); err != nil {
				rows.Close()
				return 0, err
			}
			taken[seat] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, err
		}
		index = -1
		for candidate := 0; candidate < maxPlayers; candidate++ {
			if !taken[candidate] {
				index = candidate
				break
			}
		}
		if index < 0 {
			return 0, ErrRoomFull
		}
	}

	_, err := r.db.ExecContext(ctx,
		`INSERT INTO room_players (room_id, occupant_key, user_id, session_id, seat_index,
			player_name, avatar_url, is_guest, is_spectator, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'waiting')`,
		roomID, occupant.Key, occupant.UserID, occupant.SessionID, index,
		occupant.Name, occupant.Avatar, occupant.IsGuest, spectator)
	if err != nil {
		if strings.Contains(err.Error(), "uk_room_seat") || strings.Contains(err.Error(), "seat_index") {
			return 0, ErrSeatTaken
		}
		return 0, err
	}
	if err := r.syncPlayerCount(ctx, roomID); err != nil {
		return 0, err
	}
	return index, nil
}

// recycleLeftSeats pushes departed players' seat indexes into a reserved
// negative range so newcomers can reuse the free seats without colliding with
// the uk_room_seat unique key. Each row uses its own id, so the moved indexes
// stay unique among themselves.
func (r *Repository) recycleLeftSeats(ctx context.Context, roomID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE room_players SET seat_index = -(id + 10000)
		 WHERE room_id = ? AND status = 'left' AND seat_index >= 0`, roomID)
	return err
}

// reviveLeaver brings a departed occupant back as an active player: their kept
// `left` row is reactivated with a real seat (the old one when still free,
// otherwise the lowest free seat). When no player seat is left the occupant
// comes back as a spectator instead of being turned away.
func (r *Repository) reviveLeaver(ctx context.Context, roomID string, occupantKey string, maxPlayers int) error {
	var seatIndex int
	err := r.db.QueryRowContext(ctx,
		`SELECT seat_index FROM room_players WHERE room_id = ? AND occupant_key = ? AND status = 'left'`,
		roomID, occupantKey).Scan(&seatIndex)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	taken := map[int]bool{}
	rows, err := r.db.QueryContext(ctx,
		`SELECT seat_index FROM room_players WHERE room_id = ? AND is_spectator = 0 AND status <> 'left'`, roomID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var seat int
		if err := rows.Scan(&seat); err != nil {
			rows.Close()
			return err
		}
		taken[seat] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// The old seat is still theirs unless somebody else has taken it; the
	// reserved negative range means a recycled seat is never "free".
	free := seatIndex >= 0 && seatIndex < maxPlayers && !taken[seatIndex]
	if !free {
		seatIndex = -1
		for candidate := 0; candidate < maxPlayers; candidate++ {
			if !taken[candidate] {
				seatIndex = candidate
				break
			}
		}
	}
	if seatIndex < 0 {
		// No player seat available: return as a spectator instead.
		var lowest sql.NullInt64
		if err := r.db.QueryRowContext(ctx,
			`SELECT MIN(seat_index) FROM room_players WHERE room_id = ?`, roomID).Scan(&lowest); err != nil {
			return err
		}
		spectatorSeat := -1
		if lowest.Valid && lowest.Int64 <= -1 {
			spectatorSeat = int(lowest.Int64) - 1
		}
		_, err = r.db.ExecContext(ctx,
			`UPDATE room_players SET status = 'waiting', is_spectator = 1, seat_index = ?, left_at = NULL
			 WHERE room_id = ? AND occupant_key = ? AND status = 'left'`,
			spectatorSeat, roomID, occupantKey)
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`UPDATE room_players SET status = 'waiting', is_spectator = 0, seat_index = ?, left_at = NULL
		 WHERE room_id = ? AND occupant_key = ? AND status = 'left'`,
		seatIndex, roomID, occupantKey)
	return err
}

// promoteSpectator moves a mid-match spectator back into a real seat once the
// room returns to waiting with space left. Callers must have verified the room
// status and headroom; this only rewrites the row.
func (r *Repository) promoteSpectator(ctx context.Context, roomID string, player Player, maxPlayers int) error {
	taken := map[int]bool{}
	rows, err := r.db.QueryContext(ctx,
		`SELECT seat_index FROM room_players WHERE room_id = ? AND is_spectator = 0 AND status <> 'left'`, roomID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var seat int
		if err := rows.Scan(&seat); err != nil {
			rows.Close()
			return err
		}
		taken[seat] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	index := -1
	for candidate := 0; candidate < maxPlayers; candidate++ {
		if !taken[candidate] {
			index = candidate
			break
		}
	}
	if index < 0 {
		return ErrRoomFull
	}
	if _, err := r.db.ExecContext(ctx,
		`UPDATE room_players SET is_spectator = 0, seat_index = ?, status = 'waiting'
		 WHERE room_id = ? AND occupant_key = ?`, index, roomID, player.OccupantKey); err != nil {
		return err
	}
	return r.syncPlayerCount(ctx, roomID)
}

func (r *Repository) Leave(ctx context.Context, roomID string, occupant Occupant) (Room, error) {
	defer r.lockRoom(roomID)()
	room, err := r.Find(ctx, roomID)
	if err != nil {
		return Room{}, err
	}
	if room.Status == StatusPlaying || room.Status == StatusFinished {
		if err := r.MarkConnection(ctx, roomID, occupant.Key, "disconnected"); err != nil {
			return Room{}, err
		}
		return r.Find(ctx, roomID)
	}
	// Leaving keeps a `left` row: it preserves the participation trace (the
	// "我的房间" panel lists rooms you played, not only rooms you own) and lets
	// Join/RejoinSeat revive the same occupant. The seat itself is recycled on
	// demand — see seat().
	if _, err := r.db.ExecContext(ctx,
		`UPDATE room_players SET status = 'left', left_at = ? WHERE room_id = ? AND occupant_key = ?`,
		r.now().UTC(), roomID, occupant.Key); err != nil {
		return Room{}, err
	}
	if err := r.syncPlayerCount(ctx, roomID); err != nil {
		return Room{}, err
	}

	// An emptied playing room falls back to waiting so the owner can restart.
	refreshed, err := r.Find(ctx, roomID)
	if err != nil {
		return Room{}, err
	}
	if refreshed.CurrentPlayers == 0 && refreshed.Status == StatusPlaying {
		if _, err := r.db.ExecContext(ctx,
			`UPDATE rooms SET status = 'waiting', started_at = NULL WHERE id = ?`, roomID); err != nil {
			return Room{}, err
		}
		return r.Find(ctx, roomID)
	}
	_ = room
	return refreshed, nil
}

func (r *Repository) Destroy(ctx context.Context, roomID string, occupant Occupant, reason string) error {
	defer r.lockRoom(roomID)()
	room, err := r.Find(ctx, roomID)
	if err != nil {
		return err
	}
	if !room.OwnedBy(occupant) {
		return ErrNotOwner
	}
	return r.forceDestroy(ctx, roomID, reason)
}

func (r *Repository) forceDestroy(ctx context.Context, roomID, reason string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE rooms SET status = 'destroyed', destroyed_at = ?, destroy_reason = ? WHERE id = ?`,
		r.now().UTC(), reason, roomID)
	return err
}

func (r *Repository) Start(ctx context.Context, roomID string, occupant Occupant, minPlayers int) (Room, error) {
	defer r.lockRoom(roomID)()
	room, err := r.Find(ctx, roomID)
	if err != nil {
		return Room{}, err
	}
	if !room.OwnedBy(occupant) {
		return Room{}, ErrNotOwner
	}
	if room.Status != StatusWaiting && room.Status != StatusFinished {
		return Room{}, ErrNotWaiting
	}
	if minPlayers > 0 && room.CurrentPlayers < minPlayers {
		return Room{}, fmt.Errorf("%w: 至少需要 %d 人", ErrNotEnoughPlayer, minPlayers)
	}

	transaction, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Room{}, err
	}
	defer transaction.Rollback()

	// match_seq advances per playthrough so settlement can key each match
	// without depending on DATETIME precision.
	if _, err := transaction.ExecContext(ctx,
		`UPDATE rooms SET status = 'playing', started_at = ?, finished_at = NULL,
			match_seq = match_seq + 1 WHERE id = ?`,
		r.now().UTC(), roomID); err != nil {
		return Room{}, err
	}
	if _, err := transaction.ExecContext(ctx,
		`UPDATE room_players SET status = 'playing' WHERE room_id = ? AND is_spectator = 0 AND status <> 'left'`,
		roomID); err != nil {
		return Room{}, err
	}
	if err := transaction.Commit(); err != nil {
		return Room{}, err
	}
	return r.Find(ctx, roomID)
}

func (r *Repository) Finish(ctx context.Context, roomID string) (Room, error) {
	if _, err := r.db.ExecContext(ctx,
		`UPDATE rooms SET status = 'finished', finished_at = ? WHERE id = ? AND status = 'playing'`,
		r.now().UTC(), roomID); err != nil {
		return Room{}, err
	}
	return r.Find(ctx, roomID)
}

// Restart keeps the room and its seats but returns everyone to the lobby view.
func (r *Repository) Restart(ctx context.Context, roomID string, occupant Occupant) (Room, error) {
	defer r.lockRoom(roomID)()
	room, err := r.Find(ctx, roomID)
	if err != nil {
		return Room{}, err
	}
	if !room.OwnedBy(occupant) {
		return Room{}, ErrNotOwner
	}
	transaction, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Room{}, err
	}
	defer transaction.Rollback()

	if _, err := transaction.ExecContext(ctx,
		`UPDATE rooms SET status = 'waiting', started_at = NULL, finished_at = NULL, expires_at = ? WHERE id = ?`,
		r.now().UTC().Add(r.idleWindow), roomID); err != nil {
		return Room{}, err
	}
	if _, err := transaction.ExecContext(ctx,
		`UPDATE room_players SET status = 'waiting' WHERE room_id = ? AND status <> 'left'`, roomID); err != nil {
		return Room{}, err
	}
	if err := transaction.Commit(); err != nil {
		return Room{}, err
	}
	return r.Find(ctx, roomID)
}

func (r *Repository) Touch(ctx context.Context, roomID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE rooms SET expires_at = ?, updated_at = ? WHERE id = ?`,
		r.now().UTC().Add(r.idleWindow), r.now().UTC(), roomID)
	return err
}

func (r *Repository) MarkConnection(ctx context.Context, roomID, occupantKey, status string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE room_players SET status = ? WHERE room_id = ? AND occupant_key = ? AND status <> 'left'`,
		status, roomID, occupantKey)
	return err
}

// PurgeExpired destroys idle waiting rooms. Guest-owned rooms follow the same
// rule as registered ones.
func (r *Repository) PurgeExpired(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id FROM rooms WHERE status IN ('waiting','playing','finished') AND expires_at IS NOT NULL AND expires_at < ?`,
		r.now().UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	expired := make([]string, 0, 8)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		expired = append(expired, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	destroyed := []string{}
	for _, id := range expired {
		res, err := r.db.ExecContext(ctx, `UPDATE rooms SET status='destroyed',destroyed_at=?,destroy_reason='timeout' WHERE id=? AND status IN ('waiting','playing','finished') AND expires_at<?`, r.now().UTC(), id, r.now().UTC())
		if err != nil {
			return nil, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n > 0 {
			destroyed = append(destroyed, id)
		}
	}
	return destroyed, nil
}

func (r *Repository) Find(ctx context.Context, roomID string) (Room, error) {
	room, err := r.scanRoom(ctx, `WHERE id = ?`, roomID)
	if err != nil {
		return Room{}, err
	}
	players, err := r.players(ctx, room.ID)
	if err != nil {
		return Room{}, err
	}
	room.Players = players
	for index := range room.Players {
		room.Players[index].IsOwner = r.isOwnerPlayer(room, room.Players[index])
	}
	return room, nil
}

func (r *Repository) FindByCode(ctx context.Context, code string) (Room, error) {
	room, err := r.scanRoom(ctx,
		`WHERE code = ? AND status <> 'destroyed' ORDER BY created_at DESC LIMIT 1`,
		strings.ToUpper(strings.TrimSpace(code)))
	if err != nil {
		return Room{}, err
	}
	return r.Find(ctx, room.ID)
}

func (r *Repository) List(ctx context.Context, gameID string, status Status, page, pageSize int) (int, []Room, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	clauses := []string{`status <> 'destroyed'`}
	args := make([]any, 0, 3)
	if gameID != "" {
		clauses = append(clauses, `game_id = ?`)
		args = append(args, gameID)
	}
	if status != "" && status != "all" {
		clauses = append(clauses, `status = ?`)
		args = append(args, string(status))
	}
	where := " WHERE " + strings.Join(clauses, " AND ")

	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rooms`+where, args...).Scan(&total); err != nil {
		return 0, nil, err
	}
	rows, err := r.db.QueryContext(ctx, roomSelect+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, (page-1)*pageSize)...)
	if err != nil {
		return 0, nil, err
	}
	rooms, err := scanRooms(rows)
	if err != nil {
		return 0, nil, err
	}
	for index := range rooms {
		players, err := r.players(ctx, rooms[index].ID)
		if err != nil {
			return 0, nil, err
		}
		rooms[index].Players = players
	}
	return total, rooms, nil
}

// ListOwned powers the "我的房间" panel: rooms you own **and** rooms you have
// sat down in (including ones you left), so every participant — not just the
// owner — sees a card back on the home screen.
func (r *Repository) ListOwned(ctx context.Context, occupant Occupant) ([]Room, error) {
	var clause string
	var args []any
	if occupant.IsGuest {
		clause = `LEFT JOIN room_players ON room_players.room_id = rooms.id AND room_players.occupant_key = ?
			WHERE rooms.status <> 'destroyed' AND (rooms.owner_session_id = ? OR room_players.occupant_key IS NOT NULL)`
		args = append(args, occupant.Key, occupant.SessionID)
	} else {
		clause = `LEFT JOIN room_players ON room_players.room_id = rooms.id AND room_players.occupant_key = ?
			WHERE rooms.status <> 'destroyed' AND (rooms.owner_id = ? OR room_players.occupant_key IS NOT NULL)`
		args = append(args, occupant.Key, occupant.UserID)
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT DISTINCT `+strings.TrimPrefix(roomSelect, "SELECT ")+clause+
			` ORDER BY rooms.created_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	rooms, err := scanRooms(rows)
	if err != nil {
		return nil, err
	}
	for index := range rooms {
		players, err := r.players(ctx, rooms[index].ID)
		if err != nil {
			return nil, err
		}
		rooms[index].Players = players
	}
	return rooms, nil
}

const roomSelect = `SELECT rooms.id, rooms.code, rooms.game_id, rooms.game_version, rooms.name, rooms.owner_id, rooms.owner_session_id,
	rooms.owner_name, rooms.owner_is_guest, rooms.status, rooms.mode, rooms.password_hash IS NOT NULL, rooms.max_players,
	rooms.current_players, rooms.config, rooms.match_seq, rooms.started_at, rooms.finished_at, rooms.created_at, rooms.updated_at, rooms.expires_at FROM rooms `

func (r *Repository) scanRoom(ctx context.Context, clause string, args ...any) (Room, error) {
	rows, err := r.db.QueryContext(ctx, roomSelect+clause, args...)
	if err != nil {
		return Room{}, err
	}
	rooms, err := scanRooms(rows)
	if err != nil {
		return Room{}, err
	}
	if len(rooms) == 0 {
		return Room{}, ErrRoomNotFound
	}
	return rooms[0], nil
}

func scanRooms(rows *sql.Rows) ([]Room, error) {
	defer rows.Close()
	rooms := make([]Room, 0, 16)
	for rows.Next() {
		var room Room
		var ownerID sql.NullInt64
		var ownerSession sql.NullString
		var status string
		var hasPassword bool
		var configRaw sql.NullString
		var startedAt, finishedAt, expiresAt sql.NullTime
		err := rows.Scan(&room.ID, &room.Code, &room.GameID, &room.GameVersion, &room.Name,
			&ownerID, &ownerSession, &room.OwnerName, &room.OwnerIsGuest, &status, &room.Mode,
			&hasPassword, &room.MaxPlayers, &room.CurrentPlayers, &configRaw, &room.MatchSeq,
			&startedAt, &finishedAt, &room.CreatedAt, &room.UpdatedAt, &expiresAt)
		if err != nil {
			return nil, err
		}
		room.Status = Status(status)
		room.HasPassword = hasPassword
		if ownerID.Valid {
			value := uint64(ownerID.Int64)
			room.OwnerID = &value
		}
		if ownerSession.Valid {
			value := ownerSession.String
			room.OwnerSessionID = &value
		}
		if startedAt.Valid {
			value := startedAt.Time
			room.StartedAt = &value
		}
		if finishedAt.Valid {
			value := finishedAt.Time
			room.FinishedAt = &value
		}
		if expiresAt.Valid {
			value := expiresAt.Time
			room.ExpiresAt = &value
		}
		room.Config = map[string]any{}
		if configRaw.Valid && configRaw.String != "" && configRaw.String != "null" {
			_ = json.Unmarshal([]byte(configRaw.String), &room.Config)
		}
		room.Players = []Player{}
		rooms = append(rooms, room)
	}
	return rooms, rows.Err()
}

func (r *Repository) players(ctx context.Context, roomID string) ([]Player, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, occupant_key, user_id, seat_index, player_name, avatar_url,
			COALESCE(team, ''), is_guest, is_spectator, status
		 FROM room_players WHERE room_id = ? AND status <> 'left' ORDER BY is_spectator, seat_index`, roomID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	players := make([]Player, 0, 8)
	for rows.Next() {
		var player Player
		var userID sql.NullInt64
		if err := rows.Scan(&player.ID, &player.OccupantKey, &userID, &player.SeatIndex,
			&player.Name, &player.Avatar, &player.Team, &player.IsGuest,
			&player.IsSpectator, &player.Status); err != nil {
			return nil, err
		}
		if userID.Valid {
			value := uint64(userID.Int64)
			player.UserID = &value
		}
		players = append(players, player)
	}
	return players, rows.Err()
}

func (r *Repository) isOwnerPlayer(room Room, player Player) bool {
	if room.OwnerIsGuest {
		return room.OwnerSessionID != nil && player.OccupantKey == "g:"+*room.OwnerSessionID
	}
	return room.OwnerID != nil && player.UserID != nil && *room.OwnerID == *player.UserID
}

func (r *Repository) verifyPassword(ctx context.Context, roomID, password string) error {
	var hash sql.NullString
	if err := r.db.QueryRowContext(ctx, `SELECT password_hash FROM rooms WHERE id = ?`, roomID).Scan(&hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRoomNotFound
		}
		return err
	}
	if !hash.Valid || hash.String == "" {
		return nil
	}
	if bcrypt.CompareHashAndPassword([]byte(hash.String), []byte(password)) != nil {
		return ErrWrongPassword
	}
	return nil
}

func (r *Repository) RejoinSeat(ctx context.Context, roomID, occupantKey string) (Room, error) {
	defer r.lockRoom(roomID)()
	room, err := r.Find(ctx, roomID)
	if err != nil {
		return Room{}, err
	}
	if err := r.reviveLeaver(ctx, roomID, occupantKey, room.MaxPlayers); err != nil {
		return Room{}, err
	}
	return r.Find(ctx, roomID)
}

func (r *Repository) syncPlayerCount(ctx context.Context, roomID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE rooms SET current_players = (
			SELECT COUNT(*) FROM room_players
			WHERE room_id = ? AND is_spectator = 0 AND status <> 'left'
		), updated_at = ?, expires_at = ? WHERE id = ?`,
		roomID, r.now().UTC(), r.now().UTC().Add(r.idleWindow), roomID)
	return err
}

func (r *Repository) assertQuota(ctx context.Context, occupant Occupant) error {
	query := `SELECT COUNT(*) FROM rooms WHERE status <> 'destroyed' AND owner_id = ?`
	var argument any = occupant.UserID
	if occupant.IsGuest {
		query = `SELECT COUNT(*) FROM rooms WHERE status <> 'destroyed' AND owner_session_id = ?`
		argument = occupant.SessionID
	}
	var count int
	if err := r.db.QueryRowContext(ctx, query, argument).Scan(&count); err != nil {
		return err
	}
	if count >= r.maxRooms {
		return fmt.Errorf("%w: 最多同时拥有 %d 个房间", ErrTooManyRooms, r.maxRooms)
	}
	return nil
}

func (r *Repository) allocateCode(ctx context.Context) (string, error) {
	for attempt := 0; attempt < 60; attempt++ {
		code, err := randomCode(4)
		if err != nil {
			return "", err
		}
		var count int
		if err := r.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM rooms WHERE code = ? AND status <> 'destroyed'`, code).Scan(&count); err != nil {
			return "", err
		}
		if count == 0 {
			return code, nil
		}
	}
	return "", errors.New("could not allocate a free room code")
}

func randomCode(length int) (string, error) {
	builder := strings.Builder{}
	for index := 0; index < length; index++ {
		position, err := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
		if err != nil {
			return "", err
		}
		builder.WriteByte(codeAlphabet[position.Int64()])
	}
	return builder.String(), nil
}

func randomToken(length int) (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	builder := strings.Builder{}
	for index := 0; index < length; index++ {
		position, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		builder.WriteByte(alphabet[position.Int64()])
	}
	return builder.String(), nil
}
