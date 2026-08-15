package internal

import "time"

// Domain models for the community shared tool borrowing service.

// User is a property staff member or self-service terminal actor.
type User struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Phone       string `json:"phone"`
	Enabled     bool   `json:"enabled"`
	Score       int    `json:"score"`
	CreditLevel string `json:"credit_level"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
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

// ---------- Credit (iteration 3) ----------

// Credit scoring constants. Documented in README.
const (
	CreditBaseScore  = 100 // initial score granted to every new user
	CreditMinBorrow  = 60  // minimum score required to borrow a tool
	CreditRewardGood = 5   // on-time good return reward
	// overdue penalty: -2 per overdue day, capped per return
	CreditPenaltyOverduePerDay = 2
	CreditPenaltyOverdueCap    = 20
	CreditPenaltyDamaged       = 15 // damaged return penalty
	CreditPenaltyLost          = 40 // lost return penalty
)

// Credit transaction types.
const (
	CreditTxInit           = "init"            // account initialisation
	CreditTxReward         = "reward"          // on-time good return reward
	CreditTxPenaltyOverdue = "penalty_overdue" // overdue return penalty
	CreditTxPenaltyDamaged = "penalty_damaged" // damaged return penalty
	CreditTxPenaltyLost    = "penalty_lost"    // lost return penalty
	CreditTxAdjust         = "adjust"          // manual adjustment
)

// Credit levels.
const (
	CreditLevelExcellent = "excellent" // >= 90
	CreditLevelGood      = "good"      // 70..89
	CreditLevelNormal    = "normal"    // 60..69
	CreditLevelLow       = "low"       // < 60
)

// CreditLevel returns the human-readable level for a score.
func CreditLevel(score int) string {
	switch {
	case score >= 90:
		return CreditLevelExcellent
	case score >= 70:
		return CreditLevelGood
	case score >= 60:
		return CreditLevelNormal
	default:
		return CreditLevelLow
	}
}

// CreditAccount is a user's current credit standing.
type CreditAccount struct {
	UserID    int64  `json:"user_id"`
	UserName  string `json:"user_name,omitempty"`
	Score     int    `json:"score"`
	Level     string `json:"level"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// CreditTransaction is one points change on a user's credit account.
type CreditTransaction struct {
	ID           int64  `json:"id"`
	UserID       int64  `json:"user_id"`
	Type         string `json:"type"` // init|reward|penalty_overdue|penalty_damaged|penalty_lost|adjust
	Delta        int    `json:"delta"`
	BalanceAfter int    `json:"balance_after"`
	Reason       string `json:"reason,omitempty"`
	RefOrderID   int64  `json:"ref_order_id,omitempty"`
	CreatedAt    string `json:"created_at"`
}

// CreditQuery holds filter/paging params for listing credit transactions.
type CreditQuery struct {
	UserID   int64
	Type     string // "" | init | reward | penalty_overdue | penalty_damaged | penalty_lost | adjust
	Page     int
	PageSize int
}

// AdjustInput is the payload for a manual credit adjustment.
type AdjustInput struct {
	UserID int64  `json:"user_id"`
	Delta  int    `json:"delta"`  // may be positive or negative
	Reason string `json:"reason"` // free-text justification
}

// nowTS returns a full timestamp string.
func nowTS() string { return time.Now().Format("2006-01-02 15:04:05") }

// todayDate returns today's date string.
func todayDate() string { return time.Now().Format("2006-01-02") }

// dateOffset returns a date string offset by days from today.
func dateOffset(days int) string {
	return time.Now().AddDate(0, 0, days).Format("2006-01-02")
}
