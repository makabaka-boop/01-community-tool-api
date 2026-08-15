package internal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Service holds the business logic and is the only layer that writes to the DB.
type Service struct {
	db     *sql.DB
	logger *slog.Logger
}

func NewService(db *sql.DB, logger *slog.Logger) *Service {
	return &Service{db: db, logger: logger}
}

// txRunner runs fn inside a write transaction (BEGIN IMMEDIATE) so that all
// inventory mutations are serialised and atomic.
func (s *Service) txRun(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// audit writes an audit log row within an open transaction. The error is
// returned rather than ignored so callers can abort the transaction when the
// audit write fails, keeping the audited operation and its audit record atomic:
// either both commit or both roll back.
func (s *Service) audit(tx *sql.Tx, op, etype string, eid int64, detail string) error {
	_, err := tx.Exec(
		"INSERT INTO operation_logs(operation_type, entity_type, entity_id, operator, detail, created_at) VALUES(?,?,?,?,?,?)",
		op, etype, eid, "system", detail, nowTS(),
	)
	return err
}

// ---------- pagination helpers ----------

// itoa is a stdlib-free int->string for embedding constants into SQL.
func itoa(n int) string { return strconv.Itoa(n) }

func clampPage(p int) int {
	if p < 1 {
		return 1
	}
	return p
}

func clampPageSize(ps int) int {
	if ps < 1 {
		return 10
	}
	if ps > 100 {
		return 100
	}
	return ps
}

func totalPage(total, size int) int {
	if size == 0 {
		return 0
	}
	return (total + size - 1) / size
}

// ---------- Categories ----------

func (s *Service) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, name, description, created_at FROM categories WHERE deleted_at='' ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Description, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) GetCategory(ctx context.Context, id int64) (Category, error) {
	var c Category
	err := s.db.QueryRowContext(ctx,
		"SELECT id, name, description, created_at FROM categories WHERE id=? AND deleted_at=''", id).
		Scan(&c.ID, &c.Name, &c.Description, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

type CategoryInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (s *Service) CreateCategory(ctx context.Context, in CategoryInput) (Category, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Category{}, ErrInvalidParam
	}
	c := Category{Name: name, Description: in.Description, CreatedAt: nowTS()}
	err := s.txRun(ctx, func(tx *sql.Tx) error {
		var existingID int64
		var deletedAt string
		err := tx.QueryRowContext(ctx, "SELECT id, deleted_at FROM categories WHERE name=?", name).Scan(&existingID, &deletedAt)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			res, err := tx.ExecContext(ctx,
				"INSERT INTO categories(name, description, created_at, deleted_at) VALUES(?,?,?, '')",
				c.Name, c.Description, c.CreatedAt)
			if err != nil {
				return err
			}
			c.ID, _ = res.LastInsertId()
		case err != nil:
			return err
		case deletedAt == "":
			return NewAppError(CodeConflict, 409, "分类名称已存在")
		default:
			if _, err := tx.ExecContext(ctx,
				"UPDATE categories SET description=?, created_at=?, deleted_at='' WHERE id=? AND deleted_at<>''",
				c.Description, c.CreatedAt, existingID); err != nil {
				return err
			}
			c.ID = existingID
		}
		return s.audit(tx, "create", "category", c.ID, "name="+c.Name)
	})
	if err != nil {
		return Category{}, err
	}
	return c, nil
}

func (s *Service) UpdateCategory(ctx context.Context, id int64, in CategoryInput) (Category, error) {
	if strings.TrimSpace(in.Name) == "" {
		return Category{}, ErrInvalidParam
	}
	_, err := s.db.ExecContext(ctx,
		"UPDATE categories SET name=?, description=? WHERE id=? AND deleted_at=''",
		strings.TrimSpace(in.Name), in.Description, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Category{}, NewAppError(CodeConflict, 409, "分类名称已存在")
		}
		return Category{}, err
	}
	c, err := s.GetCategory(ctx, id)
	if err == nil {
		s.audit2(ctx, "update", "category", id, "name="+c.Name)
	}
	return c, err
}

func (s *Service) DeleteCategory(ctx context.Context, id int64) error {
	return s.txRun(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM categories WHERE id=? AND deleted_at=''", id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}
		var referenced int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM tools WHERE category_id=? AND deleted_at=''", id).Scan(&referenced); err != nil {
			return err
		}
		if referenced > 0 {
			return NewAppError(CodeConflict, 409, fmt.Sprintf("分类仍被 %d 个工具引用，无法删除", referenced))
		}
		result, err := tx.ExecContext(ctx, "UPDATE categories SET deleted_at=? WHERE id=? AND deleted_at=''", nowTS(), id)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrNotFound
		}
		return s.audit(tx, "delete", "category", id, "")
	})
}

// audit2 logs outside a transaction (for simple CRUD).
func (s *Service) audit2(ctx context.Context, op, etype string, eid int64, detail string) {
	_, _ = s.db.ExecContext(ctx,
		"INSERT INTO operation_logs(operation_type, entity_type, entity_id, operator, detail, created_at) VALUES(?,?,?,?,?,?)",
		op, etype, eid, "system", detail, nowTS())
}

// ---------- Users ----------

