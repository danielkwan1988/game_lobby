package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	p "github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
	"strconv"
	"sync"
	"time"
)

var strconvAtoi = strconv.Atoi

type Manager struct {
	mu            sync.Mutex
	sessions      map[string]*Session
	db            *sql.DB
	resolveAvatar func(string) string
	provider      p.Provider
}

func NewManager() *Manager                         { return &Manager{sessions: map[string]*Session{}} }
func (m *Manager) SetDB(db *sql.DB)                { m.db = db }
func (m *Manager) SetProvider(provider p.Provider) { m.provider = provider }
func (m *Manager) Configured(ctx context.Context, id, version string) bool {
	return m.provider != nil && m.provider.Configured(ctx, id, version)
}

func (m *Manager) SetAvatarResolver(resolve func(string) string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resolveAvatar = resolve
	for _, s := range m.sessions {
		s.mu.Lock()
		s.resolveAvatar = resolve
		s.mu.Unlock()
	}
}

func (m *Manager) Load() error {
	if m.db == nil {
		return nil
	}
	if m.provider == nil {
		var count int
		if err := m.db.QueryRow(`SELECT COUNT(*) FROM game_sessions`).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return errors.New("游戏服务管理器未配置")
		}
	}
	rows, err := m.db.Query(`SELECT s.snapshot FROM game_sessions s JOIN rooms r ON r.id=s.room_id WHERE r.status IN ('playing','finished') AND r.match_seq=s.match_seq`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var saved []savedSession
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		var v savedSession
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return err
		}
		saved = append(saved, v)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, v := range saved {
		s, e := restoreSession(v, m.provider)
		if e != nil {
			return e
		}
		s.persist = m.save
		s.resolveAvatar = m.resolveAvatar
		m.sessions[s.RoomID()] = s
	}
	return nil
}
func (m *Manager) Start(opts SessionOptions) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[opts.ID]; s != nil && s.opts.MatchSeq == opts.MatchSeq {
		return s, nil
	}
	if s := m.sessions[opts.ID]; s != nil {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
	}
	var s *Session
	if m.db != nil {
		var raw string
		err := m.db.QueryRow(`SELECT snapshot FROM game_sessions WHERE room_id = ? AND match_seq = ?`, opts.ID, opts.MatchSeq).Scan(&raw)
		if err == nil {
			var v savedSession
			if err = json.Unmarshal([]byte(raw), &v); err != nil {
				return nil, err
			}
			s, err = restoreSession(v, m.provider)
			if err != nil {
				return nil, err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if s == nil {
		var err error
		s, err = NewSession(opts, m.provider)
		if err != nil {
			return nil, err
		}
	}
	if m.db != nil {
		s.persist = m.save
		if err := m.save(s.snapshot(), "", -1, nil); err != nil {
			return nil, err
		}
	}
	s.resolveAvatar = m.resolveAvatar
	m.sessions[opts.ID] = s
	return s, nil
}
func (m *Manager) save(v savedSession, id string, seat int, a Action) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM rooms WHERE id=? AND match_seq=? AND status IN ('playing','finished')`, v.Options.ID, v.Options.MatchSeq).Scan(&active); err != nil {
		return err
	}
	if active != 1 {
		return errors.New("对局已重开或关闭")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM game_sessions WHERE room_id = ?`, v.Options.ID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO game_sessions (room_id, match_seq, engine_version, snapshot, updated_at) VALUES (?,?,?,?,?)`, v.Options.ID, v.Options.MatchSeq, v.EngineVersion, string(raw), time.Now().UTC())
	if err != nil {
		return err
	}
	if a != nil {
		if seat >= 0 {
			now := time.Now().UTC()
			if _, err := tx.ExecContext(ctx, `UPDATE rooms SET expires_at=?,updated_at=? WHERE id=?`, now.Add(24*time.Hour), now, v.Options.ID); err != nil {
				return err
			}
		}
		body, err := json.Marshal(a)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO game_actions (room_id,match_seq,revision,seat,action_id,body) VALUES (?,?,?,?,?,?)`, v.Options.ID, v.Options.MatchSeq, v.Revision, seat, id, string(body))
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (m *Manager) Get(id string) *Session { m.mu.Lock(); defer m.mu.Unlock(); return m.sessions[id] }
func (m *Manager) Close(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[id]; s != nil {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
	}
	delete(m.sessions, id)
}
func (m *Manager) TickAll(now time.Time) []*Session {
	m.mu.Lock()
	all := []*Session{}
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.mu.Unlock()
	changed := []*Session{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, s := range all {
		wg.Add(1)
		go func(s *Session) {
			defer wg.Done()
			if s.Tick(now) || s.PendingSettlement() {
				mu.Lock()
				changed = append(changed, s)
				mu.Unlock()
			}
		}(s)
	}
	wg.Wait()
	return changed
}
