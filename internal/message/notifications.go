package message

import (
	"context"
	"database/sql"
	"encoding/json"
)

type Executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func Insert(ctx context.Context, db Executor, sender uint64, receiver *uint64, kind Type, subject, content, reference, actionStatus string, data map[string]any) (uint64, error) {
	var from any
	if sender != 0 {
		from = sender
	}
	direction := "to_user"
	if receiver == nil {
		direction = "to_admin"
	}
	body, err := json.Marshal(data)
	if err != nil {
		return 0, err
	}
	result, err := db.ExecContext(ctx, `INSERT INTO messages (sender_id,receiver_id,direction,type,category,subject,content,metadata,reference_id,action_status,status) VALUES (?,?,?,'system',?,?,?,?,?,?,'unread')`, from, receiver, direction, string(kind), subject, content, string(body), reference, actionStatus)
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	return uint64(id), err
}

func (r *Repository) NotifyKind(ctx context.Context, sender, receiver uint64, kind Type, subject, content string, data map[string]any) (Message, error) {
	id, err := Insert(ctx, r.db, sender, &receiver, kind, subject, content, "", "", data)
	if err != nil {
		return Message{}, err
	}
	return r.FindByID(ctx, id)
}
func (r *Repository) SubmitGame(ctx context.Context, sender uint64, gameID, version, name string) error {
	_, err := Insert(ctx, r.db, sender, nil, TypeGameSubmission, "游戏上架提交", name+" "+version+" 已提交，请审核上架。", gameID, "", map[string]any{"gameId": gameID, "version": version})
	return err
}
func (r *Repository) AccountInbox(ctx context.Context, id uint64, admin bool, status string, page, size int, kind Type) (Page, error) {
	if !admin {
		return r.Inbox(ctx, id, status, page, size, kind)
	}
	page, size = normalisePaging(page, size)
	where := `WHERE (m.receiver_id=? OR m.direction='to_admin')`
	args := []any{id}
	if status != "" && status != "all" {
		where += ` AND m.status=?`
		args = append(args, status)
	}
	if kind != "" {
		where += ` AND COALESCE(NULLIF(m.category,''),m.type)=?`
		args = append(args, string(kind))
	}
	return r.pagedQuery(ctx, where, args, page, size)
}
