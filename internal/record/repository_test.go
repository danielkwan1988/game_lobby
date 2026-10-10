package record

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

func newRepo(t *testing.T) (*Repository, *store.DB) {
	t.Helper()
	db := store.NewTestDB(t)
	if _, err := db.Exec(`INSERT INTO games (id, name, category, status, min_players, max_players)
		VALUES ('demo-game','演示象棋','board','published',2,4)`); err != nil {
		t.Fatalf("seed game: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO games (id, name, category, status, min_players, max_players)
		VALUES ('other-game','围棋','board','published',2,2)`); err != nil {
		t.Fatalf("seed other game: %v", err)
	}
	for id, name := range map[int]string{1: "玩家1", 2: "玩家2", 3: "玩家3"} {
		if _, err := db.Exec(`INSERT INTO users (id, username, nickname) VALUES (?, ?, ?)`, id, name, name); err != nil {
			t.Fatalf("seed user %d: %v", id, err)
		}
	}
	return NewRepository(db.DB), db
}

func account(id uint64) *uint64 { return &id }

func score(value int) *int { return &value }

func sampleMatch(matchID string, payload map[string]any, participants []Participant) Match {
	raw, _ := json.Marshal(payload)
	roomID := "room-" + matchID
	return Match{
		MatchID:      matchID,
		RoomID:       &roomID,
		GameID:       "demo-game",
		GameVersion:  "1.0.0",
		Mode:         "standard",
		ResultJSON:   raw,
		ResultText:   "玩家1 获胜",
		WinnerName:   "玩家1",
		Duration:     600,
		TurnCount:    30,
		Participants: participants,
	}
}

func TestSettleWritesOneRowPerRegisteredPlayer(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	match := sampleMatch("match-1", map[string]any{"winnerName": "玩家1"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Score: score(100), Rank: score(1), Outcome: OutcomeWin},
		{Seat: 1, AccountID: account(2), Name: "玩家2", Score: score(80), Rank: score(2), Outcome: OutcomeLoss},
	})
	written, err := repo.Settle(ctx, match, true)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if written != 2 {
		t.Fatalf("written = %d, want 2", written)
	}

	page, err := repo.ListForAccount(ctx, 1, "", 1, 20)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Total != 1 {
		t.Fatalf("records for player 1 = %d, want 1", page.Total)
	}
	record := page.Records[0]
	if record.Outcome != OutcomeWin || record.PlayerSeat != 0 {
		t.Fatalf("record = %#v", record)
	}
	if record.PlayerScore == nil || *record.PlayerScore != 100 {
		t.Fatalf("score = %#v", record.PlayerScore)
	}
	if !record.Verified || record.Disputed {
		t.Fatalf("verification flags = %v/%v", record.Verified, record.Disputed)
	}
	if record.GameName != "演示象棋" {
		t.Fatalf("game name = %q", record.GameName)
	}
	if record.ResultText == "" {
		t.Fatal("result text must be cached for the records page")
	}
}

// Guests must never be recorded: the brief states their play leaves no trace.
func TestGuestParticipantsAreNotRecorded(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	session := "guest-session"
	match := sampleMatch("match-guest", map[string]any{"winnerName": "游客"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Outcome: OutcomeLoss},
		{Seat: 1, AccountID: nil, SessionID: &session, Name: "游客", Outcome: OutcomeWin},
	})
	written, err := repo.Settle(ctx, match, true)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if written != 1 {
		t.Fatalf("written = %d, want 1 (guest skipped)", written)
	}
}

func TestSettleIsIdempotentPerMatch(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	match := sampleMatch("match-dup", map[string]any{"winnerName": "玩家1"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Outcome: OutcomeWin},
	})
	if _, err := repo.Settle(ctx, match, true); err != nil {
		t.Fatalf("first settle: %v", err)
	}
	written, err := repo.Settle(ctx, match, true)
	if err != nil {
		t.Fatalf("second settle: %v", err)
	}
	if written != 0 {
		t.Fatalf("duplicate settle wrote %d rows", written)
	}
	page, _ := repo.ListForAccount(ctx, 1, "", 1, 20)
	if page.Total != 1 {
		t.Fatalf("records = %d, want 1", page.Total)
	}
}

func TestSettleRejectsEmptyPayloadAndParticipants(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	if _, err := repo.Settle(ctx, Match{MatchID: "x", GameID: "demo-game"}, true); !errors.Is(err, ErrEmptyResult) {
		t.Fatalf("err = %v, want ErrEmptyResult", err)
	}
	match := sampleMatch("match-empty", map[string]any{"winnerName": "玩家1"}, nil)
	if _, err := repo.Settle(ctx, match, true); !errors.Is(err, ErrNoParticipants) {
		t.Fatalf("err = %v, want ErrNoParticipants", err)
	}
}

func TestMatchingReportsAgreeAndVerify(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	payload := map[string]any{"winnerName": "玩家1", "round": float64(12)}
	match := sampleMatch("match-agree", payload, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Outcome: OutcomeWin},
		{Seat: 1, AccountID: account(2), Name: "玩家2", Outcome: OutcomeLoss},
	})

	agreed, err := repo.Report(ctx, match, 0, "u:1")
	if err != nil {
		t.Fatalf("host report: %v", err)
	}
	if !agreed {
		t.Fatal("a single report cannot disagree with itself")
	}
	agreed, err = repo.Report(ctx, match, 1, "u:2")
	if err != nil {
		t.Fatalf("guest report: %v", err)
	}
	if !agreed {
		t.Fatal("identical payloads must agree")
	}

	if _, err := repo.Settle(ctx, match, agreed); err != nil {
		t.Fatalf("settle: %v", err)
	}
	page, _ := repo.ListForAccount(ctx, 1, "", 1, 20)
	if !page.Records[0].Verified {
		t.Fatal("agreeing reports must produce a verified record")
	}
}

// This is the anti-cheat path: if two clients disagree about who won, the row
// is written but flagged instead of silently trusting whoever spoke last.
func TestConflictingReportsFlagTheMatchAsDisputed(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	honest := sampleMatch("match-conflict", map[string]any{"winnerName": "玩家1"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Outcome: OutcomeWin},
		{Seat: 1, AccountID: account(2), Name: "玩家2", Outcome: OutcomeLoss},
	})
	forged := honest
	forgedPayload, _ := json.Marshal(map[string]any{"winnerName": "玩家2"})
	forged.ResultJSON = forgedPayload

	if _, err := repo.Report(ctx, honest, 0, "u:1"); err != nil {
		t.Fatalf("host report: %v", err)
	}
	agreed, err := repo.Report(ctx, forged, 1, "u:2")
	if err != nil {
		t.Fatalf("forged report: %v", err)
	}
	if agreed {
		t.Fatal("conflicting payloads must not be reported as agreeing")
	}

	if _, err := repo.Settle(ctx, honest, true); err != nil {
		t.Fatalf("settle: %v", err)
	}
	page, _ := repo.ListForAccount(ctx, 1, "", 1, 20)
	record := page.Records[0]
	if !record.Disputed || record.Verified {
		t.Fatalf("disputed match flags = disputed:%v verified:%v", record.Disputed, record.Verified)
	}
}

func TestResultHashIgnoresKeyOrder(t *testing.T) {
	first := json.RawMessage(`{"winnerName":"玩家1","round":12,"players":[{"seat":0,"score":100}]}`)
	second := json.RawMessage(`{"round":12,"players":[{"score":100,"seat":0}],"winnerName":"玩家1"}`)
	if ResultHash(first) != ResultHash(second) {
		t.Fatal("logically identical payloads must hash the same")
	}
	third := json.RawMessage(`{"winnerName":"玩家2","round":12}`)
	if ResultHash(first) == ResultHash(third) {
		t.Fatal("different winners must hash differently")
	}
}

func TestDisputedRecordsAreExcludedFromStats(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	clean := sampleMatch("match-clean", map[string]any{"winnerName": "玩家1"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Score: score(50), Outcome: OutcomeWin},
	})
	if _, err := repo.Settle(ctx, clean, true); err != nil {
		t.Fatalf("settle clean: %v", err)
	}

	dirty := sampleMatch("match-dirty", map[string]any{"winnerName": "玩家1"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Score: score(9999), Outcome: OutcomeWin},
	})
	if _, err := repo.Settle(ctx, dirty, true); err != nil {
		t.Fatalf("settle dirty: %v", err)
	}
	if err := repo.MarkDisputed(ctx, "match-dirty"); err != nil {
		t.Fatalf("mark disputed: %v", err)
	}

	stats, err := repo.StatsFor(ctx, 1, "")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.TotalGames != 1 || stats.Wins != 1 {
		t.Fatalf("stats counted a disputed match: %#v", stats)
	}
	if stats.Scores.HighestScore == nil || *stats.Scores.HighestScore != 50 {
		t.Fatalf("disputed score leaked into the highest score: %#v", stats.Scores.HighestScore)
	}
}

func TestStatsAggregatesWinRateAndScores(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	outcomes := []struct {
		id      string
		outcome Outcome
		score   int
	}{
		{"m1", OutcomeWin, 100},
		{"m2", OutcomeWin, 60},
		{"m3", OutcomeLoss, 20},
		{"m4", OutcomeDraw, 40},
	}
	for _, entry := range outcomes {
		match := sampleMatch(entry.id, map[string]any{"winnerName": "x"}, []Participant{
			{Seat: 0, AccountID: account(1), Name: "玩家1", Score: score(entry.score), Outcome: entry.outcome},
		})
		if _, err := repo.Settle(ctx, match, true); err != nil {
			t.Fatalf("settle %s: %v", entry.id, err)
		}
	}

	stats, err := repo.StatsFor(ctx, 1, "")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.TotalGames != 4 || stats.Wins != 2 || stats.Losses != 1 || stats.Draws != 1 {
		t.Fatalf("counts = %#v", stats)
	}
	if stats.WinRate != 0.5 {
		t.Fatalf("win rate = %v, want 0.5", stats.WinRate)
	}
	if *stats.Scores.HighestScore != 100 || *stats.Scores.LowestScore != 20 {
		t.Fatalf("score span = %d-%d", *stats.Scores.HighestScore, *stats.Scores.LowestScore)
	}
	if *stats.Scores.AverageScore != 55 {
		t.Fatalf("average = %v, want 55", *stats.Scores.AverageScore)
	}
	if stats.Scores.TotalScore != 220 {
		t.Fatalf("total score = %d, want 220", stats.Scores.TotalScore)
	}
	if stats.MostPlayedGame != "演示象棋" {
		t.Fatalf("most played = %q", stats.MostPlayedGame)
	}
}

func TestStatsBreakDownPerGame(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	first := sampleMatch("chess-1", map[string]any{"winnerName": "玩家1"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Score: score(70), Outcome: OutcomeWin},
	})
	if _, err := repo.Settle(ctx, first, true); err != nil {
		t.Fatalf("settle: %v", err)
	}
	second := sampleMatch("go-1", map[string]any{"winnerName": "玩家2"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Score: score(30), Outcome: OutcomeLoss},
	})
	second.GameID = "other-game"
	if _, err := repo.Settle(ctx, second, true); err != nil {
		t.Fatalf("settle other: %v", err)
	}

	stats, err := repo.StatsFor(ctx, 1, "")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if len(stats.GameStats) != 2 {
		t.Fatalf("per-game buckets = %d, want 2", len(stats.GameStats))
	}
	byGame := map[string]PerGameStats{}
	for _, entry := range stats.GameStats {
		byGame[entry.GameID] = entry
	}
	if byGame["demo-game"].Wins != 1 || byGame["demo-game"].WinRate != 1 {
		t.Fatalf("chess bucket = %#v", byGame["demo-game"])
	}
	if byGame["other-game"].Losses != 1 || byGame["other-game"].WinRate != 0 {
		t.Fatalf("go bucket = %#v", byGame["other-game"])
	}
	if byGame["other-game"].GameName != "围棋" {
		t.Fatalf("game name = %q", byGame["other-game"].GameName)
	}

	filtered, err := repo.StatsFor(ctx, 1, "other-game")
	if err != nil {
		t.Fatalf("filtered stats: %v", err)
	}
	if filtered.TotalGames != 1 || len(filtered.GameStats) != 1 {
		t.Fatalf("game filter = %#v", filtered)
	}
}

func TestListFiltersByGameAndPages(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	for index := 0; index < 5; index++ {
		match := sampleMatch("chess-"+string(rune('a'+index)), map[string]any{"winnerName": "玩家1"}, []Participant{
			{Seat: 0, AccountID: account(1), Name: "玩家1", Outcome: OutcomeWin},
		})
		if _, err := repo.Settle(ctx, match, true); err != nil {
			t.Fatalf("settle: %v", err)
		}
	}
	other := sampleMatch("go-x", map[string]any{"winnerName": "玩家1"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Outcome: OutcomeWin},
	})
	other.GameID = "other-game"
	if _, err := repo.Settle(ctx, other, true); err != nil {
		t.Fatalf("settle other: %v", err)
	}

	page, err := repo.ListForAccount(ctx, 1, "", 1, 2)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Total != 6 || len(page.Records) != 2 {
		t.Fatalf("paging = total %d, rows %d", page.Total, len(page.Records))
	}
	filtered, err := repo.ListForAccount(ctx, 1, "other-game", 1, 20)
	if err != nil {
		t.Fatalf("filtered: %v", err)
	}
	if filtered.Total != 1 {
		t.Fatalf("game filter = %d, want 1", filtered.Total)
	}
	clamped, err := repo.ListForAccount(ctx, 1, "", -5, 9999)
	if err != nil {
		t.Fatalf("clamped: %v", err)
	}
	if clamped.Page != 1 || clamped.PageSize != 20 {
		t.Fatalf("paging not clamped: %d/%d", clamped.Page, clamped.PageSize)
	}
}

func TestRecordsAreScopedToTheOwner(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	match := sampleMatch("match-scope", map[string]any{"winnerName": "玩家1"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Outcome: OutcomeWin},
		{Seat: 1, AccountID: account(2), Name: "玩家2", Outcome: OutcomeLoss},
	})
	if _, err := repo.Settle(ctx, match, true); err != nil {
		t.Fatalf("settle: %v", err)
	}

	mine, _ := repo.ListForAccount(ctx, 1, "", 1, 20)
	recordID := mine.Records[0].ID

	if _, err := repo.FindForAccount(ctx, 1, recordID); err != nil {
		t.Fatalf("owner must read their own record: %v", err)
	}
	if _, err := repo.FindForAccount(ctx, 2, recordID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound for another account", err)
	}
	if _, err := repo.FindForAccount(ctx, 3, recordID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("uninvolved account could read the record: %v", err)
	}
}

func TestListForRoomReturnsEveryParticipantRow(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	match := sampleMatch("match-room", map[string]any{"winnerName": "玩家1"}, []Participant{
		{Seat: 0, AccountID: account(1), Name: "玩家1", Outcome: OutcomeWin},
		{Seat: 1, AccountID: account(2), Name: "玩家2", Outcome: OutcomeLoss},
	})
	if _, err := repo.Settle(ctx, match, true); err != nil {
		t.Fatalf("settle: %v", err)
	}
	records, err := repo.ListForRoom(ctx, *match.RoomID)
	if err != nil {
		t.Fatalf("room records: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("room records = %d, want 2", len(records))
	}
}

func TestEmptyStatsForFreshAccount(t *testing.T) {
	repo, _ := newRepo(t)
	stats, err := repo.StatsFor(context.Background(), 3, "")
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.TotalGames != 0 || stats.WinRate != 0 || len(stats.GameStats) != 0 {
		t.Fatalf("fresh account stats = %#v", stats)
	}
	if stats.Scores.HighestScore != nil || stats.Scores.AverageScore != nil {
		t.Fatal("score pointers must stay nil when there is nothing to report")
	}
}
