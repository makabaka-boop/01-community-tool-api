package internal

import (
	"context"
	"testing"

	"log/slog"
	"os"
)

// newTestService returns a Service backed by a fresh in-memory SQLite DB.
func newTestService(t *testing.T) *Service {
	t.Helper()
	db, err := OpenDB(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewService(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
}

func mustCreateCategory(t *testing.T, s *Service, name string) int64 {
	t.Helper()
	c, err := s.CreateCategory(context.Background(), CategoryInput{Name: t.Name() + "-" + name})
	if err != nil {
		t.Fatalf("create category: %v", err)
	}
	return c.ID
}

func mustCreateUser(t *testing.T, s *Service, name string, enabled bool) int64 {
	t.Helper()
	en := enabled
	u, err := s.CreateUser(context.Background(), UserInput{Name: name, Enabled: &en})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u.ID
}

func mustCreateTool(t *testing.T, s *Service, name string, catID int64, total int) int64 {
	t.Helper()
	tl, err := s.CreateTool(context.Background(), ToolInput{Name: name, CategoryID: catID, Total: total})
	if err != nil {
		t.Fatalf("create tool: %v", err)
	}
	return tl.ID
}

func todayPlus(days int) string {
	return dateOffset(days)
}

var _ = todayPlus // used in tests

func mustCreateReservation(t *testing.T, s *Service, uid, tid int64, qty int) int64 {
	t.Helper()
	r, err := s.CreateReservation(context.Background(), ReservationInput{
		UserID:             uid,
		ToolID:             tid,
		Quantity:           qty,
		ExpectedPickupDate: todayPlus(1),
		ExpectedReturnDate: todayPlus(5),
	})
	if err != nil {
		t.Fatalf("create reservation: %v", err)
	}
	return r.ID
}

func TestReservation_CreateDecrementsStock(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约甲", true)
	tid := mustCreateTool(t, s, "电钻", cat, 5)

	r, err := s.CreateReservation(ctx, ReservationInput{
		UserID: uid, ToolID: tid, Quantity: 2,
		ExpectedPickupDate: todayPlus(1), ExpectedReturnDate: todayPlus(5),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if r.Status != "pending" {
		t.Fatalf("status=%s want pending", r.Status)
	}
	tl, _ := s.GetTool(ctx, tid)
	if tl.Available != 3 {
		t.Fatalf("available=%d want 3", tl.Available)
	}
}

func TestReservation_CancelRestoresAndRepeatNoDoubleRestore(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约乙", true)
	tid := mustCreateTool(t, s, "电钻", cat, 5)

	rid := mustCreateReservation(t, s, uid, tid, 2) // 5 -> 3
	if _, err := s.CancelReservation(ctx, rid); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	tl, _ := s.GetTool(ctx, tid)
	if tl.Available != 5 {
		t.Fatalf("after cancel available=%d want 5", tl.Available)
	}
	_, _ = s.CancelReservation(ctx, rid)
	tl, _ = s.GetTool(ctx, tid)
	if tl.Available != 5 {
		t.Fatalf("after repeat cancel available=%d want 5 (no double restore)", tl.Available)
	}
}

func TestReservation_PickupCreatesBorrowNoDoubleDecrement(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约丙", true)
	tid := mustCreateTool(t, s, "电钻", cat, 5)

	rid := mustCreateReservation(t, s, uid, tid, 2) // 5 -> 3
	r, err := s.Pickup(ctx, rid, PickupInput{Remark: "确认取用"})
	if err != nil {
		t.Fatalf("pickup: %v", err)
	}
	if r.Status != "fulfilled" {
		t.Fatalf("status=%s want fulfilled", r.Status)
	}
	if r.BorrowOrderID == 0 {
		t.Fatal("borrow_order_id not set")
	}
	// Stock was already reserved at creation; pickup must not decrement again.
	tl, _ := s.GetTool(ctx, tid)
	if tl.Available != 3 {
		t.Fatalf("after pickup available=%d want 3 (no second decrement)", tl.Available)
	}
	b, err := s.GetBorrow(ctx, r.BorrowOrderID)
	if err != nil {
		t.Fatalf("get borrow: %v", err)
	}
	if b.Quantity != 2 || b.Status != "borrowed" {
		t.Fatalf("borrow qty=%d status=%s want 2/borrowed", b.Quantity, b.Status)
	}
}

func TestReservation_DisabledUser(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约丁", false)
	tid := mustCreateTool(t, s, "电钻", cat, 5)

	_, err := s.CreateReservation(ctx, ReservationInput{
		UserID: uid, ToolID: tid,
		ExpectedPickupDate: todayPlus(1), ExpectedReturnDate: todayPlus(5),
	})
	if err != ErrUserDisabled {
		t.Fatalf("err=%v want ErrUserDisabled", err)
	}
}

func TestReservation_InsufficientStock(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约戊", true)
	tid := mustCreateTool(t, s, "电钻", cat, 1)

	_, err := s.CreateReservation(ctx, ReservationInput{
		UserID: uid, ToolID: tid, Quantity: 5,
		ExpectedPickupDate: todayPlus(1), ExpectedReturnDate: todayPlus(5),
	})
	if err != ErrNoStock {
		t.Fatalf("err=%v want ErrNoStock", err)
	}
}

func TestReservation_NegativeQuantity(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约数量", true)
	tid := mustCreateTool(t, s, "电钻", cat, 5)

	_, err := s.CreateReservation(ctx, ReservationInput{
		UserID: uid, ToolID: tid, Quantity: -1,
		ExpectedPickupDate: todayPlus(1), ExpectedReturnDate: todayPlus(5),
	})
	if err != ErrInvalidParam {
		t.Fatalf("err=%v want ErrInvalidParam", err)
	}
}

func TestReservation_MaxFivePending(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约己", true)
	// Six distinct tools so stock never blocks the pending-count check.
	for i := 0; i < 6; i++ {
		tid := mustCreateTool(t, s, "电钻", cat, 2)
		_, err := s.CreateReservation(ctx, ReservationInput{
			UserID: uid, ToolID: tid,
			ExpectedPickupDate: todayPlus(1), ExpectedReturnDate: todayPlus(5),
		})
		if i < 5 && err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
		if i == 5 && err != ErrTooManyReserve {
			t.Fatalf("create 6 err=%v want ErrTooManyReserve", err)
		}
	}
}

func TestReservation_InvalidStateTransitions(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约庚", true)
	tid := mustCreateTool(t, s, "电钻", cat, 5)

	// A fulfilled reservation cannot be cancelled or picked up again.
	rid := mustCreateReservation(t, s, uid, tid, 1)
	if _, err := s.Pickup(ctx, rid, PickupInput{}); err != nil {
		t.Fatalf("pickup: %v", err)
	}
	if _, err := s.CancelReservation(ctx, rid); err != ErrReservationState {
		t.Fatalf("cancel fulfilled err=%v want ErrReservationState", err)
	}
	if _, err := s.Pickup(ctx, rid, PickupInput{}); err != ErrReservationState {
		t.Fatalf("pickup fulfilled err=%v want ErrReservationState", err)
	}

	// A cancelled reservation cannot be picked up.
	rid2 := mustCreateReservation(t, s, uid, tid, 1)
	if _, err := s.CancelReservation(ctx, rid2); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := s.Pickup(ctx, rid2, PickupInput{}); err != ErrReservationState {
		t.Fatalf("pickup cancelled err=%v want ErrReservationState", err)
	}
}

func TestReservation_ListFiltersAndPaging(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约辛", true)
	tid := mustCreateTool(t, s, "电钻", cat, 10)

	// 3 pending, 1 cancelled.
	r1 := mustCreateReservation(t, s, uid, tid, 1)
	mustCreateReservation(t, s, uid, tid, 1)
	mustCreateReservation(t, s, uid, tid, 1)
	mustCreateReservation(t, s, uid, tid, 1)
	if _, err := s.CancelReservation(ctx, r1); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	// No status filter: total reflects all 4 reservations.
	res, err := s.ListReservations(ctx, ReservationQuery{UserID: uid, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(res.Items) != 4 {
		t.Fatalf("list all items=%d want 4", len(res.Items))
	}
	if res.Page.Total != 4 {
		t.Fatalf("list all total=%d want 4", res.Page.Total)
	}
	// The list view joins categories, so category_name is populated.
	if res.Items[0].CategoryName == "" {
		t.Fatalf("list item missing category_name")
	}

	// Status filtering applies to returned items.
	pending, err := s.ListReservations(ctx, ReservationQuery{UserID: uid, Status: "pending", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("list pending: %v", err)
	}
	if len(pending.Items) != 3 {
		t.Fatalf("list pending items=%d want 3", len(pending.Items))
	}
	for _, r := range pending.Items {
		if r.Status != "pending" {
			t.Fatalf("expected pending got %s", r.Status)
		}
	}
}

func TestReservation_PickupRevalidatesUserAndBorrowLimit(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "取用校验", true)
	reservedTool := mustCreateTool(t, s, "预约工具", cat, 2)
	rid := mustCreateReservation(t, s, uid, reservedTool, 1)

	if _, err := s.db.ExecContext(ctx, "UPDATE users SET enabled=0 WHERE id=?", uid); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	if _, err := s.Pickup(ctx, rid, PickupInput{}); err != ErrUserDisabled {
		t.Fatalf("disabled pickup err=%v want ErrUserDisabled", err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE users SET enabled=1 WHERE id=?", uid); err != nil {
		t.Fatalf("enable user: %v", err)
	}

	for i := 0; i < maxUnreturnedBorrows; i++ {
		tid := mustCreateTool(t, s, "借用工具", cat, 1)
		if _, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(5)}); err != nil {
			t.Fatalf("borrow %d: %v", i, err)
		}
	}
	if _, err := s.Pickup(ctx, rid, PickupInput{}); err != ErrTooManyBorrow {
		t.Fatalf("limited pickup err=%v want ErrTooManyBorrow", err)
	}
	r, err := s.GetReservation(ctx, rid)
	if err != nil || r.Status != "pending" || r.BorrowOrderID != 0 {
		t.Fatalf("reservation changed after rejected pickup: %+v err=%v", r, err)
	}
}

func TestReservation_OperationLogs(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "日志用户", true)
	tid := mustCreateTool(t, s, "日志工具", cat, 3)

	cancelID := mustCreateReservation(t, s, uid, tid, 1)
	if _, err := s.CancelReservation(ctx, cancelID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	pickupID := mustCreateReservation(t, s, uid, tid, 1)
	if _, err := s.Pickup(ctx, pickupID, PickupInput{}); err != nil {
		t.Fatalf("pickup: %v", err)
	}

	var createCount, cancelCount, pickupCount int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM operation_logs WHERE entity_type='reservation' AND operation_type='create'").Scan(&createCount); err != nil {
		t.Fatalf("count create logs: %v", err)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM operation_logs WHERE entity_type='reservation' AND operation_type='cancel'").Scan(&cancelCount); err != nil {
		t.Fatalf("count cancel logs: %v", err)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM operation_logs WHERE entity_type='reservation' AND operation_type='pickup'").Scan(&pickupCount); err != nil {
		t.Fatalf("count pickup logs: %v", err)
	}
	if createCount != 2 || cancelCount != 1 || pickupCount != 1 {
		t.Fatalf("reservation logs create/cancel/pickup=%d/%d/%d want 2/1/1", createCount, cancelCount, pickupCount)
	}
}

func TestReservation_GetDetail(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "预约壬", true)
	tid := mustCreateTool(t, s, "电钻", cat, 5)
	rid := mustCreateReservation(t, s, uid, tid, 2)

	r, err := s.GetReservation(ctx, rid)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if r.ID != rid || r.UserID != uid || r.ToolID != tid || r.Quantity != 2 || r.Status != "pending" {
		t.Fatalf("detail mismatch: %+v", r)
	}
	if r.UserName == "" || r.ToolName == "" {
		t.Fatalf("detail missing user/tool name")
	}
}

func TestBorrow_SuccessAndStockDecrement(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "张三", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	b, err := s.Borrow(ctx, BorrowInput{
		UserID: uid, ToolID: tid, Quantity: 2,
		ExpectedReturnDate: todayPlus(3),
	})
	if err != nil {
		t.Fatalf("borrow: %v", err)
	}
	if b.Status != "borrowed" {
		t.Fatalf("status=%s want borrowed", b.Status)
	}
	tl, _ := s.GetTool(ctx, tid)
	if tl.Available != 1 {
		t.Fatalf("available=%d want 1", tl.Available)
	}
}

func TestBorrow_DisabledUser(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "李四", false)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	_, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	if err != ErrUserDisabled {
		t.Fatalf("err=%v want ErrUserDisabled", err)
	}
}

func TestBorrow_InsufficientStock(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "王五", true)
	tid := mustCreateTool(t, s, "电钻", cat, 1)

	_, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, Quantity: 5, ExpectedReturnDate: todayPlus(1)})
	if err != ErrNoStock {
		t.Fatalf("err=%v want ErrNoStock", err)
	}
}

