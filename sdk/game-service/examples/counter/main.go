package main

import (
	"encoding/json"
	"errors"
	sdk "lobby.games/sdk"
	"log"
)

type counter struct {
	Count  int      `json:"count"`
	Turn   int      `json:"turn"`
	Winner int      `json:"winner"`
	Target int      `json:"target"`
	Names  []string `json:"names"`
}

func (g *counter) Apply(seat int, a sdk.Action, now int64) error {
	if g.Count >= g.Target {
		return errors.New("game finished")
	}
	if seat != g.Turn {
		return errors.New("not your turn")
	}
	if a["type"] != "increment" {
		return errors.New("unknown action")
	}
	g.Count++
	g.Winner = seat
	g.Turn = (seat + 1) % len(g.Names)
	return nil
}
func (g *counter) Tick(int64) bool { return false }
func (g *counter) View(seat int, now int64) any {
	players := []any{}
	for i, n := range g.Names {
		players = append(players, map[string]any{"id": i, "name": n})
	}
	v := map[string]any{"count": g.Count, "turn": g.Turn, "target": g.Target, "players": players}
	if seat >= 0 {
		v["privateHint"] = seat
	}
	return v
}
func (g *counter) Meta() map[string]any {
	phase := "playing"
	if g.Count >= g.Target {
		phase = "finished"
	}
	return map[string]any{"phase": phase, "inGame": true}
}
func (g *counter) Result() map[string]any {
	if g.Count < g.Target {
		return nil
	}
	players := []any{}
	for i, n := range g.Names {
		outcome := "loss"
		if i == g.Winner {
			outcome = "win"
		}
		players = append(players, map[string]any{"seat": i, "nickname": n, "outcome": outcome, "finalScore": g.Count})
	}
	return map[string]any{"winnerSeat": g.Winner, "winnerName": g.Names[g.Winner], "players": players, "turnCount": g.Count}
}
func main() {
	s := sdk.Service{GameID: "counter-demo", Version: "counter-v1", Create: func(o sdk.Options, now int64) (sdk.Engine, error) {
		target := sdk.Num(o.Config["target"])
		if target < 1 {
			target = 3
		}
		return &counter{Target: target, Names: o.Names}, nil
	}, Restore: func(raw json.RawMessage) (sdk.Engine, error) {
		g := &counter{}
		err := json.Unmarshal(raw, g)
		return g, err
	}}
	if err := s.Run(); err != nil {
		log.Fatal(err)
	}
}
