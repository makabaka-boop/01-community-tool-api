package internal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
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

func (s *Service) audit(tx *sql.Tx, op, etype string, eid int64, detail string) {
	_, _ = tx.Exec(
		"INSERT INTO operation_logs(operation_type, entity_type, entity_id, operator, detail, created_at) VALUES(?,?,?,?,?,?)",
		op, etype, eid, "system", detail, nowTS(),
	)
}

// ---------- pagination helpers ----------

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
	if strings.TrimSpace(in.Name) == "" {
		return Category{}, ErrInvalidParam
	}
	c := Category{Name: strings.TrimSpace(in.Name), Description: in.Description, CreatedAt: nowTS()}
	res, err := s.db.ExecContext(ctx,
		"INSERT INTO categories(name, description, created_at, deleted_at) VALUES(?,?,?, '')",
		c.Name, c.Description, c.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Category{}, NewAppError(CodeConflict, 409, "分类名称已存在")
		}
		return Category{}, err
	}
	c.ID, _ = res.LastInsertId()
	s.audit2(ctx, "create", "category", c.ID, "name="+c.Name)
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
	return s.deleteEntity(ctx, "category", id,
		"UPDATE categories SET deleted_at=? WHERE id=? AND deleted_at=''", nowTS(), id)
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
	where.WriteString(" WHERE deleted_at=''")
	args := []any{}
	if q.Status == "enabled" || q.Status == "disabled" {
		where.WriteString(" AND enabled=?")
		args = append(args, q.Status == "enabled")
	}
	if q.UserID != 0 {
		where.WriteString(" AND id=?")
		args = append(args, q.UserID)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users"+where.String(), args...).Scan(&total); err != nil {
		return PagedResult[User]{}, err
	}
	listSQL := "SELECT id, name, phone, enabled, created_at, updated_at FROM users" + where.String()
	args2 := append([]any{}, args...)
	listSQL += " ORDER BY id DESC LIMIT ? OFFSET ?"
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
		if err := rows.Scan(&u.ID, &u.Name, &u.Phone, &en, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return PagedResult[User]{}, err
		}
		u.Enabled = en == 1
		items = append(items, u)
	}
	return PagedResult[User]{Items: items, Page: Pagination{Page: q.Page, PageSize: q.PageSize, Total: total, TotalPage: totalPage(total, q.PageSize)}}, rows.Err()
}

func (s *Service) GetUser(ctx context.Context, id int64) (User, error) {
	var u User
	var en int
	err := s.db.QueryRowContext(ctx,
		"SELECT id, name, phone, enabled, created_at, updated_at FROM users WHERE id=? AND deleted_at=''", id).
		Scan(&u.ID, &u.Name, &u.Phone, &en, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.Enabled = en == 1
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
	res, err := s.db.ExecContext(ctx,
		"INSERT INTO users(name, phone, enabled, created_at, updated_at, deleted_at) VALUES(?,?,?,?,?,'')",
		strings.TrimSpace(in.Name), in.Phone, enabled, ts, ts)
	if err != nil {
		return User{}, err
	}
	id, _ := res.LastInsertId()
	u := User{ID: id, Name: strings.TrimSpace(in.Name), Phone: in.Phone, Enabled: enabled == 1, CreatedAt: ts, UpdatedAt: ts}
	s.audit2(ctx, "create", "user", id, "name="+u.Name)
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
		s.audit(tx, "delete", entityType, id, "")
		return nil
	})
}

// ---------- Tools ----------