func TestBorrow_ExpectedDateTooEarly(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "赵六", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	_, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(-1)})
	if err != ErrDateTooEarly {
		t.Fatalf("err=%v want ErrDateTooEarly", err)
	}
}

func TestBorrow_MaxFiveUnreturned(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "钱七", true)
	// create 6 tools to avoid stock exhaustion
	for i := 0; i < 6; i++ {
		tid := mustCreateTool(t, s, "电钻", cat, 1)
		_, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(3)})
		if i < 5 && err != nil {
			t.Fatalf("borrow %d: %v", i, err)
		}
		if i == 5 && err != ErrTooManyBorrow {
			t.Fatalf("borrow 6 err=%v want ErrTooManyBorrow", err)
		}
	}
}

func TestReturn_SuccessAndStockRestore(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "孙八", true)
	tid := mustCreateTool(t, s, "电钻", cat, 2)

	b, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, Quantity: 1, ExpectedReturnDate: todayPlus(1)})
	if err != nil {
		t.Fatalf("borrow: %v", err)
	}
	out, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good"})
	if err != nil {
		t.Fatalf("return: %v", err)
	}
	if out.Status != "returned" {
		t.Fatalf("status=%s want returned", out.Status)
	}
	tl, _ := s.GetTool(ctx, tid)
	if tl.Available != 2 {
		t.Fatalf("available=%d want 2", tl.Available)
	}
}

