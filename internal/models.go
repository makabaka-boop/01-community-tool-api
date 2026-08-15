package internal

import "time"

// Domain models for the community shared tool borrowing service.

// User is a property staff member or self-service terminal actor.
type User struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Phone     string `json:"phone"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Category groups tools (e.g. 电钻, 梯具).
type Category struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
}

// Tool is a shared tool with an inventory total and available count.
type Tool struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	CategoryID   int64  `json:"category_id"`
	CategoryName string `json:"category_name,omitempty"`
	Total        int    `json:"total"`
	Available    int    `json:"available"`
	Description  string `json:"description"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// BorrowOrder records one borrow (and later its return) of a tool by a user.
type BorrowOrder struct {
	ID                 int64  `json:"id"`
	UserID             int64  `json:"user_id"`
	UserName           string `json:"user_name,omitempty"`
	ToolID             int64  `json:"tool_id"`
	ToolName           string `json:"tool_name,omitempty"`
	Quantity           int    `json:"quantity"`
	BorrowDate         string `json:"borrow_date"`
	ExpectedReturnDate string `json:"expected_return_date"`
	ActualReturnDate   string `json:"actual_return_date,omitempty"`
	Status             string `json:"status"`    // borrowed | returned
	Condition          string `json:"condition"` // good | damaged | lost
	Remark             string `json:"remark,omitempty"`
	OverdueDays        int    `json:"overdue_days"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

// Reservation holds inventory for a user before the tool is picked up.
type Reservation struct {
	ID                 int64  `json:"id"`
	UserID             int64  `json:"user_id"`
	UserName           string `json:"user_name,omitempty"`
	ToolID             int64  `json:"tool_id"`
	ToolName           string `json:"tool_name,omitempty"`
	CategoryName       string `json:"category_name,omitempty"`
	Quantity           int    `json:"quantity"`
	ReservationDate    string `json:"reservation_date"`
	ExpectedPickupDate string `json:"expected_pickup_date"`
	ExpectedReturnDate string `json:"expected_return_date"`
	Status             string `json:"status"` // pending | cancelled | fulfilled
	BorrowOrderID      int64  `json:"borrow_order_id,omitempty"`
	Remark             string `json:"remark,omitempty"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

// OperationLog is an audit record for key operations.
type OperationLog struct {
	ID            int64  `json:"id"`
	OperationType string `json:"operation_type"` // borrow|return|create|update|delete
	EntityType    string `json:"entity_type"`    // user|tool|category|borrow
	EntityID      int64  `json:"entity_id"`
	Operator      string `json:"operator"`
	Detail        string `json:"detail,omitempty"`
	CreatedAt     string `json:"created_at"`
}

// Pagination wraps a list result with paging metadata.
type Pagination struct {
	Page      int `json:"page"`
	PageSize  int `json:"page_size"`
	Total     int `json:"total"`
	TotalPage int `json:"total_page"`
}

// PagedResult is a generic paginated payload.
type PagedResult[T any] struct {
	Items []T        `json:"items"`
	Page  Pagination `json:"page"`
}

// ToolQuery holds filter/paging/sort params for listing tools.
type ToolQuery struct {
	Name       string
	CategoryID int64
	Available  *bool // nil = no filter, true = available>0, false = available==0
	Page       int
	PageSize   int
	SortBy     string // name|total|available|created_at
	Order      string // asc|desc
}

// BorrowQuery holds filter/paging params for listing borrow orders.
type BorrowQuery struct {
	Status   string // "" | borrowed | returned
	UserID   int64
	ToolID   int64
	Page     int
	PageSize int
}

// ReservationQuery holds filter/paging params for listing reservations.
type ReservationQuery struct {
	Status   string // "" | pending | cancelled | fulfilled
	UserID   int64
	ToolID   int64
	Page     int
	PageSize int
}

// nowTS returns a full timestamp string.
func nowTS() string { return time.Now().Format("2006-01-02 15:04:05") }

// todayDate returns today's date string.
func todayDate() string { return time.Now().Format("2006-01-02") }

// dateOffset returns a date string offset by days from today.
func dateOffset(days int) string {
	return time.Now().AddDate(0, 0, days).Format("2006-01-02")
}