func (s *Service) ListTools(ctx context.Context, q ToolQuery) (PagedResult[Tool], error) {
	q.Page = clampPage(q.Page)
	q.PageSize = clampPageSize(q.PageSize)
	var sb strings.Builder
	args := []any{}
	sb.WriteString(" FROM tools t LEFT JOIN categories c ON t.category_id=c.id WHERE t.deleted_at=''")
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
		"SELECT t.id, t.name, t.category_id, COALESCE(c.name,''), t.total, t.available, t.description, t.created_at, t.updated_at FROM tools t LEFT JOIN categories c ON t.category_id=c.id WHERE t.id=? AND t.deleted_at=''", id).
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
		s.audit(tx, "create", "tool", id, fmt.Sprintf("name=%s total=%d", in.Name, in.Total))
		return nil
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
		err := tx.QueryRowContext(ctx,
			"SELECT id, category_id, total, available FROM tools WHERE id=? AND deleted_at=''", id).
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
			return NewAppError(CodeConflict, 409, fmt.Sprintf("工具已有 %d 件借出或维修中，总库存不能低于该数量", occupied))
		}
		newAvailable := newTotal - occupied
		if _, err := tx.ExecContext(ctx,
			"UPDATE tools SET name=?, category_id=?, total=?, available=?, description=?, updated_at=? WHERE id=? AND deleted_at=''",
			strings.TrimSpace(in.Name), in.CategoryID, newTotal, newAvailable, in.Description, nowTS(), id); err != nil {
			return err
		}
		s.audit(tx, "update", "tool", id, fmt.Sprintf("total %d->%d avail %d->%d", existing.Total, newTotal, existing.Available, newAvailable))
		return nil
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
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM borrow_orders WHERE tool_id=? AND status='borrowed'", id).Scan(&open); err != nil {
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
		s.audit(tx, "delete", "tool", id, "")
		return nil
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
		return BorrowOrder{}, NewAppError(CodeInvalidParam, 400, "借用日期格式应为 YYYY-MM-DD")
	}
	exp, err := time.Parse("2006-01-02", in.ExpectedReturnDate)
	if err != nil {
		return BorrowOrder{}, NewAppError(CodeInvalidParam, 400, "预计归还日期格式应为 YYYY-MM-DD")
	}
	if exp.Format("2006-01-02") < todayDate() {
		return BorrowOrder{}, ErrDateTooEarly
	}
	if exp.Before(borrowDate) {
		return BorrowOrder{}, NewAppError(CodeDateTooEarly, 422, "预计归还日期不能早于借用日期")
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
		s.audit(tx, "borrow", "borrow", id, fmt.Sprintf("user=%d tool=%d qty=%d", in.UserID, in.ToolID, in.Quantity))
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
			return NewAppError(CodeDateTooEarly, 422, "实际归还日期不能早于借用日期")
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
		// Restore stock only for good returns. Damaged units remain unavailable
		// while their repair order is open; lost units never return to stock.
		restore := q
		if in.Condition != "good" {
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
		out, err = s.getBorrowInTx(ctx, tx, id)
		if err != nil {
			return err
		}
		s.audit(tx, "return", "borrow", id, fmt.Sprintf("condition=%s overdue=%d", in.Condition, overdue))
		if in.Condition == "damaged" {
			repairTS := nowTS()
			res, err := tx.ExecContext(ctx,
				"INSERT INTO repair_orders(tool_id, borrow_order_id, quantity, status, remark, created_at, updated_at, completed_at) VALUES(?,?,?,'pending',?,?,?,'')",
				b.ToolID, id, q, in.Remark, repairTS, repairTS)
			if err != nil {
				return err
			}
			repairID, _ := res.LastInsertId()
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO repair_records(repair_id, from_status, to_status, remark, operator, created_at) VALUES(?,?,?,?,?,?)",
				repairID, "", "pending", in.Remark, "system", repairTS); err != nil {
				return err
			}
			s.audit(tx, "create", "repair", repairID, fmt.Sprintf("borrow_order_id=%d quantity=%d status=pending", id, q))
		}
		return nil
	})
	if err != nil {
		return BorrowOrder{}, err
	}
	return out, nil
}

// ---------- Repairs ----------

const (
	RepairPending   = "pending"
	Repairing       = "repairing"
	RepairRepaired  = "repaired"
	RepairScrapped  = "scrapped"
	RepairCancelled = "cancelled"
)

func scanRepair(scanner interface{ Scan(...any) error }) (RepairOrder, error) {
	var r RepairOrder
	err := scanner.Scan(&r.ID, &r.ToolID, &r.ToolName, &r.BorrowOrderID, &r.Quantity, &r.Status, &r.Remark, &r.CreatedAt, &r.UpdatedAt, &r.CompletedAt)
	return r, err
}

