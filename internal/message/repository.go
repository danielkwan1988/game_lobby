package message

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrNotFound  = errors.New("message not found")
	ErrForbidden = errors.New("message does not belong to the caller")
	ErrEmptyBody = errors.New("subject and content are required")
)

type Type string

const (
	TypeGeneral        Type = "general"
	TypeDeveloperApply Type = "developer_apply"
	TypeSystem         Type = "system"
	TypeFriendMessage  Type = "friend_message"
	TypeFriendRequest  Type = "friend_request"
	TypeFriendRemoved  Type = "friend_removed"
	TypeRoomInvitation Type = "room_invitation"
	TypeGameSubmission Type = "game_submission"
	TypeGameApproved   Type = "game_approved"
)

type Direction string

const (
	ToAdmin Direction = "to_admin"
	ToUser  Direction = "to_user"
)

type Message struct {
	ID           uint64         `json:"id"`
	SenderID     *uint64        `json:"senderId"`
	SenderName   string         `json:"senderName"`
	ReceiverID   *uint64        `json:"receiverId"`
	ParentID     *uint64        `json:"parentId"`
	Direction    Direction      `json:"direction"`
	Type         Type           `json:"type"`
	Subject      string         `json:"subject"`
	Content      string         `json:"content"`
	Status       string         `json:"status"`
	CreatedAt    time.Time      `json:"createdAt"`
	ReadAt       *time.Time     `json:"readAt"`
	SenderAvatar string         `json:"senderAvatar"`
	Data         map[string]any `json:"data"`
	ReferenceID  string         `json:"referenceId"`
	ActionStatus string         `json:"actionStatus"`
}

type Page struct {
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
	Messages []Message `json:"messages"`
}

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

const messageColumns = `m.id, m.sender_id, m.receiver_id, m.parent_id, m.direction, COALESCE(NULLIF(m.category,''),m.type),
	m.subject, m.content, m.status, m.created_at, m.read_at,
	COALESCE(NULLIF(u.nickname,''), u.username, ''), COALESCE(u.avatar_url,''), m.metadata, m.reference_id, m.action_status`

func scanMessages(rows *sql.Rows) ([]Message, error) {
	defer rows.Close()
	messages := make([]Message, 0, 16)
	for rows.Next() {
		var item Message
		var senderID, receiverID, parentID sql.NullInt64
		var direction, kind string
		var readAt sql.NullTime
		var metadata sql.NullString
		err := rows.Scan(&item.ID, &senderID, &receiverID, &parentID, &direction, &kind,
			&item.Subject, &item.Content, &item.Status, &item.CreatedAt, &readAt, &item.SenderName, &item.SenderAvatar, &metadata, &item.ReferenceID, &item.ActionStatus)
		if err != nil {
			return nil, err
		}
		if senderID.Valid {
			value := uint64(senderID.Int64)
			item.SenderID = &value
		}
		if receiverID.Valid {
			value := uint64(receiverID.Int64)
			item.ReceiverID = &value
		}
		if parentID.Valid {
			value := uint64(parentID.Int64)
			item.ParentID = &value
		}
		if readAt.Valid {
			value := readAt.Time
			item.ReadAt = &value
		}
		item.Direction = Direction(direction)
		item.Type = Type(kind)
		item.Data = map[string]any{}
		if metadata.Valid {
			_ = json.Unmarshal([]byte(metadata.String), &item.Data)
		}
		messages = append(messages, item)
	}
	return messages, rows.Err()
}

// SendToAdmin files a user message for the super admin group. receiver_id stays
// NULL so no specific admin id is hardcoded.
func (r *Repository) SendToAdmin(ctx context.Context, senderID uint64, kind Type, subject, content string) (Message, error) {
	subject = strings.TrimSpace(subject)
	content = strings.TrimSpace(content)
	if subject == "" || content == "" {
		return Message{}, ErrEmptyBody
	}
	if len([]rune(subject)) > 200 {
		return Message{}, fmt.Errorf("subject must be at most 200 characters")
	}
	if len([]rune(content)) > 5000 {
		return Message{}, fmt.Errorf("content must be at most 5000 characters")
	}
	switch kind {
	case TypeGeneral, TypeDeveloperApply:
	default:
		kind = TypeGeneral
	}
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO messages (sender_id, receiver_id, direction, type, subject, content, status)
		 VALUES (?, NULL, 'to_admin', ?, ?, ?, 'unread')`,
		senderID, string(kind), subject, content)
	if err != nil {
		return Message{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Message{}, err
	}
	return r.FindByID(ctx, uint64(id))
}

// Reply lets an admin answer a thread; the answer is addressed to the sender.
func (r *Repository) Reply(ctx context.Context, adminID, parentID uint64, content string) (Message, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return Message{}, ErrEmptyBody
	}
	parent, err := r.FindByID(ctx, parentID)
	if err != nil {
		return Message{}, err
	}
	if parent.SenderID == nil {
		return Message{}, fmt.Errorf("original message has no sender to reply to")
	}
	subject := parent.Subject
	if !strings.HasPrefix(subject, "回复：") {
		subject = "回复：" + subject
	}
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO messages (sender_id, receiver_id, parent_id, direction, type, subject, content, status)
		 VALUES (?, ?, ?, 'to_user', 'system', ?, ?, 'unread')`,
		adminID, *parent.SenderID, parentID, subject, content)
	if err != nil {
		return Message{}, err
	}
	if _, err := r.db.ExecContext(ctx,
		`UPDATE messages SET status = 'replied' WHERE id = ?`, parentID); err != nil {
		return Message{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Message{}, err
	}
	return r.FindByID(ctx, uint64(id))
}

