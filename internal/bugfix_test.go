package internal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func TestBugfixReservationPagingAndDetailCategory(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "reservation-category")
	uid := mustCreateUser(t, s, "reservation-user", true)
	tid := mustCreateTool(t, s, "reservation-tool", cat, 5)

	cancelled := mustCreateReservation(t, s, uid, tid, 1)
	mustCreateReservation(t, s, uid, tid, 1)
	if _, err := s.CancelReservation(ctx, cancelled); err != nil {
		t.Fatal(err)
	}

	result, err := s.ListReservations(ctx, ReservationQuery{Status: "pending", Page: 1, PageSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.Page.Total != 1 || result.Page.TotalPage != 1 || len(result.Items) != 1 {
		t.Fatalf("unexpected filtered page: %+v", result)
	}
	detail, err := s.GetReservation(ctx, result.Items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.CategoryName == "" {
		t.Fatal("reservation detail must include category_name")
	}
}

func TestBugfixToolCategoryAndTimestampValidation(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "valid-category")

	tool, err := s.CreateTool(ctx, ToolInput{Name: "valid-tool", CategoryID: cat, Total: 2})
	if err != nil {
		t.Fatal(err)
	}
	if tool.UpdatedAt == "" {
		t.Fatal("new tool updated_at must be populated")
	}
	if _, err := s.CreateTool(ctx, ToolInput{Name: "missing-category", CategoryID: 999999, Total: 1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("create with missing category err=%v", err)
	}
	if err := s.DeleteCategory(ctx, cat); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTool(ctx, tool.ID, ToolInput{Name: tool.Name, CategoryID: cat, Total: tool.Total}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update with deleted category err=%v", err)
	}
}

func TestBugfixPendingReservationBlocksToolDeleteAndPickup(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "delete-category")
	uid := mustCreateUser(t, s, "delete-user", true)
	tid := mustCreateTool(t, s, "delete-tool", cat, 2)
	rid := mustCreateReservation(t, s, uid, tid, 1)

	if err := s.DeleteTool(ctx, tid); err == nil {
		t.Fatal("pending reservation must block tool deletion")
	}
	if _, err := s.Pickup(ctx, rid, PickupInput{}); err != nil {
		t.Fatalf("pickup after rejected deletion: %v", err)
	}
}

func TestBugfixInventoryCannotDropBelowOccupied(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "inventory-category")
	uid := mustCreateUser(t, s, "inventory-user", true)
	tid := mustCreateTool(t, s, "inventory-tool", cat, 3)
	b, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, Quantity: 2, ExpectedReturnDate: todayPlus(1)})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.UpdateTool(ctx, tid, ToolInput{Name: "inventory-tool", CategoryID: cat, Total: 1}); err == nil {
		t.Fatal("total below occupied quantity must be rejected")
	}
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good"}); err != nil {
		t.Fatal(err)
	}
	tool, _ := s.GetTool(ctx, tid)
	if tool.Available > tool.Total {
		t.Fatalf("available=%d exceeds total=%d", tool.Available, tool.Total)
	}
}

func TestBugfixDeleteMissingDoesNotAudit(t *testing.T) {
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
			t.Fatalf("missing %s deletion wrote %d audit logs", entity, count)
		}
	}
}

func TestBugfixBorrowAndReturnDateValidation(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "date-category")
	uid := mustCreateUser(t, s, "date-user", true)
	tid := mustCreateTool(t, s, "date-tool", cat, 3)

	cases := []BorrowInput{
		{UserID: uid, ToolID: tid, Quantity: -1, ExpectedReturnDate: todayPlus(1)},
		{UserID: uid, ToolID: tid, BorrowDate: "not-a-date", ExpectedReturnDate: todayPlus(1)},
		{UserID: uid, ToolID: tid, BorrowDate: todayPlus(2), ExpectedReturnDate: todayPlus(1)},
	}
	for _, input := range cases {
		if _, err := s.Borrow(ctx, input); err == nil {
			t.Fatalf("invalid borrow unexpectedly succeeded: %+v", input)
		}
	}
	b, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, BorrowDate: todayPlus(1), ExpectedReturnDate: todayPlus(2)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayPlus(0)}); err == nil {
		t.Fatal("return before borrow date must fail")
	}
}

func TestBugfixHTTPMethodAndQueryErrorsUseEnvelope(t *testing.T) {
	mux, _ := newTestHandler(t)
	cases := []struct {
		method string
		path   string
		status int
		code   int
	}{
		{http.MethodPatch, "/api/v1/users", http.StatusMethodNotAllowed, CodeMethodNotAllowed},
		{http.MethodPost, "/api/v1/stats/overdue", http.StatusMethodNotAllowed, CodeMethodNotAllowed},
		{http.MethodGet, "/api/v1/tools?available=maybe", http.StatusBadRequest, CodeInvalidParam},
		{http.MethodGet, "/api/v1/tools?category_id=abc", http.StatusBadRequest, CodeInvalidParam},
		{http.MethodGet, "/api/v1/users?page=zero", http.StatusBadRequest, CodeInvalidParam},
		{http.MethodGet, "/api/v1/borrows?user_id=-1", http.StatusBadRequest, CodeInvalidParam},
		{http.MethodGet, "/api/v1/reservations?status=unknown", http.StatusBadRequest, CodeInvalidParam},
		{http.MethodGet, "/api/v1/logs?page_size=101", http.StatusBadRequest, CodeInvalidParam},
	}
	for _, tc := range cases {
		w := do(t, mux, tc.method, tc.path, nil)
		if w.Code != tc.status {
			t.Errorf("%s %s status=%d body=%s", tc.method, tc.path, w.Code, w.Body.String())
			continue
		}
		var env Envelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Errorf("%s %s returned non-JSON body %q", tc.method, tc.path, w.Body.String())
			continue
		}
		if env.Code != tc.code {
			t.Errorf("%s %s code=%d want=%d", tc.method, tc.path, env.Code, tc.code)
		}
	}
}
