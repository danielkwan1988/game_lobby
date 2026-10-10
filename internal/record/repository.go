package record

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var (
	ErrNotFound       = errors.New("record not found")
	ErrEmptyResult    = errors.New("result payload is empty")
	ErrNoParticipants = errors.New("result lists no identifiable participants")
)

type Outcome string

const (
	OutcomeWin     Outcome = "win"
	OutcomeLoss    Outcome = "loss"
	OutcomeDraw    Outcome = "draw"
	OutcomeUnknown Outcome = "unknown"
)

type Record struct {
	ID              uint64          `json:"id"`
	AccountID       uint64          `json:"accountId"`
	GameID          string          `json:"gameId"`
	GameName        string          `json:"gameName"`
	GameVersion     string          `json:"gameVersion"`
	RoomID          *string         `json:"roomId"`
	MatchID         string          `json:"matchId"`
	Mode            string          `json:"mode"`
	ResultJSON      json.RawMessage `json:"resultJson"`
	ResultText      string          `json:"resultText"`
	Outcome         Outcome         `json:"outcome"`
	WinnerSeat      *int            `json:"winnerSeat"`
	WinnerName      string          `json:"winnerName"`
	PlayerSeat      int             `json:"playerSeat"`
	PlayerScore     *int            `json:"playerScore"`
	PlayerRank      *int            `json:"playerRank"`
	DurationSeconds int             `json:"durationSeconds"`
	TurnCount       int             `json:"turnCount"`
	Verified        bool            `json:"verified"`
	Disputed        bool            `json:"disputed"`
	CreatedAt       time.Time       `json:"createdAt"`
}

// Participant links one seat of a finished match to an account. Guests carry no
// account id, so their results are intentionally dropped.
type Participant struct {
	Seat      int
	AccountID *uint64
	SessionID *string
	Name      string
	Score     *int
	Rank      *int
	Outcome   Outcome
}

// Match is the settled view of one game, assembled server-side from the relay's
// authoritative state rather than trusted from a client POST.
type Match struct {
	MatchID      string
	RoomID       *string
	GameID       string
	GameVersion  string
	Mode         string
	ResultJSON   json.RawMessage
	ResultText   string
	WinnerSeat   *int
	WinnerName   string
	Duration     int
	TurnCount    int
	Participants []Participant
}

type Stats struct {
	TotalGames     int            `json:"totalGames"`
	Wins           int            `json:"wins"`
	Losses         int            `json:"losses"`
	Draws          int            `json:"draws"`
	WinRate        float64        `json:"winRate"`
	MostPlayedGame string         `json:"mostPlayedGame"`
	Scores         ScoreStats     `json:"scores"`
	GameStats      []PerGameStats `json:"gameStats"`
}

type ScoreStats struct {
	HighestScore *int     `json:"highestScore"`
	LowestScore  *int     `json:"lowestScore"`
	AverageScore *float64 `json:"averageScore"`
	TotalScore   int      `json:"totalScore"`
}

type PerGameStats struct {
	GameID       string  `json:"gameId"`
	GameName     string  `json:"gameName"`
	GamesPlayed  int     `json:"gamesPlayed"`
	Wins         int     `json:"wins"`
	Losses       int     `json:"losses"`
	Draws        int     `json:"draws"`
	WinRate      float64 `json:"winRate"`
	HighestScore *int    `json:"highestScore"`
	LowestScore  *int    `json:"lowestScore"`
}

type Page struct {
	Total    int      `json:"total"`
	Page     int      `json:"page"`
	PageSize int      `json:"pageSize"`
	Records  []Record `json:"records"`
}

type Repository struct {
	db  *sql.DB
	now func() time.Time
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db, now: time.Now}
}