// Notify pushes a system message straight to one user. Used by review
// outcomes and other automated announcements.
func (r *Repository) Notify(ctx context.Context, senderID, receiverID uint64, subject, content string) (Message, error) {
	subject = strings.TrimSpace(subject)
	content = strings.TrimSpace(content)
	if subject == "" || content == "" {
		return Message{}, ErrEmptyBody
	}
	result, err := r.db.ExecContext(ctx,
		`INSERT INTO messages (sender_id, receiver_id, direction, type, subject, content, status)
		 VALUES (?, ?, 'to_user', 'system', ?, ?, 'unread')`,
		senderID, receiverID, subject, content)
	if err != nil {
		return Message{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Message{}, err
	}
	return r.FindByID(ctx, uint64(id))
}

func (r *Repository) FindByID(ctx context.Context, id uint64) (Message, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+messageColumns+` FROM messages m LEFT JOIN users u ON u.id = m.sender_id WHERE m.id = ?`, id)
	if err != nil {
		return Message{}, err
	}
	messages, err := scanMessages(rows)
	if err != nil {
		return Message{}, err
	}
	if len(messages) == 0 {
		return Message{}, ErrNotFound
	}
	return messages[0], nil
}

// Inbox returns messages addressed to one user (admin replies and system notes).
func (r *Repository) Inbox(ctx context.Context, userID uint64, status string, page, pageSize int, kinds ...Type) (Page, error) {
	page, pageSize = normalisePaging(page, pageSize)
	where := `WHERE m.receiver_id = ?`
	args := []any{userID}
	if len(kinds) > 0 && kinds[0] != "" {
		where += ` AND COALESCE(NULLIF(m.category,''),m.type)=?`
		args = append(args, string(kinds[0]))
	}
	if status != "" && status != "all" {
		where += ` AND m.status = ?`
		args = append(args, status)
	}
	return r.pagedQuery(ctx, where, args, page, pageSize)
}

// Outbox returns the threads a user started.
func (r *Repository) Outbox(ctx context.Context, userID uint64, page, pageSize int, kinds ...Type) (Page, error) {
	page, pageSize = normalisePaging(page, pageSize)
	where, args := `WHERE m.sender_id = ?`, []any{userID}
	if len(kinds) > 0 && kinds[0] != "" {
		where += ` AND COALESCE(NULLIF(m.category,''),m.type)=?`
		args = append(args, string(kinds[0]))
	}
	return r.pagedQuery(ctx, where, args, page, pageSize)
}

// AdminInbox lists everything users sent to the admin group.
func (r *Repository) AdminInbox(ctx context.Context, kind Type, status string, page, pageSize int) (Page, error) {
	page, pageSize = normalisePaging(page, pageSize)
	where := `WHERE m.direction = 'to_admin'`
	args := []any{}
	if kind != "" {
		where += ` AND COALESCE(NULLIF(m.category,''),m.type) = ?`
		args = append(args, string(kind))
	}
	if status != "" && status != "all" {
		where += ` AND m.status = ?`
		args = append(args, status)
	}
	return r.pagedQuery(ctx, where, args, page, pageSize)
}

func (r *Repository) pagedQuery(ctx context.Context, where string, args []any, page, pageSize int) (Page, error) {
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages m `+where, args...).Scan(&total); err != nil {
		return Page{}, err
	}
	query := `SELECT ` + messageColumns + ` FROM messages m LEFT JOIN users u ON u.id = m.sender_id ` +
		where + ` ORDER BY m.created_at DESC, m.id DESC LIMIT ? OFFSET ?`
	rows, err := r.db.QueryContext(ctx, query, append(append([]any{}, args...), pageSize, (page-1)*pageSize)...)
	if err != nil {
		return Page{}, err
	}
	messages, err := scanMessages(rows)
	if err != nil {
		return Page{}, err
	}
	return Page{Total: total, Page: page, PageSize: pageSize, Messages: messages}, nil
}

// MarkRead is scoped to the caller unless the caller is an admin.
func (r *Repository) MarkRead(ctx context.Context, id uint64, userID uint64, isAdmin bool) error {
	item, err := r.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if !isAdmin {
		if item.ReceiverID == nil || *item.ReceiverID != userID {
			return ErrForbidden
		}
	}
	_, err = r.db.ExecContext(ctx,
		`UPDATE messages SET status = 'read', read_at = ? WHERE id = ? AND status = 'unread'`,
		time.Now().UTC(), id)
	return err
}

func (r *Repository) UnreadCount(ctx context.Context, userID uint64) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages WHERE receiver_id = ? AND status = 'unread'`, userID).Scan(&count)
	return count, err
}

func (r *Repository) AdminUnreadCount(ctx context.Context) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages WHERE direction = 'to_admin' AND status = 'unread'`).Scan(&count)
	return count, err
}

func normalisePaging(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 10
	}
	return page, pageSize
}