func TestReturn_DuplicateReturn(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "周九", true)
	tid := mustCreateTool(t, s, "电钻", cat, 2)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good"}); err != nil {
		t.Fatalf("first return: %v", err)
	}
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good"}); err != ErrDuplicateReturn {
		t.Fatalf("second return err=%v want ErrDuplicateReturn", err)
	}
}

func TestReturn_DamagedRequiresRemark(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "吴十", true)
	tid := mustCreateTool(t, s, "电钻", cat, 2)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "damaged", Remark: ""}); err == nil {
		t.Fatal("expected error for damaged without remark")
	}
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "damaged", Remark: "钻头断裂"}); err != nil {
		t.Fatalf("return damaged with remark: %v", err)
	}
}

func TestReturn_LostDoesNotRestoreStock(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "郑一", true)
	tid := mustCreateTool(t, s, "电钻", cat, 2)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, Quantity: 1, ExpectedReturnDate: todayPlus(1)})
	_, err := s.Return(ctx, b.ID, ReturnInput{Condition: "lost", Remark: "工具丢失"})
	if err != nil {
		t.Fatalf("return lost: %v", err)
	}
	tl, _ := s.GetTool(ctx, tid)
	if tl.Available != 1 {
		t.Fatalf("available=%d want 1 (lost does not restore)", tl.Available)
	}
}

