package friends

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
)

func lockPair(ctx context.Context, tx *sql.Tx, a, b uint64) error {
	_, err := tx.ExecContext(ctx, `UPDATE users SET updated_at=updated_at WHERE id IN (?,?)`, min(a, b), max(a, b))
	return err
}
func name(ctx context.Context, tx *sql.Tx, id uint64) (string, error) {
	var n string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(nickname,''),username,'') FROM users WHERE id=?`, id).Scan(&n)
	return n, err
}
func (r *Repository) sendRequest(ctx context.Context, a, b uint64) (Relation, error) {
	if a == b {
		return RelationNone, ErrSelf
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return RelationNone, err
	}
	defer tx.Rollback()
	if err = lockPair(ctx, tx, a, b); err != nil {
		return RelationNone, err
	}
	if _, err = name(ctx, tx, b); errors.Is(err, sql.ErrNoRows) {
		return RelationNone, ErrNotFound
	} else if err != nil {
		return RelationNone, err
	}
	var id, requester uint64
	var status string
	err = tx.QueryRowContext(ctx, `SELECT id,requester_id,status FROM friendships WHERE (requester_id=? AND addressee_id=?) OR (requester_id=? AND addressee_id=?)`, a, b, b, a).Scan(&id, &requester, &status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return RelationNone, err
	}
	if status == "accepted" {
		return RelationAccepted, nil
	}
	if status == "pending" {
		if requester == a {
			return RelationPendingOut, nil
		}
		return RelationPendingIn, nil
	}
	if id != 0 {
		if _, err = tx.ExecContext(ctx, `DELETE FROM friendships WHERE id=?`, id); err != nil {
			return RelationNone, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO friendships (requester_id,addressee_id,status) VALUES (?,?,'pending')`, a, b)
	if err != nil {
		return RelationNone, err
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return RelationNone, err
	}
	who, err := name(ctx, tx, a)
	if err != nil {
		return RelationNone, err
	}
	_, err = message.Insert(ctx, tx, a, &b, message.TypeFriendRequest, "好友申请", who+" 请求添加你为好友。", strconv.FormatInt(newID, 10), "pending", map[string]any{"userId": a, "requestId": newID})
	if err != nil {
		return RelationNone, err
	}
	return RelationPendingOut, tx.Commit()
}

func (r *Repository) respond(ctx context.Context, me, requester uint64, accept bool, expected string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockPair(ctx, tx, me, requester); err != nil {
		return err
	}
	var id uint64
	err = tx.QueryRowContext(ctx, `SELECT id FROM friendships WHERE requester_id=? AND addressee_id=? AND status='pending'`, requester, me).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoRequest
	}
	if err != nil {
		return err
	}
	reference := strconv.FormatUint(id, 10)
	if expected != "" && expected != reference {
		return ErrNoRequest
	}
	state := "declined"
	text := "拒绝了你的好友申请。"
	if accept {
		state = "accepted"
		text = "同意了你的好友申请，现在可以互发私信了。"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE friendships SET status=?,responded_at=? WHERE id=?`, state, time.Now().UTC(), id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE messages SET action_status=?,status='read',read_at=? WHERE receiver_id=? AND sender_id=? AND COALESCE(NULLIF(category,''),type)='friend_request' AND (reference_id=? OR reference_id='')`, state, time.Now().UTC(), me, requester, reference); err != nil {
		return err
	}
	who, err := name(ctx, tx, me)
	if err != nil {
		return err
	}
	_, err = message.Insert(ctx, tx, me, &requester, message.TypeSystem, "好友申请处理结果", who+text, "", "", map[string]any{"userId": me})
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) RespondMessage(ctx context.Context, me, messageID uint64, accept bool) error {
	item, err := message.NewRepository(r.db).FindByID(ctx, messageID)
	if err != nil {
		return err
	}
	if item.ReceiverID == nil || *item.ReceiverID != me || item.SenderID == nil || item.Type != message.TypeFriendRequest {
		return message.ErrForbidden
	}
	if item.ActionStatus != "" && item.ActionStatus != "pending" {
		return ErrNoRequest
	}
	return r.respond(ctx, me, *item.SenderID, accept, item.ReferenceID)
}

func (r *Repository) remove(ctx context.Context, me, other uint64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockPair(ctx, tx, me, other); err != nil {
		return err
	}
	var accepted int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM friendships WHERE status='accepted' AND ((requester_id=? AND addressee_id=?) OR (requester_id=? AND addressee_id=?))`, me, other, other, me).Scan(&accepted); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM friendships WHERE (requester_id=? AND addressee_id=?) OR (requester_id=? AND addressee_id=?)`, me, other, other, me); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM friend_notes WHERE (owner_id=? AND friend_id=?) OR (owner_id=? AND friend_id=?)`, me, other, other, me); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE messages SET action_status='expired' WHERE category='friend_request' AND action_status='pending' AND ((sender_id=? AND receiver_id=?) OR (sender_id=? AND receiver_id=?))`, me, other, other, me); err != nil {
		return err
	}
	if accepted > 0 {
		who, e := name(ctx, tx, me)
		if e != nil {
			return e
		}
		if _, err = message.Insert(ctx, tx, me, &other, message.TypeFriendRemoved, "好友删除", who+" 已解除与你的好友关系。", "", "", map[string]any{"userId": me}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) SetRemark(ctx context.Context, me, other uint64, remark string) error {
	remark = strings.TrimSpace(remark)
	if len([]rune(remark)) > 80 {
		return fmt.Errorf("备注最多80字")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockPair(ctx, tx, me, other); err != nil {
		return err
	}
	var n int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM friendships WHERE status='accepted' AND ((requester_id=? AND addressee_id=?) OR (requester_id=? AND addressee_id=?))`, me, other, other, me).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFriends
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM friend_notes WHERE owner_id=? AND friend_id=?`, me, other); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO friend_notes (owner_id,friend_id,remark) VALUES (?,?,?)`, me, other, remark); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) Search(ctx context.Context, me uint64, q string) ([]Friend, error) {
	q = strings.TrimSpace(q)
	out := []Friend{}
	if len([]rune(q)) < 2 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+friendColumns+` FROM users u WHERE u.id<>? AND u.status='active' AND (u.username LIKE ? OR u.nickname LIKE ?) ORDER BY u.id LIMIT 20`, me, "%"+q+"%", "%"+q+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f Friend
		if err = rows.Scan(&f.ID, &f.Nickname, &f.Username, &f.AvatarURL); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
