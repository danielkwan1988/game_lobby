package developer

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

var (
	ErrNotFound        = errors.New("application not found")
	ErrAlreadyPending  = errors.New("an application is already under review")
	ErrAlreadyApproved = errors.New("developer access already granted")
	ErrEmptyReason     = errors.New("reason is required")
	ErrRejectReason    = errors.New("a reject reason is required")
	ErrAlreadyReviewed = errors.New("application already reviewed")
)

type Status string

const (
	StatusNone     Status = "none"
	StatusPending  Status = "pending"
	StatusApproved Status = "approved"
	StatusRejected Status = "rejected"
)

type Application struct {
	ID           uint64     `json:"id"`
	UserID       uint64     `json:"userId"`
	Nickname     string     `json:"nickname"`
	Reason       string     `json:"reason"`
	Experience   string     `json:"experience"`
	Status       Status     `json:"status"`
	RejectReason string     `json:"rejectReason"`
	ReviewedBy   *uint64    `json:"reviewedBy"`
	ReviewedAt   *time.Time `json:"reviewedAt"`
	CreatedAt    time.Time  `json:"createdAt"`
}

type State struct {
	Status        Status `json:"status"`
	IsDeveloper   bool   `json:"isDeveloper"`
	Reason        string `json:"reason"`
	RejectReason  string `json:"rejectReason"`
	ApplicationID uint64 `json:"applicationId"`
	CanApply      bool   `json:"canApply"`
}

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

const applicationColumns = `a.id, a.user_id, COALESCE(u.nickname, u.username, ''), a.reason,
	COALESCE(a.experience, ''), a.status, COALESCE(a.reject_reason, ''),
	a.reviewed_by, a.reviewed_at, a.created_at`

func scanApplications(rows *sql.Rows) ([]Application, error) {
	defer rows.Close()
	applications := make([]Application, 0, 16)
	for rows.Next() {
		var item Application
		var status string
		var reviewedBy sql.NullInt64
		var reviewedAt sql.NullTime
		err := rows.Scan(&item.ID, &item.UserID, &item.Nickname, &item.Reason, &item.Experience,
			&status, &item.RejectReason, &reviewedBy, &reviewedAt, &item.CreatedAt)
		if err != nil {
			return nil, err
		}
		item.Status = Status(status)
		if reviewedBy.Valid {
			value := uint64(reviewedBy.Int64)
			item.ReviewedBy = &value
		}
		if reviewedAt.Valid {
			value := reviewedAt.Time
			item.ReviewedAt = &value
		}
		applications = append(applications, item)
	}
	return applications, rows.Err()
}