func TestReturn_OverdueDays(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "冯二", true)
	tid := mustCreateTool(t, s, "电钻", cat, 5)

	// borrow with a due date 3 days in the past is allowed only at borrow time
	// if expected >= today; so borrow today+1 then return today+4 (3 days late).
	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	out, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayPlus(4)})
	if err != nil {
		t.Fatalf("return: %v", err)
	}
	if out.OverdueDays != 3 {
		t.Fatalf("overdue=%d want 3", out.OverdueDays)
	}
}

func TestSoftDeleteUser_HistoryRetained(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "陈三", true)
	tid := mustCreateTool(t, s, "电钻", cat, 2)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	if err := s.DeleteUser(ctx, uid); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	// history still retrievable
	got, err := s.GetBorrow(ctx, b.ID)
	if err != nil {
		t.Fatalf("get borrow after user delete: %v", err)
	}
	if got.UserID != uid {
		t.Fatalf("user_id mismatch")
	}
}

func TestListTools_FilterPagingSort(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	cat2 := mustCreateCategory(t, s, "梯具")
	mustCreateTool(t, s, "电钻A", cat, 1)
	bID := mustCreateTool(t, s, "电钻B", cat, 1)
	mustCreateTool(t, s, "人字梯", cat2, 2)
	// drain 电钻B stock so it is unavailable
	if _, err := s.db.ExecContext(ctx, "UPDATE tools SET available=0 WHERE id=?", bID); err != nil {
		t.Fatalf("drain stock: %v", err)
	}

	// name filter
	res, err := s.ListTools(ctx, ToolQuery{Name: "电钻", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("name filter items=%d want 2", len(res.Items))
	}

	// available filter (only A and 人字梯 have stock)
	avail := true
	res, _ = s.ListTools(ctx, ToolQuery{Available: &avail, Page: 1, PageSize: 10})
	if len(res.Items) != 2 {
		t.Fatalf("available filter items=%d want 2", len(res.Items))
	}
	// unavailable filter (only B)
	unavail := false
	res, _ = s.ListTools(ctx, ToolQuery{Available: &unavail, Page: 1, PageSize: 10})
	if len(res.Items) != 1 {
		t.Fatalf("unavailable filter items=%d want 1", len(res.Items))
	}

	// category filter
	res, _ = s.ListTools(ctx, ToolQuery{CategoryID: cat2, Page: 1, PageSize: 10})
	if len(res.Items) != 1 {
		t.Fatalf("category filter items=%d want 1", len(res.Items))
	}

	// paging
	res, _ = s.ListTools(ctx, ToolQuery{Page: 1, PageSize: 2})
	if len(res.Items) != 2 || res.Page.Total != 3 {
		t.Fatalf("paging items=%d total=%d want 2/3", len(res.Items), res.Page.Total)
	}
}

func TestStats_TodayDueAndOverdue(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "统计用户", true)
	tDue := mustCreateTool(t, s, "到期工具", cat, 2)
	tOver := mustCreateTool(t, s, "逾期工具", cat, 2)

	// one due today, one overdue (expected yesterday but borrow allowed only
	// for expected>=today; emulate overdue by borrowing with due=today then
	// checking overdue list is empty, and a due-today shows in today-due).
	_, _ = s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tDue, ExpectedReturnDate: todayPlus(0)})
	_, _ = s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tOver, ExpectedReturnDate: todayPlus(0)})

	due, err := s.StatsTodayDue(ctx)
	if err != nil {
		t.Fatalf("today due: %v", err)
	}
	if len(due) != 2 {
		t.Fatalf("today due=%d want 2", len(due))
	}

	// Mark one as overdue by setting expected_return_date in the past directly.
	if _, err := s.db.ExecContext(ctx,
		"UPDATE borrow_orders SET expected_return_date=? WHERE tool_id=?", todayPlus(-2), tOver); err != nil {
		t.Fatalf("update expected: %v", err)
	}
	over, err := s.StatsOverdue(ctx)
	if err != nil {
		t.Fatalf("overdue: %v", err)
	}
	if len(over) != 1 {
		t.Fatalf("overdue=%d want 1", len(over))
	}
	if over[0].ToolID != tOver {
		t.Fatalf("overdue tool mismatch")
	}
}

func TestSeed_CategoriesCreatedOnce(t *testing.T) {
	s := newTestService(t)
	cats, err := s.ListCategories(context.Background())
	if err != nil {
		t.Fatalf("list categories: %v", err)
	}
	if len(cats) < 4 {
		t.Fatalf("seeded categories=%d want >=4", len(cats))
	}
}