// Report stores one seat's view of the finished match and returns whether the
// reports collected so far agree. Cross-checking is what turns an untrusted
// client claim into a verified record.
func (r *Repository) Report(ctx context.Context, match Match, reporterSeat int, reporterKey string) (agreed bool, err error) {
	if len(match.ResultJSON) == 0 {
		return false, ErrEmptyResult
	}
	digest := ResultHash(match.ResultJSON)

	_, err = r.db.ExecContext(ctx,
		`INSERT INTO match_reports (match_id, room_id, game_id, reporter_key, seat_index, result_hash, result_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		match.MatchID, match.RoomID, match.GameID, reporterKey, reporterSeat, digest, string(match.ResultJSON))
	if err != nil && !isDuplicate(err) {
		return false, fmt.Errorf("store report: %w", err)
	}

	hashes, err := r.reportHashes(ctx, match.MatchID)
	if err != nil {
		return false, err
	}
	return len(hashes) == 1, nil
}

// Settle writes one row per registered participant. Guests are skipped by
// design: the brief says their matches are never recorded.
func (r *Repository) Settle(ctx context.Context, match Match, verified bool) (int, error) {
	if len(match.ResultJSON) == 0 {
		return 0, ErrEmptyResult
	}
	if len(match.Participants) == 0 {
		return 0, ErrNoParticipants
	}

	disputed := false
	hashes, err := r.reportHashes(ctx, match.MatchID)
	if err != nil {
		return 0, err
	}
	if len(hashes) > 1 {
		disputed = true
		verified = false
	}

	transaction, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer transaction.Rollback()

	written := 0
	for _, participant := range match.Participants {
		if participant.AccountID == nil {
			continue
		}
		outcome := participant.Outcome
		if outcome == "" {
			outcome = OutcomeUnknown
		}
		_, err := transaction.ExecContext(ctx,
			`INSERT INTO game_records (account_id, game_id, game_version, room_id, match_id, mode,
				result_json, result_text, outcome, winner_seat, winner_name, player_seat,
				player_score, player_rank, duration_seconds, turn_count, verified, disputed)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			*participant.AccountID, match.GameID, match.GameVersion, match.RoomID, match.MatchID,
			match.Mode, string(match.ResultJSON), nullable(match.ResultText), string(outcome),
			match.WinnerSeat, match.WinnerName, participant.Seat,
			participant.Score, participant.Rank, match.Duration, match.TurnCount,
			verified, disputed)
		if err != nil {
			if isDuplicate(err) {
				continue
			}
			return 0, fmt.Errorf("insert record for account %d: %w", *participant.AccountID, err)
		}
		written++
	}
	if err := transaction.Commit(); err != nil {
		return 0, err
	}
	return written, nil
}

// MarkDisputed flags every row of a match whose reports disagree.
func (r *Repository) MarkDisputed(ctx context.Context, matchID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE game_records SET disputed = 1, verified = 0 WHERE match_id = ?`, matchID)
	return err
}

func (r *Repository) reportHashes(ctx context.Context, matchID string) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT DISTINCT result_hash FROM match_reports WHERE match_id = ?`, matchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hashes := make([]string, 0, 2)
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}
		hashes = append(hashes, hash)
	}
	return hashes, rows.Err()
}

const recordColumns = `r.id, r.account_id, r.game_id, COALESCE(g.name, r.game_id), r.game_version,
	r.room_id, r.match_id, r.mode, r.result_json, COALESCE(r.result_text, ''), r.outcome,
	r.winner_seat, r.winner_name, r.player_seat, r.player_score, r.player_rank,
	r.duration_seconds, r.turn_count, r.verified, r.disputed, r.created_at`

func scanRecords(rows *sql.Rows) ([]Record, error) {
	defer rows.Close()
	records := make([]Record, 0, 16)
	for rows.Next() {
		var item Record
		var roomID sql.NullString
		var resultRaw string
		var outcome string
		var winnerSeat, playerScore, playerRank sql.NullInt64
		err := rows.Scan(&item.ID, &item.AccountID, &item.GameID, &item.GameName, &item.GameVersion,
			&roomID, &item.MatchID, &item.Mode, &resultRaw, &item.ResultText, &outcome,
			&winnerSeat, &item.WinnerName, &item.PlayerSeat, &playerScore, &playerRank,
			&item.DurationSeconds, &item.TurnCount, &item.Verified, &item.Disputed, &item.CreatedAt)
		if err != nil {
			return nil, err
		}
		item.Outcome = Outcome(outcome)
		item.ResultJSON = json.RawMessage(resultRaw)
		if roomID.Valid {
			value := roomID.String
			item.RoomID = &value
		}
		if winnerSeat.Valid {
			value := int(winnerSeat.Int64)
			item.WinnerSeat = &value
		}
		if playerScore.Valid {
			value := int(playerScore.Int64)
			item.PlayerScore = &value
		}
		if playerRank.Valid {
			value := int(playerRank.Int64)
			item.PlayerRank = &value
		}
		records = append(records, item)
	}
	return records, rows.Err()
}

// ListForAccount is always scoped to the caller; there is no endpoint that
// exposes another player's history.
func (r *Repository) ListForAccount(ctx context.Context, accountID uint64, gameID string, page, pageSize int) (Page, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	clauses := []string{`r.account_id = ?`}
	args := []any{accountID}
	if gameID != "" {
		clauses = append(clauses, `r.game_id = ?`)
		args = append(args, gameID)
	}
	where := ` WHERE ` + strings.Join(clauses, " AND ")

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM game_records r`+where, args...).Scan(&total); err != nil {
		return Page{}, err
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+recordColumns+` FROM game_records r LEFT JOIN games g ON g.id = r.game_id`+where+
			` ORDER BY r.created_at DESC, r.id DESC LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, (page-1)*pageSize)...)
	if err != nil {
		return Page{}, err
	}
	records, err := scanRecords(rows)
	if err != nil {
		return Page{}, err
	}
	return Page{Total: total, Page: page, PageSize: pageSize, Records: records}, nil
}

func (r *Repository) FindForAccount(ctx context.Context, accountID, recordID uint64) (Record, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+recordColumns+` FROM game_records r LEFT JOIN games g ON g.id = r.game_id
		 WHERE r.id = ? AND r.account_id = ?`, recordID, accountID)
	if err != nil {
		return Record{}, err
	}
	records, err := scanRecords(rows)
	if err != nil {
		return Record{}, err
	}
	if len(records) == 0 {
		return Record{}, ErrNotFound
	}
	return records[0], nil
}

