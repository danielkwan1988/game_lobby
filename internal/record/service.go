package record

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/o-daniel-guan/upside-down-lobby/internal/game"
	"github.com/o-daniel-guan/upside-down-lobby/internal/lobby"
)

// Service turns a relay "game-over" frame into persisted records. It is the
// only writer of game_records: clients never POST their own results, which is
// what stops players from inventing wins.
type Service struct {
	records *Repository
	rooms   *lobby.Repository
	games   *game.Repository
	logger  *slog.Logger
}

func NewService(records *Repository, rooms *lobby.Repository, games *game.Repository, logger *slog.Logger) *Service {
	return &Service{records: records, rooms: rooms, games: games, logger: logger}
}

func (s *Service) RecordNative(ctx context.Context, roomID string, result map[string]any, seq int) error {
	room, err := s.rooms.Find(ctx, roomID)
	if err != nil {
		return err
	}
	if int(room.MatchSeq) != seq || (room.Status != lobby.StatusPlaying && room.Status != lobby.StatusFinished) {
		return errors.New("对局已重开或关闭")
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	var normalized map[string]any
	if err = json.Unmarshal(raw, &normalized); err != nil {
		return err
	}
	match := Match{MatchID: matchID(room), RoomID: &room.ID, GameID: room.GameID, GameVersion: room.GameVersion, Mode: room.Mode, ResultJSON: raw, Duration: intOf(normalized, "durationSeconds"), TurnCount: intOf(normalized, "turnCount"), WinnerName: stringOf(normalized, "winnerName")}
	if seat, ok := intField(normalized, "winnerSeat"); ok {
		match.WinnerSeat = &seat
	}
	if version, err := s.games.FindVersion(ctx, room.GameID, room.GameVersion); err == nil {
		rendered := game.RenderResult(version.Manifest, normalized, "zh")
		match.ResultText, _ = rendered["text"].(string)
	}
	match.Participants = participantsOf(room, normalized, match.WinnerSeat, match.WinnerName)
	_, err = s.records.Settle(ctx, match, true)
	return err
}

// RecordMatch implements relay.ResultRecorder.
func (s *Service) RecordMatch(ctx context.Context, roomID string, reporterSeat int, reporterKey string, result map[string]any) error {
	room, err := s.rooms.Find(ctx, roomID)
	if err != nil {
		return fmt.Errorf("load room %s: %w", roomID, err)
	}

	raw, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode result: %w", err)
	}

	match := Match{
		MatchID:     matchID(room),
		RoomID:      &room.ID,
		GameID:      room.GameID,
		GameVersion: room.GameVersion,
		Mode:        room.Mode,
		ResultJSON:  raw,
		Duration:    intOf(result, "durationSeconds"),
		TurnCount:   intOf(result, "turnCount"),
	}
	if match.Duration == 0 && room.StartedAt != nil && room.FinishedAt != nil {
		match.Duration = int(room.FinishedAt.Sub(*room.StartedAt).Seconds())
	}
	if seat, ok := intField(result, "winnerSeat"); ok {
		match.WinnerSeat = &seat
	}
	match.WinnerName = stringOf(result, "winnerName")

	// Render readable text now so the records page never shows raw JSON, even
	// if the game's own formatter is unavailable later.
	if current, err := s.games.CurrentVersion(ctx, room.GameID); err == nil {
		rendered := game.RenderResult(current.Manifest, result, "zh")
		if text, ok := rendered["text"].(string); ok {
			match.ResultText = text
		}
	}

	match.Participants = participantsOf(room, result, match.WinnerSeat, match.WinnerName)

	agreed, err := s.records.Report(ctx, match, reporterSeat, reporterKey)
	if err != nil {
		return err
	}

	// Only the authoritative host seat triggers the write; other seats' reports
	// exist purely so disagreements can be detected.
	hostSeat := hostSeatOf(room)
	if reporterSeat != hostSeat {
		if !agreed {
			if err := s.records.MarkDisputed(ctx, match.MatchID); err != nil {
				return err
			}
			s.logger.Warn("match reports disagree",
				slog.String("room", roomID), slog.String("match", match.MatchID))
		}
		return nil
	}

	written, err := s.records.Settle(ctx, match, agreed)
	if err != nil {
		return err
	}
	s.logger.Info("match settled",
		slog.String("room", roomID),
		slog.String("game", room.GameID),
		slog.Int("records", written),
		slog.Bool("verified", agreed))
	return nil
}