func (s *Service) ListUsers(ctx context.Context, q BorrowQuery) (PagedResult[User], error) {
	q.Page = clampPage(q.Page)
	q.PageSize = clampPageSize(q.PageSize)
	var total int
	var where strings.Builder
	where.WriteString(" WHERE u.deleted_at=''")
	args := []any{}
	if q.Status == "enabled" || q.Status == "disabled" {
		where.WriteString(" AND u.enabled=?")
		args = append(args, q.Status == "enabled")
	}
	if q.UserID != 0 {
		where.WriteString(" AND u.id=?")
		args = append(args, q.UserID)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users u"+where.String(), args...).Scan(&total); err != nil {
		return PagedResult[User]{}, err
	}
	listSQL := "SELECT u.id, u.name, u.phone, u.enabled, COALESCE(c.score," + itoa(CreditBaseScore) + "), u.created_at, u.updated_at FROM users u LEFT JOIN credit_accounts c ON c.user_id=u.id" + where.String()
	args2 := append([]any{}, args...)
	listSQL += " ORDER BY u.id DESC LIMIT ? OFFSET ?"
	args2 = append(args2, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := s.db.QueryContext(ctx, listSQL, args2...)
	if err != nil {
		return PagedResult[User]{}, err
	}
	defer rows.Close()
	items := []User{}
	for rows.Next() {
		var u User
		var en int
		if err := rows.Scan(&u.ID, &u.Name, &u.Phone, &en, &u.Score, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return PagedResult[User]{}, err
		}
		u.Enabled = en == 1
		u.CreditLevel = CreditLevel(u.Score)
		items = append(items, u)
	}
	return PagedResult[User]{Items: items, Page: Pagination{Page: q.Page, PageSize: q.PageSize, Total: total, TotalPage: totalPage(total, q.PageSize)}}, rows.Err()
}

func (s *Service) GetUser(ctx context.Context, id int64) (User, error) {
	var u User
	var en int
	err := s.db.QueryRowContext(ctx,
		"SELECT u.id, u.name, u.phone, u.enabled, COALESCE(c.score,"+itoa(CreditBaseScore)+"), u.created_at, u.updated_at FROM users u LEFT JOIN credit_accounts c ON c.user_id=u.id WHERE u.id=? AND u.deleted_at=''", id).
		Scan(&u.ID, &u.Name, &u.Phone, &en, &u.Score, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.Enabled = en == 1
	u.CreditLevel = CreditLevel(u.Score)
	return u, err
}

type UserInput struct {
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Enabled *bool  `json:"enabled"`
}

func (s *Service) CreateUser(ctx context.Context, in UserInput) (User, error) {
	if strings.TrimSpace(in.Name) == "" {
		return User{}, ErrInvalidParam
	}
	enabled := 1
	if in.Enabled != nil && !*in.Enabled {
		enabled = 0
	}
	ts := nowTS()
	var u User
	err := s.txRun(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			"INSERT INTO users(name, phone, enabled, created_at, updated_at, deleted_at) VALUES(?,?,?,?,?,'')",
			strings.TrimSpace(in.Name), in.Phone, enabled, ts, ts)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		// initialise the credit account with the base score and an init txn.
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO credit_accounts(user_id, score, created_at, updated_at) VALUES(?,?,?,?)",
			id, CreditBaseScore, ts, ts); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO credit_transactions(user_id, type, delta, balance_after, reason, ref_order_id, created_at) VALUES(?,?,?,?,?,0,?)",
			id, CreditTxInit, CreditBaseScore, CreditBaseScore, "账户初始化", ts); err != nil {
			return err
		}
		if err := s.audit(tx, "create", "user", id, "name="+strings.TrimSpace(in.Name)); err != nil {
			return err
		}
		u = User{
			ID: id, Name: strings.TrimSpace(in.Name), Phone: in.Phone,
			Enabled: enabled == 1, Score: CreditBaseScore, CreditLevel: CreditLevel(CreditBaseScore),
			CreatedAt: ts, UpdatedAt: ts,
		}
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *Service) UpdateUser(ctx context.Context, id int64, in UserInput) (User, error) {
	if strings.TrimSpace(in.Name) == "" {
		return User{}, ErrInvalidParam
	}
	enabled := 1
	if in.Enabled != nil && !*in.Enabled {
		enabled = 0
	}
	_, err := s.db.ExecContext(ctx,
		"UPDATE users SET name=?, phone=?, enabled=?, updated_at=? WHERE id=? AND deleted_at=''",
		strings.TrimSpace(in.Name), in.Phone, enabled, nowTS(), id)
	if err != nil {
		return User{}, err
	}
	u, err := s.GetUser(ctx, id)
	if err == nil {
		s.audit2(ctx, "update", "user", id, "name="+u.Name)
	}
	return u, err
}

func (s *Service) DeleteUser(ctx context.Context, id int64) error {
	ts := nowTS()
	return s.deleteEntity(ctx, "user", id,
		"UPDATE users SET deleted_at=?, updated_at=? WHERE id=? AND deleted_at=''", ts, ts, id)
}

func (s *Service) deleteEntity(ctx context.Context, entityType string, id int64, query string, args ...any) error {
	return s.txRun(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrNotFound
		}
		return s.audit(tx, "delete", entityType, id, "")
	})
}

// ---------- Tools ----------

