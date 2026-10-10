package friends

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrSelf         = errors.New("不能添加自己为好友")
	ErrNotFound     = errors.New("用户不存在")
	ErrNoRequest    = errors.New("没有待处理的好友申请")
	ErrNotFriends   = errors.New("只有好友之间可以发送私信")
	ErrEmptyMessage = errors.New("消息内容不能为空")
)

type Relation string

const (
	RelationNone       Relation = "none"
	RelationPendingIn  Relation = "pending_in"  // 对方向我发起申请
	RelationPendingOut Relation = "pending_out" // 我发起了申请，待对方处理
	RelationAccepted   Relation = "accepted"
)

type Friend struct {
	ID        uint64    `json:"id"`
	Nickname  string    `json:"nickname"`
	Username  string    `json:"username"`
	AvatarURL string    `json:"avatar"`
	Since     time.Time `json:"since"`
	Remark    string    `json:"remark"`
}

type Request struct {
	ID          uint64    `json:"id"`
	RequesterID uint64    `json:"requesterId"`
	Requester   string    `json:"requester"`
	AvatarURL   string    `json:"avatar"`
	CreatedAt   time.Time `json:"createdAt"`
}

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

// Relation reports how the caller relates to the other account. Rows are
// symmetric: either direction of a pending pair is surfaced.
func (r *Repository) Relation(ctx context.Context, me, other uint64) (Relation, error) {
	if me == other {
		return RelationNone, nil
	}
	var status string
	var requester int64
	err := r.db.QueryRowContext(ctx,
		`SELECT status, requester_id FROM friendships
		 WHERE (requester_id = ? AND addressee_id = ?) OR (requester_id = ? AND addressee_id = ?)`,
		me, other, other, me).Scan(&status, &requester)
	if errors.Is(err, sql.ErrNoRows) {
		return RelationNone, nil
	}
	if err != nil {
		return RelationNone, err
	}
	switch status {
	case "accepted":
		return RelationAccepted, nil
	case "pending":
		if int64(me) == requester {
			return RelationPendingOut, nil
		}
		return RelationPendingIn, nil
	}
	return RelationNone, nil
}

// SendRequest files a friend request; accepted pairs stay untouched. A
// declined pair can be re-requested (the row flips back to pending).
func (r *Repository) SendRequest(ctx context.Context, requester, addressee uint64) (Relation, error) {
	return r.sendRequest(ctx, requester, addressee)
}

// Respond accepts or declines a pending request addressed to me.
func (r *Repository) Respond(ctx context.Context, me, requesterID uint64, accept bool) error {
	return r.respond(ctx, me, requesterID, accept, "")
}

// Remove deletes the friendship regardless of who created it.
func (r *Repository) Remove(ctx context.Context, me, other uint64) error {
	return r.remove(ctx, me, other)
}

const friendColumns = `u.id, COALESCE(NULLIF(u.nickname, ''), u.username, ''), u.username, COALESCE(u.avatar_url, '')`

func scanFriends(rows *sql.Rows) ([]Friend, error) {
	defer rows.Close()
	out := make([]Friend, 0, 16)
	for rows.Next() {
		var item Friend
		if err := rows.Scan(&item.ID, &item.Nickname, &item.Username, &item.AvatarURL, &item.Since, &item.Remark); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// List returns accepted friends ordered by nickname.
func (r *Repository) List(ctx context.Context, me uint64) ([]Friend, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+friendColumns+`, f.responded_at, COALESCE(n.remark,'') FROM friendships f
		 JOIN users u ON u.id = CASE WHEN f.requester_id = ? THEN f.addressee_id ELSE f.requester_id END
		 LEFT JOIN friend_notes n ON n.owner_id=? AND n.friend_id=u.id
		 WHERE (f.requester_id = ? OR f.addressee_id = ?) AND f.status = 'accepted'
		 ORDER BY 2`, me, me, me, me)
	if err != nil {
		return nil, err
	}
	return scanFriends(rows)
}

// Pending lists the requests waiting for my answer.
func (r *Repository) Pending(ctx context.Context, me uint64) ([]Request, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT f.id, f.requester_id, COALESCE(NULLIF(u.nickname, ''), u.username, ''), COALESCE(u.avatar_url, ''), f.created_at
		 FROM friendships f JOIN users u ON u.id = f.requester_id
		 WHERE f.addressee_id = ? AND f.status = 'pending' ORDER BY f.created_at DESC`, me)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Request, 0, 8)
	for rows.Next() {
		var item Request
		if err := rows.Scan(&item.ID, &item.RequesterID, &item.Requester, &item.AvatarURL, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// SendMessage delivers a private note between accepted friends through the
// shared messages table so the existing inbox renders it.
func (r *Repository) SendMessage(ctx context.Context, sender, receiver uint64, content string, notify func(ctx context.Context, senderID, receiverID uint64, subject, body string) error) error {
	content = strings.TrimSpace(content)
	if content == "" {
		return ErrEmptyMessage
	}
	if len([]rune(content)) > 2000 {
		return fmt.Errorf("消息内容过长（最多 2000 字）")
	}
	relation, err := r.Relation(ctx, sender, receiver)
	if err != nil {
		return err
	}
	if relation != RelationAccepted {
		return ErrNotFriends
	}
	return notify(ctx, sender, receiver, "好友私信", content)
}