// Apply records a fresh application. Unlike the original design the table keeps
// history, so a rejected user may apply again; only one pending row is allowed.
func (r *Repository) Apply(ctx context.Context, userID uint64, reason, experience string) (Application, error) {
	reason = strings.TrimSpace(reason)
	experience = strings.TrimSpace(experience)
	if reason == "" {
		return Application{}, ErrEmptyReason
	}
	if len([]rune(reason)) > 2000 || len([]rune(experience)) > 4000 {
		return Application{}, errors.New("reason or experience too long")
	}

	var isDeveloper int
	if err := r.db.QueryRowContext(ctx, `SELECT is_developer FROM users WHERE id = ?`, userID).Scan(&isDeveloper); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Application{}, ErrNotFound
		}
		return Application{}, err
	}
	if isDeveloper != 0 {
		return Application{}, ErrAlreadyApproved
	}

	var pending int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM developer_applications WHERE user_id = ? AND status = 'pending'`,
		userID).Scan(&pending); err != nil {
		return Application{}, err
	}
	if pending > 0 {
		return Application{}, ErrAlreadyPending
	}

	result, err := r.db.ExecContext(ctx,
		`INSERT INTO developer_applications (user_id, reason, experience, status) VALUES (?, ?, ?, 'pending')`,
		userID, reason, nullable(experience))
	if err != nil {
		return Application{}, err
	}
	if _, err := r.db.ExecContext(ctx,
		`UPDATE users SET developer_apply_status = 'pending' WHERE id = ?`, userID); err != nil {
		return Application{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Application{}, err
	}
	return r.FindByID(ctx, uint64(id))
}

// Review approves or rejects an application and syncs the user's privileges.
func (r *Repository) Review(ctx context.Context, applicationID, reviewerID uint64, status Status, rejectReason string) (Application, error) {
	rejectReason = strings.TrimSpace(rejectReason)
	if status != StatusApproved && status != StatusRejected {
		return Application{}, errors.New("status must be approved or rejected")
	}
	if status == StatusRejected && rejectReason == "" {
		return Application{}, ErrRejectReason
	}

	application, err := r.FindByID(ctx, applicationID)
	if err != nil {
		return Application{}, err
	}
	if application.Status != StatusPending {
		return Application{}, ErrAlreadyReviewed
	}

	now := time.Now().UTC()
	transaction, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Application{}, err
	}
	defer transaction.Rollback()

	if _, err := transaction.ExecContext(ctx,
		`UPDATE developer_applications SET status = ?, reject_reason = ?, reviewed_by = ?, reviewed_at = ? WHERE id = ?`,
		string(status), nullable(rejectReason), reviewerID, now, applicationID); err != nil {
		return Application{}, err
	}

	if status == StatusApproved {
		if _, err := transaction.ExecContext(ctx,
			`UPDATE users SET is_developer = 1, developer_since = ?, developer_apply_status = 'approved' WHERE id = ?`,
			now, application.UserID); err != nil {
			return Application{}, err
		}
	} else {
		if _, err := transaction.ExecContext(ctx,
			`UPDATE users SET is_developer = 0, developer_apply_status = 'rejected' WHERE id = ?`,
			application.UserID); err != nil {
			return Application{}, err
		}
	}

	if err := transaction.Commit(); err != nil {
		return Application{}, err
	}
	return r.FindByID(ctx, applicationID)
}

func (r *Repository) FindByID(ctx context.Context, id uint64) (Application, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+applicationColumns+` FROM developer_applications a
		 LEFT JOIN users u ON u.id = a.user_id WHERE a.id = ?`, id)
	if err != nil {
		return Application{}, err
	}
	applications, err := scanApplications(rows)
	if err != nil {
		return Application{}, err
	}
	if len(applications) == 0 {
		return Application{}, ErrNotFound
	}
	return applications[0], nil
}

// StateFor powers the "我的 / 开发者申请" panel.
func (r *Repository) StateFor(ctx context.Context, userID uint64) (State, error) {
	var isDeveloper int
	var applyStatus string
	err := r.db.QueryRowContext(ctx,
		`SELECT is_developer, developer_apply_status FROM users WHERE id = ?`, userID).
		Scan(&isDeveloper, &applyStatus)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return State{}, ErrNotFound
		}
		return State{}, err
	}

	state := State{Status: Status(applyStatus), IsDeveloper: isDeveloper != 0}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+applicationColumns+` FROM developer_applications a
		 LEFT JOIN users u ON u.id = a.user_id
		 WHERE a.user_id = ? ORDER BY a.created_at DESC, a.id DESC LIMIT 1`, userID)
	if err != nil {
		return State{}, err
	}
	applications, err := scanApplications(rows)
	if err != nil {
		return State{}, err
	}
	if len(applications) > 0 {
		latest := applications[0]
		state.ApplicationID = latest.ID
		state.Reason = latest.Reason
		state.RejectReason = latest.RejectReason
		state.Status = latest.Status
	}
	state.CanApply = !state.IsDeveloper && state.Status != StatusPending
	return state, nil
}

func (r *Repository) List(ctx context.Context, status Status, page, pageSize int) (int, []Application, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	where := ``
	args := []any{}
	if status != "" && status != "all" {
		where = `WHERE a.status = ?`
		args = append(args, string(status))
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM developer_applications a `+where, args...).Scan(&total); err != nil {
		return 0, nil, err
	}
	query := `SELECT ` + applicationColumns + ` FROM developer_applications a
		LEFT JOIN users u ON u.id = a.user_id ` + where +
		` ORDER BY a.created_at DESC, a.id DESC LIMIT ? OFFSET ?`
	rows, err := r.db.QueryContext(ctx, query, append(append([]any{}, args...), pageSize, (page-1)*pageSize)...)
	if err != nil {
		return 0, nil, err
	}
	applications, err := scanApplications(rows)
	if err != nil {
		return 0, nil, err
	}
	return total, applications, nil
}

func (r *Repository) PendingCount(ctx context.Context) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM developer_applications WHERE status = 'pending'`).Scan(&count)
	return count, err
}

func nullable(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
