package internal

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestBugfixUserListFiltersMatchTotal(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	enabledID := mustCreateUser(t, s, "enabled-user", true)
	disabledID := mustCreateUser(t, s, "disabled-user", false)

	enabled, err := s.ListUsers(ctx, BorrowQuery{Status: "enabled", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if enabled.Page.Total != 1 || len(enabled.Items) != 1 || enabled.Items[0].ID != enabledID {
		t.Fatalf("enabled result mismatch: %+v", enabled)
	}
	byID, err := s.ListUsers(ctx, BorrowQuery{UserID: disabledID, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if byID.Page.Total != 1 || len(byID.Items) != 1 || byID.Items[0].ID != disabledID {
		t.Fatalf("user ID result mismatch: %+v", byID)
	}
}

func TestBugfixCategoryRestoreAndReferenceProtection(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	name := t.Name() + "-category"
	category, err := s.CreateCategory(ctx, CategoryInput{Name: name, Description: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCategory(ctx, category.ID); err != nil {
		t.Fatal(err)
	}
	restored, err := s.CreateCategory(ctx, CategoryInput{Name: name, Description: "restored"})
	if err != nil {
		t.Fatalf("recreate soft-deleted category: %v", err)
	}
	if restored.ID != category.ID || restored.Description != "restored" {
		t.Fatalf("restored category=%+v original=%+v", restored, category)
	}

	tool := mustCreateTool(t, s, "referencing-tool", restored.ID, 2)
	if err := s.DeleteCategory(ctx, restored.ID); err == nil {
		t.Fatal("referenced category deletion must fail")
	}
	gotTool, err := s.GetTool(ctx, tool)
	if err != nil {
		t.Fatal(err)
	}
	if gotTool.CategoryName != name {
		t.Fatalf("tool category name=%q want %q", gotTool.CategoryName, name)
	}
	categories, err := s.ListCategories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range categories {
		if item.ID == restored.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("referenced category missing from category list")
	}
}

func TestBugfixToolCategoryTimestampAndInventoryValidation(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "active-category")
	deletedCat := mustCreateCategory(t, s, "deleted-category")
	if err := s.DeleteCategory(ctx, deletedCat); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTool(ctx, ToolInput{Name: "invalid-tool", CategoryID: deletedCat, Total: 1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("create with deleted category err=%v", err)
	}

	tool, err := s.CreateTool(ctx, ToolInput{Name: "valid-tool", CategoryID: cat, Total: 3})
	if err != nil {
		t.Fatal(err)
	}
	if tool.UpdatedAt == "" {
		t.Fatal("new tool updated_at must be populated")
	}
	uid := mustCreateUser(t, s, "borrower", true)
	b, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tool.ID, Quantity: 2, ExpectedReturnDate: todayPlus(1)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTool(ctx, tool.ID, ToolInput{Name: tool.Name, CategoryID: cat, Total: 1}); err == nil {
		t.Fatal("total below unreturned quantity must fail")
	}
	if _, err := s.UpdateTool(ctx, tool.ID, ToolInput{Name: tool.Name, CategoryID: deletedCat, Total: 3}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update with deleted category err=%v", err)
	}
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good"}); err != nil {
		t.Fatal(err)
	}
	tool, _ = s.GetTool(ctx, tool.ID)
	if tool.Available > tool.Total {
		t.Fatalf("available=%d exceeds total=%d", tool.Available, tool.Total)
	}
}

func TestBugfixBorrowAndReturnDateValidationPreventsReward(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "date-category")
	uid := mustCreateUser(t, s, "date-user", true)
	tid := mustCreateTool(t, s, "date-tool", cat, 2)

	if _, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, BorrowDate: "bad-date", ExpectedReturnDate: todayPlus(1)}); err == nil {
		t.Fatal("invalid borrow date must fail")
	}
	b, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, BorrowDate: todayPlus(1), ExpectedReturnDate: todayPlus(2)})
	if err != nil {
		t.Fatal(err)
	}
	before := creditScore(t, s, uid)
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayDate()}); err == nil {
		t.Fatal("actual return before borrow date must fail")
	}
	if after := creditScore(t, s, uid); after != before {
		t.Fatalf("invalid return changed score %d->%d", before, after)
	}
	order, err := s.GetBorrow(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if order.Status != "borrowed" {
		t.Fatalf("invalid return changed order status to %s", order.Status)
	}
}

func TestBugfixMissingDeletesDoNotWriteAudit(t *testing.T) {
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
			t.Fatalf("missing %s deletion wrote an audit log", entity)
		}
	}
}

func TestBugfixConcurrentBorrowAndInventoryUpdatePreserveStock(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "concurrent-category")
	tid := mustCreateTool(t, s, "concurrent-tool", cat, 20)

	const borrowers = 5
	userIDs := make([]int64, borrowers)
	for i := range userIDs {
		userIDs[i] = mustCreateUser(t, s, "concurrent-user", true)
	}
	start := make(chan struct{})
	errCh := make(chan error, borrowers+1)
	var wg sync.WaitGroup
	for _, uid := range userIDs {
		wg.Add(1)
		go func(userID int64) {
			defer wg.Done()
			<-start
			_, err := s.Borrow(ctx, BorrowInput{UserID: userID, ToolID: tid, Quantity: 1, ExpectedReturnDate: todayPlus(1)})
			errCh <- err
		}(uid)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		_, err := s.UpdateTool(ctx, tid, ToolInput{Name: "concurrent-tool", CategoryID: cat, Total: 18})
		errCh <- err
	}()
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent operation: %v", err)
		}
	}
	tool, err := s.GetTool(ctx, tid)
	if err != nil {
		t.Fatal(err)
	}
	if tool.Total != 18 || tool.Available != 18-borrowers {
		t.Fatalf("concurrent stock total/available=%d/%d want 18/%d", tool.Total, tool.Available, 18-borrowers)
	}
}
