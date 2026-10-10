package gameserver

import (
	"context"
	"encoding/json"
	"errors"
	p "github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
	"strconv"
	"time"
)

type remoteEngine struct {
	binding   p.Binding
	provider  p.Provider
	opts      SessionOptions
	response  p.Response
	lastError error
}

func (e *remoteEngine) MarshalJSON() ([]byte, error) { return json.Marshal(e.response) }
func (e *remoteEngine) UnmarshalJSON(raw []byte) error {
	var v p.Response
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	if v.Protocol == p.Protocol {
		e.response = v
	} else {
		e.response = p.Response{Protocol: p.Protocol, EngineVersion: e.binding.Runtime.EngineVersion, State: append(json.RawMessage(nil), raw...)}
	}
	return nil
}
func (e *remoteEngine) evaluate(op string, seat int, a Action, now int64) error {
	options := e.opts
	options.Runtime = nil
	raw, err := json.Marshal(options)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := e.provider.Evaluate(ctx, e.binding, p.Request{Protocol: p.Protocol, GameID: e.opts.GameID, EngineVersion: e.binding.Runtime.EngineVersion, Operation: op, Options: raw, State: e.response.State, Seat: seat, Action: a, Now: now})
	if err != nil {
		e.lastError = err
		return err
	}
	if r.Capacity < len(e.opts.Players) || r.Capacity < 1 || r.Capacity > 64 || !json.Valid(r.State) || len(r.Views["*"]) == 0 || r.Meta == nil {
		return errors.New("游戏服务返回无效状态")
	}
	for _, raw := range r.Views {
		var view map[string]any
		if json.Unmarshal(raw, &view) != nil || view == nil {
			return errors.New("游戏视图必须是 JSON 对象")
		}
	}
	for i := range e.opts.Players {
		if len(r.Views[strconv.Itoa(i)]) == 0 {
			return errors.New("游戏服务缺少玩家视图")
		}
	}
	e.response = r
	e.lastError = nil
	return nil
}
func (e *remoteEngine) Apply(seat int, a Action, now int64) error {
	return e.evaluate("apply", seat, a, now)
}
func (e *remoteEngine) Tick(now int64) bool {
	before := e.response
	if err := e.evaluate("tick", -1, nil, now); err != nil {
		return false
	}
	if !e.response.Changed {
		e.response = before
		return false
	}
	return e.response.Changed
}
func (e *remoteEngine) View(seat int, now int64) any {
	key := strconv.Itoa(seat)
	if seat < 0 {
		key = "*"
	}
	var value map[string]any
	_ = json.Unmarshal(e.response.Views[key], &value)
	return value
}
func (e *remoteEngine) Meta() map[string]any {
	m := clone(e.response.Meta)
	if m == nil {
		m = map[string]any{}
	}
	return m
}
func (e *remoteEngine) Result() map[string]any { return clone(e.response.Result) }