// matchID keys one playthrough. It deliberately uses the room's own match
// counter rather than a timestamp: MySQL DATETIME truncates to whole seconds,
// so a quick "restart" would reuse the previous key and the rematch would be
// silently dropped by the per-match unique index. Every seat reads the same
// counter, so cross-checking still lines up.
func matchID(room lobby.Room) string {
	return fmt.Sprintf("%s:%d", room.ID, room.MatchSeq)
}

func hostSeatOf(room lobby.Room) int {
	for _, player := range room.Players {
		if player.IsOwner {
			return player.SeatIndex
		}
	}
	return 0
}

// participantsOf maps result entries onto the room's seats. Guests are kept in
// the list without an account id so Settle can skip them deliberately.
func participantsOf(room lobby.Room, result map[string]any, winnerSeat *int, winnerName string) []Participant {
	bySeat := map[int]map[string]any{}
	byName := map[string]map[string]any{}
	if entries, ok := result["players"].([]any); ok {
		for index, entry := range entries {
			typed, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			name := firstNonEmpty(stringOf(typed, "nickname"), stringOf(typed, "name"))
			if name != "" {
				byName[name] = typed
			}
			// Only trust an explicit seat field. Falling back to the array index
			// misattributes entries whenever the game orders players by rank.
			if seat, hasSeat := intField(typed, "seat"); hasSeat {
				bySeat[seat] = typed
			} else if name == "" {
				bySeat[index] = typed
			}
		}
	}

	participants := make([]Participant, 0, len(room.Players))
	for _, player := range room.Players {
		if player.IsSpectator {
			continue
		}
		entry := byName[player.Name]
		if entry == nil {
			entry = bySeat[player.SeatIndex]
		}

		participant := Participant{
			Seat:      player.SeatIndex,
			AccountID: player.UserID,
			Name:      player.Name,
			Outcome:   OutcomeUnknown,
		}
		if player.IsGuest {
			participant.AccountID = nil
		}
		if entry != nil {
			if score, ok := intField(entry, "finalScore"); ok {
				participant.Score = &score
			} else if score, ok := intField(entry, "score"); ok {
				participant.Score = &score
			}
			if rank, ok := intField(entry, "placement"); ok {
				participant.Rank = &rank
			} else if rank, ok := intField(entry, "rank"); ok {
				participant.Rank = &rank
			}
		}
		participant.Outcome = outcomeFor(player, entry, winnerSeat, winnerName, result)
		participants = append(participants, participant)
	}
	return participants
}

func outcomeFor(player lobby.Player, entry map[string]any, winnerSeat *int, winnerName string, result map[string]any) Outcome {
	if draw, ok := result["draw"].(bool); ok && draw {
		return OutcomeDraw
	}
	if entry != nil {
		if value := stringOf(entry, "outcome"); value != "" {
			switch strings.ToLower(value) {
			case "win", "won":
				return OutcomeWin
			case "loss", "lose", "lost":
				return OutcomeLoss
			case "draw", "tie":
				return OutcomeDraw
			}
		}
		if won, ok := entry["winner"].(bool); ok {
			if won {
				return OutcomeWin
			}
			return OutcomeLoss
		}
	}
	if winnerSeat != nil {
		if player.SeatIndex == *winnerSeat {
			return OutcomeWin
		}
		return OutcomeLoss
	}
	if winnerName != "" {
		if player.Name == winnerName {
			return OutcomeWin
		}
		return OutcomeLoss
	}
	if entry != nil {
		if rank, ok := intField(entry, "placement"); ok {
			if rank == 1 {
				return OutcomeWin
			}
			return OutcomeLoss
		}
	}
	return OutcomeUnknown
}

func intField(source map[string]any, key string) (int, bool) {
	if source == nil {
		return 0, false
	}
	switch typed := source[key].(type) {
	case float64:
		return int(typed), true
	case float32:
		return int(typed), true
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case json.Number:
		if parsed, err := typed.Float64(); err == nil {
			return int(parsed), true
		}
	}
	return 0, false
}

func intOf(source map[string]any, key string) int {
	value, _ := intField(source, key)
	return value
}

func stringOf(source map[string]any, key string) string {
	if source == nil {
		return ""
	}
	if value, ok := source[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
