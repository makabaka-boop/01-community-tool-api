package internal

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    phone TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    deleted_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_users_enabled ON users(enabled);

CREATE TABLE IF NOT EXISTS categories (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    deleted_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS tools (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    category_id INTEGER NOT NULL,
    total INTEGER NOT NULL DEFAULT 1,
    available INTEGER NOT NULL DEFAULT 1,
    description TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    deleted_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_tools_category ON tools(category_id);
CREATE INDEX IF NOT EXISTS idx_tools_deleted ON tools(deleted_at);

CREATE TABLE IF NOT EXISTS borrow_orders (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    tool_id INTEGER NOT NULL,
    quantity INTEGER NOT NULL DEFAULT 1,
    borrow_date TEXT NOT NULL,
    expected_return_date TEXT NOT NULL,
    actual_return_date TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'borrowed',
    condition TEXT NOT NULL DEFAULT '',
    remark TEXT NOT NULL DEFAULT '',
    overdue_days INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_borrows_user ON borrow_orders(user_id);
CREATE INDEX IF NOT EXISTS idx_borrows_tool ON borrow_orders(tool_id);
CREATE INDEX IF NOT EXISTS idx_borrows_status ON borrow_orders(status);
CREATE INDEX IF NOT EXISTS idx_borrows_expected ON borrow_orders(expected_return_date);

CREATE TABLE IF NOT EXISTS operation_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    operation_type TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id INTEGER NOT NULL,
    operator TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_logs_entity ON operation_logs(entity_type, entity_id);

CREATE TABLE IF NOT EXISTS repair_orders (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    tool_id INTEGER NOT NULL,
    borrow_order_id INTEGER NOT NULL UNIQUE,
    quantity INTEGER NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    remark TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    completed_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_repairs_status ON repair_orders(status);
CREATE INDEX IF NOT EXISTS idx_repairs_tool ON repair_orders(tool_id);
CREATE INDEX IF NOT EXISTS idx_repairs_created ON repair_orders(created_at);

CREATE TABLE IF NOT EXISTS repair_records (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repair_id INTEGER NOT NULL,
    from_status TEXT NOT NULL DEFAULT '',
    to_status TEXT NOT NULL,
    remark TEXT NOT NULL DEFAULT '',
    operator TEXT NOT NULL DEFAULT 'system',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_repair_records_repair ON repair_records(repair_id, id);
`

// OpenDB opens (or creates) the SQLite database at path, applies migrations and
// seeds sample category data on first run.
func OpenDB(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite serialises writes well; keep a small pool for concurrent reads.
	db.SetMaxOpenConns(1)
	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := seed(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("seed: %w", err)
	}
	return db, nil
}

// seed inserts a small set of example categories on first run only.
func seed(db *sql.DB) error {
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM categories").Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	samples := []Category{
		{Name: "电动工具", Description: "电钻、电锯等需要电源的工具"},
		{Name: "手动工具", Description: "扳手、螺丝刀、锤子等手动工具"},
		{Name: "梯具", Description: "人字梯、伸缩梯等登高工具"},
		{Name: "清洁工具", Description: "吸尘器、高压清洗机等清洁设备"},
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, c := range samples {
		if _, err := tx.Exec(
			"INSERT INTO categories(name, description, created_at, deleted_at) VALUES(?,?,?, '')",
			c.Name, c.Description, nowTS(),
		); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}