func (s *Service) ListTools(ctx context.Context, q ToolQuery) (PagedResult[Tool], error) {
	q.Page = clampPage(q.Page)
	q.PageSize = clampPageSize(q.PageSize)
	var sb strings.Builder
	args := []any{}
	sb.WriteString(" FROM tools t LEFT JOIN categories c ON t.category_id=c.id AND c.deleted_at='' WHERE t.deleted_at=''")
	if q.Name != "" {
		sb.WriteString(" AND t.name LIKE ?")
		args = append(args, "%"+q.Name+"%")
	}
	if q.CategoryID != 0 {
		sb.WriteString(" AND t.category_id=?")
		args = append(args, q.CategoryID)
	}
	if q.Available != nil {
		if *q.Available {
			sb.WriteString(" AND t.available > 0")
		} else {
			sb.WriteString(" AND t.available = 0")
		}
	}
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*)"+sb.String(), args...).Scan(&total); err != nil {
		return PagedResult[Tool]{}, err
	}
	sortCol := "t.id"
	switch strings.ToLower(q.SortBy) {
	case "name":
		sortCol = "t.name"
	case "total":
		sortCol = "t.total"
	case "available":
		sortCol = "t.available"
	case "created_at":
		sortCol = "t.created_at"
	}
	order := "DESC"
	if strings.EqualFold(q.Order, "asc") {
		order = "ASC"
	}
	listSQL := "SELECT t.id, t.name, t.category_id, COALESCE(c.name,''), t.total, t.available, t.description, t.created_at, t.updated_at" +
		sb.String() + " ORDER BY " + sortCol + " " + order + " LIMIT ? OFFSET ?"
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := s.db.QueryContext(ctx, listSQL, args...)
	if err != nil {
		return PagedResult[Tool]{}, err
	}
	defer rows.Close()
	items := []Tool{}
	for rows.Next() {
		var t Tool
		if err := rows.Scan(&t.ID, &t.Name, &t.CategoryID, &t.CategoryName, &t.Total, &t.Available, &t.Description, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return PagedResult[Tool]{}, err
		}
		items = append(items, t)
	}
	return PagedResult[Tool]{Items: items, Page: Pagination{Page: q.Page, PageSize: q.PageSize, Total: total, TotalPage: totalPage(total, q.PageSize)}}, rows.Err()
}

func (s *Service) GetTool(ctx context.Context, id int64) (Tool, error) {
	var t Tool
	err := s.db.QueryRowContext(ctx,
		"SELECT t.id, t.name, t.category_id, COALESCE(c.name,''), t.total, t.available, t.description, t.created_at, t.updated_at FROM tools t LEFT JOIN categories c ON t.category_id=c.id AND c.deleted_at='' WHERE t.id=? AND t.deleted_at=''", id).
		Scan(&t.ID, &t.Name, &t.CategoryID, &t.CategoryName, &t.Total, &t.Available, &t.Description, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

type ToolInput struct {
	Name        string `json:"name"`
	CategoryID  int64  `json:"category_id"`
	Total       int    `json:"total"`
	Description string `json:"description"`
}

func (s *Service) CreateTool(ctx context.Context, in ToolInput) (Tool, error) {
	if strings.TrimSpace(in.Name) == "" {
		return Tool{}, ErrInvalidParam
	}
	if in.CategoryID == 0 {
		return Tool{}, NewAppError(CodeInvalidParam, 400, "分类ID不能为空")
	}
	if in.Total < 1 {
		in.Total = 1
	}
	var id int64
	err := s.txRun(ctx, func(tx *sql.Tx) error {
		var categoryExists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM categories WHERE id=? AND deleted_at=''", in.CategoryID).Scan(&categoryExists); err != nil {
			return err
		}
		if categoryExists == 0 {
			return ErrNotFound
		}
		ts := nowTS()
		res, err := tx.ExecContext(ctx,
			"INSERT INTO tools(name, category_id, total, available, description, created_at, updated_at, deleted_at) VALUES(?,?,?,?,?,?,?,'')",
			strings.TrimSpace(in.Name), in.CategoryID, in.Total, in.Total, in.Description, ts, ts)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return s.audit(tx, "create", "tool", id, fmt.Sprintf("name=%s total=%d", in.Name, in.Total))
	})
	if err != nil {
		return Tool{}, err
	}
	return s.GetTool(ctx, id)
}

func (s *Service) UpdateTool(ctx context.Context, id int64, in ToolInput) (Tool, error) {
	if strings.TrimSpace(in.Name) == "" {
		return Tool{}, ErrInvalidParam
	}
	err := s.txRun(ctx, func(tx *sql.Tx) error {
		var existing Tool
		err := tx.QueryRowContext(ctx, "SELECT id, category_id, total, available FROM tools WHERE id=? AND deleted_at=''", id).
			Scan(&existing.ID, &existing.CategoryID, &existing.Total, &existing.Available)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if in.CategoryID == 0 {
			in.CategoryID = existing.CategoryID
		}
		var categoryExists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM categories WHERE id=? AND deleted_at=''", in.CategoryID).Scan(&categoryExists); err != nil {
			return err
		}
		if categoryExists == 0 {
			return ErrNotFound
		}
		newTotal := in.Total
		if newTotal < 1 {
			newTotal = existing.Total
		}
		occupied := existing.Total - existing.Available
		if newTotal < occupied {
			return NewAppError(CodeConflict, 409, fmt.Sprintf("工具已有 %d 件未归还，总库存不能低于该数量", occupied))
		}
		newAvailable := newTotal - occupied
		if _, err := tx.ExecContext(ctx,
			"UPDATE tools SET name=?, category_id=?, total=?, available=?, description=?, updated_at=? WHERE id=? AND deleted_at=''",
			strings.TrimSpace(in.Name), in.CategoryID, newTotal, newAvailable, in.Description, nowTS(), id); err != nil {
			return err
		}
		return s.audit(tx, "update", "tool", id, fmt.Sprintf("total %d->%d avail %d->%d", existing.Total, newTotal, existing.Available, newAvailable))
	})
	if err != nil {
		return Tool{}, err
	}
	return s.GetTool(ctx, id)
}

