package internal

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func createDamagedRepair(t *testing.T, s *Service, uid, tid int64, quantity int) RepairOrder {
	t.Helper()
	ctx := context.Background()
	b, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, Quantity: quantity, ExpectedReturnDate: todayPlus(1)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "damaged", Remark: "needs repair"}); err != nil {
		t.Fatal(err)
	}
	result, err := s.ListRepairs(ctx, RepairQuery{BorrowOrderID: b.ID, Page: 1, PageSize: 10})
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("repair lookup result=%+v err=%v", result, err)
	}
	return result.Items[0]
}

func TestBugfixUserListFiltersShareArguments(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	enabledID := mustCreateUser(t, s, "enabled", true)
	disabledID := mustCreateUser(t, s, "disabled", false)

	enabled, err := s.ListUsers(ctx, BorrowQuery{Status: "enabled", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if enabled.Page.Total != 1 || len(enabled.Items) != 1 || enabled.Items[0].ID != enabledID {
		t.Fatalf("enabled filter mismatch: %+v", enabled)
	}
	byID, err := s.ListUsers(ctx, BorrowQuery{UserID: disabledID, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if byID.Page.Total != 1 || len(byID.Items) != 1 || byID.Items[0].ID != disabledID {
		t.Fatalf("user_id filter mismatch: %+v", byID)
	}
}

func TestBugfixRepairEndDateIncludesWholeDay(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "date-category")
	uid := mustCreateUser(t, s, "date-user", true)
	tid := mustCreateTool(t, s, "date-tool", cat, 2)
	createDamagedRepair(t, s, uid, tid, 1)

	result, err := s.ListRepairs(ctx, RepairQuery{EndDate: todayDate(), Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result.Page.Total != 1 || len(result.Items) != 1 {
		t.Fatalf("end_date omitted same-day repair: %+v", result)
	}
}

func TestBugfixRepairStatisticsAndDateValidation(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "stats-category")
	uid := mustCreateUser(t, s, "stats-user", true)
	tid := mustCreateTool(t, s, "stats-tool", cat, 3)
	repair := createDamagedRepair(t, s, uid, tid, 2)
	if _, err := s.UpdateRepairStatus(ctx, repair.ID, RepairCancelled, "cancelled"); err != nil {
		t.Fatal(err)
	}

	stats, err := s.RepairStatistics(ctx, RepairQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 0 || stats.Quantity != 0 || stats.Cancelled != 1 {
		t.Fatalf("cancelled repair statistics mismatch: %+v", stats)
	}
	if _, err := s.RepairStatistics(ctx, RepairQuery{StartDate: "bad-date"}); err == nil {
		t.Fatal("invalid start_date must fail")
	}
}

func TestBugfixRepairAuditHasFromAndToStatus(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "audit-category")
	uid := mustCreateUser(t, s, "audit-user", true)
	tid := mustCreateTool(t, s, "audit-tool", cat, 2)
	repair := createDamagedRepair(t, s, uid, tid, 1)
	if _, err := s.UpdateRepairStatus(ctx, repair.ID, Repairing, "started"); err != nil {
		t.Fatal(err)
	}
	var detail string
	if err := s.db.QueryRowContext(ctx, "SELECT detail FROM operation_logs WHERE operation_type='repair_status' AND entity_id=? ORDER BY id DESC LIMIT 1", repair.ID).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, "from_status=pending") || !strings.Contains(detail, "to_status=repairing") {
		t.Fatalf("incomplete audit detail %q", detail)
	}
}

func TestBugfixToolValidationAndOccupiedInventory(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "tool-category")
	uid := mustCreateUser(t, s, "tool-user", true)

	tool, err := s.CreateTool(ctx, ToolInput{Name: "tool", CategoryID: cat, Total: 3})
	if err != nil {
		t.Fatal(err)
	}
	if tool.UpdatedAt == "" {
		t.Fatal("new tool updated_at must be populated")
	}
	if _, err := s.CreateTool(ctx, ToolInput{Name: "missing", CategoryID: 999999, Total: 1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing category create err=%v", err)
	}
	repair := createDamagedRepair(t, s, uid, tool.ID, 2)
	if _, err := s.UpdateTool(ctx, tool.ID, ToolInput{Name: tool.Name, CategoryID: cat, Total: 1}); err == nil {
		t.Fatal("total below repair quantity must fail")
	}
	if err := s.DeleteCategory(ctx, cat); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTool(ctx, tool.ID, ToolInput{Name: tool.Name, CategoryID: cat, Total: 3}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted category update err=%v", err)
	}
	if repair.Status != RepairPending {
		t.Fatalf("unexpected repair status %s", repair.Status)
	}
}

func TestBugfixBorrowReturnDateValidation(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "borrow-date-category")
	uid := mustCreateUser(t, s, "borrow-date-user", true)
	tid := mustCreateTool(t, s, "borrow-date-tool", cat, 2)

	if _, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, BorrowDate: "bad-date", ExpectedReturnDate: todayPlus(1)}); err == nil {
		t.Fatal("invalid borrow_date must fail")
	}
	if _, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, BorrowDate: todayPlus(2), ExpectedReturnDate: todayPlus(1)}); err == nil {
		t.Fatal("expected return before borrow date must fail")
	}
	b, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, BorrowDate: todayPlus(1), ExpectedReturnDate: todayPlus(2)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayDate()}); err == nil {
		t.Fatal("actual return before borrow date must fail")
	}
}

func TestBugfixMissingDeleteAndRepairRecords(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	for entity, deleteFn := range map[string]func() error{
		"user":     func() error { return s.DeleteUser(ctx, 999999) },
		"category": func() error { return s.DeleteCategory(ctx, 999999) },
		"tool":     func() error { return s.DeleteTool(ctx, 999999) },
	} {
		if err := deleteFn(); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete missing %s err=%v", entity, err)
		}
		var count int
		if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM operation_logs WHERE operation_type='delete' AND entity_type=?", entity).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("missing %s delete wrote an audit log", entity)
		}
	}
	if _, err := s.ListRepairRecords(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing repair records err=%v", err)
	}
}