const repairSelect = "SELECT r.id, r.tool_id, COALESCE(t.name,''), r.borrow_order_id, r.quantity, r.status, r.remark, r.created_at, r.updated_at, r.completed_at FROM repair_orders r LEFT JOIN tools t ON t.id=r.tool_id"

func (s *Service) GetRepair(ctx context.Context, id int64) (RepairOrder, error) {
	r, err := scanRepair(s.db.QueryRowContext(ctx, repairSelect+" WHERE r.id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

func (s *Service) ListRepairs(ctx context.Context, q RepairQuery) (PagedResult[RepairOrder], error) {
	q.Page = clampPage(q.Page)
	q.PageSize = clampPageSize(q.PageSize)
	var cond strings.Builder
	args := []any{}
	cond.WriteString(" WHERE 1=1")
	if q.Status != "" {
		cond.WriteString(" AND r.status=?")
		args = append(args, q.Status)
	}
	if q.ToolID != 0 {
		cond.WriteString(" AND r.tool_id=?")
		args = append(args, q.ToolID)
	}
	if q.BorrowOrderID != 0 {
		cond.WriteString(" AND r.borrow_order_id=?")
		args = append(args, q.BorrowOrderID)
	}
	if q.StartDate != "" {
		if _, err := time.Parse("2006-01-02", q.StartDate); err != nil {
			return PagedResult[RepairOrder]{}, NewAppError(CodeInvalidParam, 400, "开始日期格式应为 YYYY-MM-DD")
		}
		cond.WriteString(" AND r.created_at >= ?")
		args = append(args, q.StartDate+" 00:00:00")
	}
	if q.EndDate != "" {
		end, err := time.Parse("2006-01-02", q.EndDate)
		if err != nil {
			return PagedResult[RepairOrder]{}, NewAppError(CodeInvalidParam, 400, "结束日期格式应为 YYYY-MM-DD")
		}
		cond.WriteString(" AND r.created_at < ?")
		args = append(args, end.AddDate(0, 0, 1).Format("2006-01-02")+" 00:00:00")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM repair_orders r"+cond.String(), args...).Scan(&total); err != nil {
		return PagedResult[RepairOrder]{}, err
	}
	listArgs := append([]any{}, args...)
	rows, err := s.db.QueryContext(ctx, repairSelect+cond.String()+" ORDER BY r.id DESC LIMIT ? OFFSET ?", append(listArgs, q.PageSize, (q.Page-1)*q.PageSize)...)
	if err != nil {
		return PagedResult[RepairOrder]{}, err
	}
	defer rows.Close()
	items := []RepairOrder{}
	for rows.Next() {
		r, err := scanRepair(rows)
		if err != nil {
			return PagedResult[RepairOrder]{}, err
		}
		items = append(items, r)
	}
	return PagedResult[RepairOrder]{Items: items, Page: Pagination{Page: q.Page, PageSize: q.PageSize, Total: total, TotalPage: totalPage(total, q.PageSize)}}, rows.Err()
}

func (s *Service) ListRepairRecords(ctx context.Context, repairID int64) ([]RepairRecord, error) {
	if _, err := s.GetRepair(ctx, repairID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, repair_id, from_status, to_status, remark, operator, created_at FROM repair_records WHERE repair_id=? ORDER BY id ASC", repairID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RepairRecord{}
	for rows.Next() {
		var r RepairRecord
		if err := rows.Scan(&r.ID, &r.RepairID, &r.FromStatus, &r.ToStatus, &r.Remark, &r.Operator, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func validRepairStatus(status string) bool {
	switch status {
	case RepairPending, Repairing, RepairRepaired, RepairScrapped, RepairCancelled:
		return true
	default:
		return false
	}
}

func canRepairTransition(from, to string) bool {
	switch from {
	case RepairPending:
		return to == Repairing || to == RepairScrapped || to == RepairCancelled
	case Repairing:
		return to == RepairRepaired || to == RepairScrapped || to == RepairCancelled
	default:
		return false
	}
}

// UpdateRepairStatus applies a legal repair transition and its inventory side effect atomically.
func (s *Service) UpdateRepairStatus(ctx context.Context, id int64, status, remark string) (RepairOrder, error) {
	if !validRepairStatus(status) {
		return RepairOrder{}, ErrInvalidRepairStatus
	}
	var out RepairOrder
	err := s.txRun(ctx, func(tx *sql.Tx) error {
		var r RepairOrder
		if err := tx.QueryRowContext(ctx, "SELECT id, tool_id, borrow_order_id, quantity, status, remark, created_at, updated_at, completed_at FROM repair_orders WHERE id=?", id).
			Scan(&r.ID, &r.ToolID, &r.BorrowOrderID, &r.Quantity, &r.Status, &r.Remark, &r.CreatedAt, &r.UpdatedAt, &r.CompletedAt); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if !canRepairTransition(r.Status, status) {
			return ErrRepairTransition
		}
		if status == RepairRepaired {
			if _, err := tx.ExecContext(ctx, "UPDATE tools SET available=MIN(total, available+?), updated_at=? WHERE id=? AND deleted_at=''", r.Quantity, nowTS(), r.ToolID); err != nil {
				return err
			}
		}
		if status == RepairScrapped {
			res, err := tx.ExecContext(ctx, "UPDATE tools SET total=total-?, updated_at=? WHERE id=? AND deleted_at='' AND total>=?", r.Quantity, nowTS(), r.ToolID, r.Quantity)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			if n == 0 {
				return NewAppError(CodeConflict, 409, "工具总量不足，无法报废")
			}
		}
		ts := nowTS()
		completed := r.CompletedAt
		if status == RepairRepaired || status == RepairScrapped || status == RepairCancelled {
			completed = ts
		}
		if _, err := tx.ExecContext(ctx, "UPDATE repair_orders SET status=?, remark=?, updated_at=?, completed_at=? WHERE id=?", status, remark, ts, completed, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO repair_records(repair_id, from_status, to_status, remark, operator, created_at) VALUES(?,?,?,?,?,?)", id, r.Status, status, remark, "system", ts); err != nil {
			return err
		}
		s.audit(tx, "repair_status", "repair", id, fmt.Sprintf("from_status=%s to_status=%s", r.Status, status))
		var getErr error
		out, getErr = s.getRepairInTx(ctx, tx, id)
		return getErr
	})
	return out, err
}

func (s *Service) getRepairInTx(ctx context.Context, tx *sql.Tx, id int64) (RepairOrder, error) {
	return scanRepair(tx.QueryRowContext(ctx, repairSelect+" WHERE r.id=?", id))
}

// RepairStatistics returns status counts and quantities in the selected period.
func (s *Service) RepairStatistics(ctx context.Context, q RepairQuery) (RepairStats, error) {
	var st RepairStats
	var cond strings.Builder
	args := []any{}
	cond.WriteString(" WHERE 1=1")
	if q.StartDate != "" {
		if _, err := time.Parse("2006-01-02", q.StartDate); err != nil {
			return RepairStats{}, NewAppError(CodeInvalidParam, 400, "开始日期格式应为 YYYY-MM-DD")
		}
		cond.WriteString(" AND created_at >= ?")
		args = append(args, q.StartDate+" 00:00:00")
	}
	if q.EndDate != "" {
		end, err := time.Parse("2006-01-02", q.EndDate)
		if err != nil {
			return RepairStats{}, NewAppError(CodeInvalidParam, 400, "结束日期格式应为 YYYY-MM-DD")
		}
		cond.WriteString(" AND created_at < ?")
		args = append(args, end.AddDate(0, 0, 1).Format("2006-01-02")+" 00:00:00")
	}
	row := s.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(status!='cancelled'),0), COALESCE(SUM(CASE WHEN status!='cancelled' THEN quantity ELSE 0 END),0), COALESCE(SUM(status='pending'),0), COALESCE(SUM(status='repairing'),0), COALESCE(SUM(status='repaired'),0), COALESCE(SUM(status='scrapped'),0), COALESCE(SUM(status='cancelled'),0) FROM repair_orders"+cond.String(), args...)
	if err := row.Scan(&st.Total, &st.Quantity, &st.Pending, &st.Repairing, &st.Repaired, &st.Scrapped, &st.Cancelled); err != nil {
		return RepairStats{}, err
	}
	return st, nil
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