func (s *Service) DeleteTool(ctx context.Context, id int64) error {
	return s.txRun(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM tools WHERE id=? AND deleted_at=''", id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}
		var open int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM borrow_orders WHERE tool_id=? AND status='borrowed'", id).Scan(&open); err != nil {
			return err
		}
		if open > 0 {
			return NewAppError(CodeConflict, 409, fmt.Sprintf("存在 %d 笔未归还借用，无法删除", open))
		}
		ts := nowTS()
		result, err := tx.ExecContext(ctx, "UPDATE tools SET deleted_at=?, updated_at=? WHERE id=? AND deleted_at=''", ts, ts, id)
		if err != nil {
			return err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrNotFound
		}
		return s.audit(tx, "delete", "tool", id, "")
	})
}

// ---------- Borrow / Return (transactional) ----------

type BorrowInput struct {
	UserID             int64  `json:"user_id"`
	ToolID             int64  `json:"tool_id"`
	Quantity           int    `json:"quantity"`
	BorrowDate         string `json:"borrow_date"`
	ExpectedReturnDate string `json:"expected_return_date"`
	Remark             string `json:"remark"`
}

func (s *Service) Borrow(ctx context.Context, in BorrowInput) (BorrowOrder, error) {
	if in.UserID == 0 || in.ToolID == 0 {
		return BorrowOrder{}, ErrInvalidParam
	}
	if in.Quantity < 1 {
		in.Quantity = 1
	}
	if in.BorrowDate == "" {
		in.BorrowDate = todayDate()
	}
	if in.ExpectedReturnDate == "" {
		return BorrowOrder{}, NewAppError(CodeInvalidParam, 400, "预计归还日期不能为空")
	}
	borrowDate, err := time.Parse("2006-01-02", in.BorrowDate)
	if err != nil {
		return BorrowOrder{}, NewAppError(CodeInvalidParam, 400, "借出日期格式应为 YYYY-MM-DD")
	}
	exp, err := time.Parse("2006-01-02", in.ExpectedReturnDate)
	if err != nil {
		return BorrowOrder{}, NewAppError(CodeInvalidParam, 400, "预计归还日期格式应为 YYYY-MM-DD")
	}
	if exp.Format("2006-01-02") < todayDate() {
		return BorrowOrder{}, ErrDateTooEarly
	}
	if exp.Before(borrowDate) {
		return BorrowOrder{}, NewAppError(CodeDateTooEarly, 422, "预计归还日期不能早于借出日期")
	}

	var order BorrowOrder
	err = s.txRun(ctx, func(tx *sql.Tx) error {
		// 1. validate user is enabled and not soft-deleted.
		var enabled int
		err := tx.QueryRowContext(ctx,
			"SELECT enabled FROM users WHERE id=? AND deleted_at=''", in.UserID).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if enabled != 1 {
			return ErrUserDisabled
		}
		// 1b. access control: credit score must meet the minimum threshold.
		var score int
		if err := tx.QueryRowContext(ctx,
			"SELECT COALESCE((SELECT score FROM credit_accounts WHERE user_id=?), ?)", in.UserID, CreditBaseScore).Scan(&score); err != nil {
			return err
		}
		if score < CreditMinBorrow {
			return NewAppError(CodeLowCredit, http.StatusUnprocessableEntity,
				fmt.Sprintf("信用积分不足，当前 %d，需达到 %d 方可借用", score, CreditMinBorrow))
		}
		// 2. validate tool stock.
		var available int
		var toolName string
		err = tx.QueryRowContext(ctx,
			"SELECT available, name FROM tools WHERE id=? AND deleted_at=''", in.ToolID).Scan(&available, &toolName)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if available < in.Quantity {
			return ErrNoStock
		}
		// 3. max 5 unreturned orders per user.
		var openCount int
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM borrow_orders WHERE user_id=? AND status='borrowed'", in.UserID).Scan(&openCount); err != nil {
			return err
		}
		if openCount >= 5 {
			return ErrTooManyBorrow
		}
		// 4. decrement stock.
		if _, err := tx.ExecContext(ctx,
			"UPDATE tools SET available=available-?, updated_at=? WHERE id=? AND deleted_at=''", in.Quantity, nowTS(), in.ToolID); err != nil {
			return err
		}
		// 5. create the order.
		ts := nowTS()
		res, err := tx.ExecContext(ctx,
			"INSERT INTO borrow_orders(user_id, tool_id, quantity, borrow_date, expected_return_date, actual_return_date, status, condition, remark, overdue_days, created_at, updated_at) VALUES(?,?,?,?,?,'','borrowed','',?,0,?,?)",
			in.UserID, in.ToolID, in.Quantity, in.BorrowDate, in.ExpectedReturnDate, in.Remark, ts, ts)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		var userName string
		_ = tx.QueryRowContext(ctx, "SELECT name FROM users WHERE id=?", in.UserID).Scan(&userName)
		order = BorrowOrder{
			ID: id, UserID: in.UserID, UserName: userName, ToolID: in.ToolID, ToolName: toolName,
			Quantity: in.Quantity, BorrowDate: in.BorrowDate, ExpectedReturnDate: in.ExpectedReturnDate,
			Status: "borrowed", Remark: in.Remark, CreatedAt: ts, UpdatedAt: ts,
		}
		if err := s.audit(tx, "borrow", "borrow", id, fmt.Sprintf("user=%d tool=%d qty=%d", in.UserID, in.ToolID, in.Quantity)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return BorrowOrder{}, err
	}
	return order, nil
}

type ReturnInput struct {
	ActualReturnDate string `json:"actual_return_date"`
	Condition        string `json:"condition"` // good|damaged|lost
	Remark           string `json:"remark"`
}

func (s *Service) Return(ctx context.Context, id int64, in ReturnInput) (BorrowOrder, error) {
	if in.Condition != "good" && in.Condition != "damaged" && in.Condition != "lost" {
		return BorrowOrder{}, NewAppError(CodeInvalidParam, 400, "完好状态必须为 good/damaged/lost")
	}
	if (in.Condition == "damaged" || in.Condition == "lost") && strings.TrimSpace(in.Remark) == "" {
		return BorrowOrder{}, NewAppError(CodeInvalidParam, 400, "损坏或丢失必须填写备注")
	}
	if in.ActualReturnDate == "" {
		in.ActualReturnDate = todayDate()
	}
	if _, err := time.Parse("2006-01-02", in.ActualReturnDate); err != nil {
		return BorrowOrder{}, NewAppError(CodeInvalidParam, 400, "实际归还日期格式应为 YYYY-MM-DD")
	}

	var out BorrowOrder
	err := s.txRun(ctx, func(tx *sql.Tx) error {
		var b BorrowOrder
		var q int
		err := tx.QueryRowContext(ctx,
			"SELECT id, user_id, tool_id, quantity, borrow_date, expected_return_date, status, remark FROM borrow_orders WHERE id=?", id).
			Scan(&b.ID, &b.UserID, &b.ToolID, &q, &b.BorrowDate, &b.ExpectedReturnDate, &b.Status, &b.Remark)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if b.Status == "returned" {
			return ErrDuplicateReturn
		}
		if in.ActualReturnDate < b.BorrowDate {
			return NewAppError(CodeDateTooEarly, 422, "实际归还日期不能早于借出日期")
		}
		// overdue days: only count if actual > expected.
		overdue := 0
		if in.ActualReturnDate > b.ExpectedReturnDate {
			exp, _ := time.Parse("2006-01-02", b.ExpectedReturnDate)
			act, _ := time.Parse("2006-01-02", in.ActualReturnDate)
			overdue = int(act.Sub(exp).Hours() / 24)
			if overdue < 0 {
				overdue = 0
			}
		}
		// restore stock (only undamaged returns restore full quantity; lost ones do not).
		restore := q
		if in.Condition == "lost" {
			restore = 0
		}
		if restore > 0 {
			if _, err := tx.ExecContext(ctx,
				"UPDATE tools SET available=MIN(total, available+?), updated_at=? WHERE id=?", restore, nowTS(), b.ToolID); err != nil {
				return err
			}
		}
		// update order.
		ts := nowTS()
		if _, err := tx.ExecContext(ctx,
			"UPDATE borrow_orders SET status='returned', actual_return_date=?, condition=?, remark=?, overdue_days=?, updated_at=? WHERE id=?",
			in.ActualReturnDate, in.Condition, in.Remark, overdue, ts, id); err != nil {
			return err
		}
		// credit scoring: each applicable rule produces its own transaction
		// row, applied inside the SAME transaction as the return so the
		// order status and points change commit or roll back together.
		changes := creditChangesForReturn(in.Condition, overdue)
		for _, c := range changes {
			if _, err := s.applyCreditTx(ctx, tx, b.UserID, c.typ, c.delta, c.reason, id); err != nil {
				return err
			}
		}
		out, err = s.getBorrowInTx(ctx, tx, id)
		if err != nil {
			return err
		}
		// audit log records the return together with the net credit change.
		net := 0
		for _, c := range changes {
			net += c.delta
		}
		if err := s.audit(tx, "return", "borrow", id,
			fmt.Sprintf("condition=%s overdue=%d credit=%+d", in.Condition, overdue, net)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return BorrowOrder{}, err
	}
	return out, nil
}

func (s *Service) getBorrowInTx(ctx context.Context, tx *sql.Tx, id int64) (BorrowOrder, error) {
	var b BorrowOrder
	err := tx.QueryRowContext(ctx,
		"SELECT b.id, b.user_id, COALESCE(u.name,''), b.tool_id, COALESCE(t.name,''), b.quantity, b.borrow_date, b.expected_return_date, b.actual_return_date, b.status, b.condition, b.remark, b.overdue_days, b.created_at, b.updated_at FROM borrow_orders b LEFT JOIN users u ON b.user_id=u.id LEFT JOIN tools t ON b.tool_id=t.id WHERE b.id=?", id).
		Scan(&b.ID, &b.UserID, &b.UserName, &b.ToolID, &b.ToolName, &b.Quantity, &b.BorrowDate, &b.ExpectedReturnDate, &b.ActualReturnDate, &b.Status, &b.Condition, &b.Remark, &b.OverdueDays, &b.CreatedAt, &b.UpdatedAt)
	return b, err
}

func (s *Service) ListBorrows(ctx context.Context, q BorrowQuery) (PagedResult[BorrowOrder], error) {
	q.Page = clampPage(q.Page)
	q.PageSize = clampPageSize(q.PageSize)
	var cond strings.Builder
	args := []any{}
	cond.WriteString(" WHERE 1=1")
	if q.Status != "" {
		cond.WriteString(" AND b.status=?")
		args = append(args, q.Status)
	}
	if q.UserID != 0 {
		cond.WriteString(" AND b.user_id=?")
		args = append(args, q.UserID)
	}
	if q.ToolID != 0 {
		cond.WriteString(" AND b.tool_id=?")
		args = append(args, q.ToolID)
	}
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM borrow_orders b"+cond.String(), args...).Scan(&total); err != nil {
		return PagedResult[BorrowOrder]{}, err
	}
	listSQL := "SELECT b.id, b.user_id, COALESCE(u.name,''), b.tool_id, COALESCE(t.name,''), b.quantity, b.borrow_date, b.expected_return_date, b.actual_return_date, b.status, b.condition, b.remark, b.overdue_days, b.created_at, b.updated_at FROM borrow_orders b LEFT JOIN users u ON b.user_id=u.id LEFT JOIN tools t ON b.tool_id=t.id" +
		cond.String() + " ORDER BY b.id DESC LIMIT ? OFFSET ?"
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := s.db.QueryContext(ctx, listSQL, args...)
	if err != nil {
		return PagedResult[BorrowOrder]{}, err
	}
	defer rows.Close()
	items := []BorrowOrder{}
	for rows.Next() {
		var b BorrowOrder
		if err := rows.Scan(&b.ID, &b.UserID, &b.UserName, &b.ToolID, &b.ToolName, &b.Quantity, &b.BorrowDate, &b.ExpectedReturnDate, &b.ActualReturnDate, &b.Status, &b.Condition, &b.Remark, &b.OverdueDays, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return PagedResult[BorrowOrder]{}, err
		}
		items = append(items, b)
	}
	return PagedResult[BorrowOrder]{Items: items, Page: Pagination{Page: q.Page, PageSize: q.PageSize, Total: total, TotalPage: totalPage(total, q.PageSize)}}, rows.Err()
}

func (s *Service) GetBorrow(ctx context.Context, id int64) (BorrowOrder, error) {
	var b BorrowOrder
	err := s.db.QueryRowContext(ctx,
		"SELECT b.id, b.user_id, COALESCE(u.name,''), b.tool_id, COALESCE(t.name,''), b.quantity, b.borrow_date, b.expected_return_date, b.actual_return_date, b.status, b.condition, b.remark, b.overdue_days, b.created_at, b.updated_at FROM borrow_orders b LEFT JOIN users u ON b.user_id=u.id LEFT JOIN tools t ON b.tool_id=t.id WHERE b.id=?", id).
		Scan(&b.ID, &b.UserID, &b.UserName, &b.ToolID, &b.ToolName, &b.Quantity, &b.BorrowDate, &b.ExpectedReturnDate, &b.ActualReturnDate, &b.Status, &b.Condition, &b.Remark, &b.OverdueDays, &b.CreatedAt, &b.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// ---------- Stats ----------

func (s *Service) StatsTodayDue(ctx context.Context) ([]BorrowOrder, error) {
	today := todayDate()
	rows, err := s.db.QueryContext(ctx,
		"SELECT b.id, b.user_id, COALESCE(u.name,''), b.tool_id, COALESCE(t.name,''), b.quantity, b.borrow_date, b.expected_return_date, b.actual_return_date, b.status, b.condition, b.remark, b.overdue_days, b.created_at, b.updated_at FROM borrow_orders b LEFT JOIN users u ON b.user_id=u.id LEFT JOIN tools t ON b.tool_id=t.id WHERE b.status='borrowed' AND b.expected_return_date=? ORDER BY b.id", today)
	return scanBorrows(rows, err)
}

func (s *Service) StatsOverdue(ctx context.Context) ([]BorrowOrder, error) {
	today := todayDate()
	rows, err := s.db.QueryContext(ctx,
		"SELECT b.id, b.user_id, COALESCE(u.name,''), b.tool_id, COALESCE(t.name,''), b.quantity, b.borrow_date, b.expected_return_date, b.actual_return_date, b.status, b.condition, b.remark, b.overdue_days, b.created_at, b.updated_at FROM borrow_orders b LEFT JOIN users u ON b.user_id=u.id LEFT JOIN tools t ON b.tool_id=t.id WHERE b.status='borrowed' AND b.expected_return_date < ? ORDER BY b.expected_return_date", today)
	return scanBorrows(rows, err)
}

// PopularTool is a tool with its borrow count.
type PopularTool struct {
	Tool
	BorrowCount int `json:"borrow_count"`
}

func (s *Service) StatsPopularTools(ctx context.Context, limit int) ([]PopularTool, error) {
	if limit < 1 || limit > 50 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT t.id, t.name, t.category_id, COALESCE(c.name,''), t.total, t.available, t.description, t.created_at, t.updated_at, COUNT(b.id) cnt
		 FROM tools t LEFT JOIN categories c ON t.category_id=c.id
		 LEFT JOIN borrow_orders b ON b.tool_id=t.id
		 WHERE t.deleted_at=''
		 GROUP BY t.id ORDER BY cnt DESC, t.id ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PopularTool{}
	for rows.Next() {
		var p PopularTool
		if err := rows.Scan(&p.ID, &p.Name, &p.CategoryID, &p.CategoryName, &p.Total, &p.Available, &p.Description, &p.CreatedAt, &p.UpdatedAt, &p.BorrowCount); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ---------- Operation logs ----------

func (s *Service) ListLogs(ctx context.Context, page, pageSize int) (PagedResult[OperationLog], error) {
	page = clampPage(page)
	pageSize = clampPageSize(pageSize)
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM operation_logs").Scan(&total); err != nil {
		return PagedResult[OperationLog]{}, err
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, operation_type, entity_type, entity_id, operator, detail, created_at FROM operation_logs ORDER BY id DESC LIMIT ? OFFSET ?",
		pageSize, (page-1)*pageSize)
	if err != nil {
		return PagedResult[OperationLog]{}, err
	}
	defer rows.Close()
	items := []OperationLog{}
	for rows.Next() {
		var l OperationLog
		if err := rows.Scan(&l.ID, &l.OperationType, &l.EntityType, &l.EntityID, &l.Operator, &l.Detail, &l.CreatedAt); err != nil {
			return PagedResult[OperationLog]{}, err
		}
		items = append(items, l)
	}
	return PagedResult[OperationLog]{Items: items, Page: Pagination{Page: page, PageSize: pageSize, Total: total, TotalPage: totalPage(total, pageSize)}}, rows.Err()
}

func scanBorrows(rows *sql.Rows, err error) ([]BorrowOrder, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BorrowOrder{}
	for rows.Next() {
		var b BorrowOrder
		if err := rows.Scan(&b.ID, &b.UserID, &b.UserName, &b.ToolID, &b.ToolName, &b.Quantity, &b.BorrowDate, &b.ExpectedReturnDate, &b.ActualReturnDate, &b.Status, &b.Condition, &b.Remark, &b.OverdueDays, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ---------- Credit (iteration 3) ----------

// creditChange describes one rule-driven points change applied on return.
type creditChange struct {
	typ    string // CreditTx* constant
	delta  int
	reason string
}

// creditChangesForReturn computes the ordered list of credit changes that a
// return produces, based on the return condition and overdue days.
//
//   - on-time good return: +RewardGood (reward)
//   - overdue (any condition): -min(overdue*PerDay, Cap) (penalty_overdue)
//   - damaged return: -PenaltyDamaged (penalty_damaged)
//   - lost return: -PenaltyLost (penalty_lost)
//
// A damaged-and-overdue return therefore yields two flow records. A good
// overdue return yields only the overdue penalty (the reward is forfeited).
func creditChangesForReturn(condition string, overdue int) []creditChange {
	var out []creditChange
	if overdue > 0 {
		penalty := overdue * CreditPenaltyOverduePerDay
		if penalty > CreditPenaltyOverdueCap {
			penalty = CreditPenaltyOverdueCap
		}
		out = append(out, creditChange{
			typ:    CreditTxPenaltyOverdue,
			delta:  -penalty,
			reason: fmt.Sprintf("逾期归还，逾期 %d 天", overdue),
		})
	}
	switch condition {
	case "good":
		if overdue == 0 {
			out = append(out, creditChange{
				typ:    CreditTxReward,
				delta:  CreditRewardGood,
				reason: "按期完好归还",
			})
		}
	case "damaged":
		out = append(out, creditChange{
			typ:    CreditTxPenaltyDamaged,
			delta:  -CreditPenaltyDamaged,
			reason: "归还工具损坏",
		})
	case "lost":
		out = append(out, creditChange{
			typ:    CreditTxPenaltyLost,
			delta:  -CreditPenaltyLost,
			reason: "归还工具丢失",
		})
	}
	return out
}

// ensureCreditAccountInTx creates a base-score credit account for the user if
// one does not yet exist, returning the current score. Used defensively so the
// return flow never fails just because an account row is missing.
func (s *Service) ensureCreditAccountInTx(ctx context.Context, tx *sql.Tx, userID int64) (int, error) {
	var score int
	err := tx.QueryRowContext(ctx, "SELECT score FROM credit_accounts WHERE user_id=?", userID).Scan(&score)
	if err == nil {
		return score, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	ts := nowTS()
	score = CreditBaseScore
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO credit_accounts(user_id, score, created_at, updated_at) VALUES(?,?,?,?)",
		userID, score, ts, ts); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO credit_transactions(user_id, type, delta, balance_after, reason, ref_order_id, created_at) VALUES(?,?,?,?,?,0,?)",
		userID, CreditTxInit, score, score, "账户初始化", ts); err != nil {
		return 0, err
	}
	return score, nil
}

// applyCreditTx mutates a user's credit account inside an open transaction,
// recording a flow row with the post-change balance. Returns the new balance.
//
// The recorded delta is the ACTUAL applied change (balance_after -
// balance_before), not the rule's nominal delta. This keeps the ledger
// reconcilable — summing every transaction's delta reproduces the current
// balance — even when the non-negative floor clamps the result: a -40 penalty
// applied to a score of 30 records delta=-30, balance_after=0.
func (s *Service) applyCreditTx(ctx context.Context, tx *sql.Tx, userID int64, typ string, delta int, reason string, refOrderID int64) (int, error) {
	cur, err := s.ensureCreditAccountInTx(ctx, tx, userID)
	if err != nil {
		return 0, err
	}
	balance := cur + delta
	if balance < 0 {
		balance = 0 // credit never goes negative
	}
	actualDelta := balance - cur
	ts := nowTS()
	if _, err := tx.ExecContext(ctx,
		"UPDATE credit_accounts SET score=?, updated_at=? WHERE user_id=?", balance, ts, userID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO credit_transactions(user_id, type, delta, balance_after, reason, ref_order_id, created_at) VALUES(?,?,?,?,?,?,?)",
		userID, typ, actualDelta, balance, reason, refOrderID, ts); err != nil {
		return 0, err
	}
	return balance, nil
}

// GetUserCredit returns a user's credit account detail with level.
func (s *Service) GetUserCredit(ctx context.Context, userID int64) (CreditAccount, error) {
	var a CreditAccount
	var score int
	err := s.db.QueryRowContext(ctx,
		"SELECT c.user_id, COALESCE(u.name,''), c.score, c.created_at, c.updated_at FROM credit_accounts c LEFT JOIN users u ON u.id=c.user_id WHERE c.user_id=?", userID).
		Scan(&a.UserID, &a.UserName, &score, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	a.Score = score
	a.Level = CreditLevel(score)
	return a, nil
}

// ListCreditTransactions returns a paginated list of credit flow records.
func (s *Service) ListCreditTransactions(ctx context.Context, q CreditQuery) (PagedResult[CreditTransaction], error) {
	q.Page = clampPage(q.Page)
	q.PageSize = clampPageSize(q.PageSize)

	var where strings.Builder
	where.WriteString(" WHERE 1=1")
	args := []any{}
	if q.UserID != 0 {
		where.WriteString(" AND user_id=?")
		args = append(args, q.UserID)
	}
	if q.Type != "" {
		where.WriteString(" AND type=?")
		args = append(args, q.Type)
	}
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM credit_transactions"+where.String(), args...).Scan(&total); err != nil {
		return PagedResult[CreditTransaction]{}, err
	}

	listSQL := "SELECT id, user_id, type, delta, balance_after, reason, ref_order_id, created_at FROM credit_transactions" + where.String()
	listSQL += " ORDER BY id DESC LIMIT ? OFFSET ?"
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := s.db.QueryContext(ctx, listSQL, args...)
	if err != nil {
		return PagedResult[CreditTransaction]{}, err
	}
	defer rows.Close()
	items := []CreditTransaction{}
	for rows.Next() {
		var t CreditTransaction
		if err := rows.Scan(&t.ID, &t.UserID, &t.Type, &t.Delta, &t.BalanceAfter, &t.Reason, &t.RefOrderID, &t.CreatedAt); err != nil {
			return PagedResult[CreditTransaction]{}, err
		}
		items = append(items, t)
	}
	return PagedResult[CreditTransaction]{Items: items, Page: Pagination{Page: q.Page, PageSize: q.PageSize, Total: total, TotalPage: totalPage(total, q.PageSize)}}, rows.Err()
}

// AdjustCredit applies a manual points adjustment to a user. The change is
// recorded as a credit transaction and an audit log entry is written.
func (s *Service) AdjustCredit(ctx context.Context, in AdjustInput) (CreditAccount, error) {
	if in.UserID == 0 {
		return CreditAccount{}, ErrInvalidParam
	}
	if in.Delta == 0 {
		return CreditAccount{}, NewAppError(CodeInvalidParam, http.StatusBadRequest, "调整积分不能为 0")
	}
	if strings.TrimSpace(in.Reason) == "" {
		return CreditAccount{}, NewAppError(CodeInvalidParam, http.StatusBadRequest, "调整原因不能为空")
	}
	var balance int
	err := s.txRun(ctx, func(tx *sql.Tx) error {
		// user must exist.
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE id=? AND deleted_at=''", in.UserID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		var berr error
		balance, berr = s.applyCreditTx(ctx, tx, in.UserID, CreditTxAdjust, in.Delta, strings.TrimSpace(in.Reason), 0)
		if berr != nil {
			return berr
		}
		if err := s.audit(tx, "adjust", "credit", in.UserID,
			fmt.Sprintf("delta=%+d reason=%s", in.Delta, strings.TrimSpace(in.Reason))); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return CreditAccount{}, err
	}
	_ = balance
	return s.GetUserCredit(ctx, in.UserID)
}

// CreditRanking returns users ranked by current credit score, descending.
func (s *Service) CreditRanking(ctx context.Context, limit int) ([]CreditAccount, error) {
	if limit < 1 || limit > 100 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT c.user_id, COALESCE(u.name,''), c.score, c.created_at, c.updated_at
		 FROM credit_accounts c LEFT JOIN users u ON u.id=c.user_id
		 WHERE u.deleted_at=''
		 ORDER BY c.score DESC, u.name ASC, c.user_id ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CreditAccount{}
	for rows.Next() {
		var a CreditAccount
		var score int
		if err := rows.Scan(&a.UserID, &a.UserName, &score, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.Score = score
		a.Level = CreditLevel(score)
		out = append(out, a)
	}
	return out, rows.Err()
}