func (r *Repository) ListForRoom(ctx context.Context, roomID string) ([]Record, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+recordColumns+` FROM game_records r LEFT JOIN games g ON g.id = r.game_id
		 WHERE r.room_id = ? ORDER BY r.created_at DESC`, roomID)
	if err != nil {
		return nil, err
	}
	return scanRecords(rows)
}

// StatsFor aggregates the numbers the brief asks for: win rate, win/loss
// counts, and highest/lowest scores, broken down per game.
func (r *Repository) StatsFor(ctx context.Context, accountID uint64, gameID string) (Stats, error) {
	clauses := []string{`account_id = ?`, `disputed = 0`}
	args := []any{accountID}
	if gameID != "" {
		clauses = append(clauses, `game_id = ?`)
		args = append(args, gameID)
	}
	where := ` WHERE ` + strings.Join(clauses, " AND ")

	stats := Stats{GameStats: []PerGameStats{}}
	row := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*),
			COALESCE(SUM(outcome = 'win'), 0),
			COALESCE(SUM(outcome = 'loss'), 0),
			COALESCE(SUM(outcome = 'draw'), 0),
			MAX(player_score), MIN(player_score),
			AVG(player_score), COALESCE(SUM(player_score), 0)
		 FROM game_records`+where, args...)

	var highest, lowest, total sql.NullInt64
	var average sql.NullFloat64
	if err := row.Scan(&stats.TotalGames, &stats.Wins, &stats.Losses, &stats.Draws,
		&highest, &lowest, &average, &total); err != nil {
		return Stats{}, err
	}
	if stats.TotalGames > 0 {
		stats.WinRate = round2(float64(stats.Wins) / float64(stats.TotalGames))
	}
	if highest.Valid {
		value := int(highest.Int64)
		stats.Scores.HighestScore = &value
	}
	if lowest.Valid {
		value := int(lowest.Int64)
		stats.Scores.LowestScore = &value
	}
	if average.Valid {
		value := round2(average.Float64)
		stats.Scores.AverageScore = &value
	}
	stats.Scores.TotalScore = int(total.Int64)

	rows, err := r.db.QueryContext(ctx,
		`SELECT r.game_id, COALESCE(g.name, r.game_id), COUNT(*),
			COALESCE(SUM(r.outcome = 'win'), 0),
			COALESCE(SUM(r.outcome = 'loss'), 0),
			COALESCE(SUM(r.outcome = 'draw'), 0),
			MAX(r.player_score), MIN(r.player_score)
		 FROM game_records r LEFT JOIN games g ON g.id = r.game_id`+
			strings.Replace(where, "account_id", "r.account_id", 1)+
			` GROUP BY r.game_id, g.name ORDER BY COUNT(*) DESC`, args...)
	if err != nil {
		return Stats{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var entry PerGameStats
		var entryHigh, entryLow sql.NullInt64
		if err := rows.Scan(&entry.GameID, &entry.GameName, &entry.GamesPlayed,
			&entry.Wins, &entry.Losses, &entry.Draws, &entryHigh, &entryLow); err != nil {
			return Stats{}, err
		}
		if entry.GamesPlayed > 0 {
			entry.WinRate = round2(float64(entry.Wins) / float64(entry.GamesPlayed))
		}
		if entryHigh.Valid {
			value := int(entryHigh.Int64)
			entry.HighestScore = &value
		}
		if entryLow.Valid {
			value := int(entryLow.Int64)
			entry.LowestScore = &value
		}
		stats.GameStats = append(stats.GameStats, entry)
	}
	if err := rows.Err(); err != nil {
		return Stats{}, err
	}
	if len(stats.GameStats) > 0 {
		stats.MostPlayedGame = stats.GameStats[0].GameName
	}
	return stats, nil
}

// ResultHash canonicalises the payload so two clients reporting the same match
// produce the same digest regardless of key ordering.
func ResultHash(raw json.RawMessage) string {
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		digest := sha256.Sum256(raw)
		return hex.EncodeToString(digest[:])
	}
	canonical, err := json.Marshal(canonicalise(decoded))
	if err != nil {
		digest := sha256.Sum256(raw)
		return hex.EncodeToString(digest[:])
	}
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:])
}

func canonicalise(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		ordered := make([]any, 0, len(keys)*2)
		for _, key := range keys {
			ordered = append(ordered, key, canonicalise(typed[key]))
		}
		return ordered
	case []any:
		items := make([]any, 0, len(typed))
		for _, item := range typed {
			items = append(items, canonicalise(item))
		}
		return items
	}
	return value
}

func round2(value float64) float64 {
	return float64(int64(value*10000+0.5)) / 10000
}

func nullable(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func isDuplicate(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "duplicate") ||
		strings.Contains(text, "unique constraint") ||
		strings.Contains(text, "1062")
}
