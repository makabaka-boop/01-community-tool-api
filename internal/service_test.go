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
	tool, _ := s.GetTool(ctx, tid)
	if tool.Available != 1 {
		t.Fatalf("damaged return available=%d want 1", tool.Available)
	}
	repairs, err := s.ListRepairs(ctx, RepairQuery{Page: 1, PageSize: 10})
	if err != nil || len(repairs.Items) != 1 {
		t.Fatalf("repairs=%+v err=%v want one repair", repairs.Items, err)
	}
	if repairs.Items[0].BorrowOrderID != b.ID || repairs.Items[0].Quantity != 1 || repairs.Items[0].Status != RepairPending {
		t.Fatalf("repair=%+v", repairs.Items[0])
	}
}

func TestRepairStatusTransitionsRestoreOrScrap(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "维修用户", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)
	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, Quantity: 2, ExpectedReturnDate: todayPlus(1)})
	_, err := s.Return(ctx, b.ID, ReturnInput{Condition: "damaged", Remark: "机身裂开"})
	if err != nil {
		t.Fatalf("return damaged: %v", err)
	}
	repairs, _ := s.ListRepairs(ctx, RepairQuery{Page: 1, PageSize: 10})
	rid := repairs.Items[0].ID
	if _, err := s.UpdateRepairStatus(ctx, rid, Repairing, "已送修"); err != nil {
		t.Fatalf("repairing: %v", err)
	}
	if _, err := s.UpdateRepairStatus(ctx, rid, RepairRepaired, "更换零件"); err != nil {
		t.Fatalf("repaired: %v", err)
	}
	tool, _ := s.GetTool(ctx, tid)
	if tool.Available != 3 || tool.Total != 3 {
		t.Fatalf("repaired tool=%+v want available/total 3/3", tool)
	}
	if _, err := s.UpdateRepairStatus(ctx, rid, RepairScrapped, "重复报废"); err != ErrRepairTransition {
		t.Fatalf("terminal transition err=%v want ErrRepairTransition", err)
	}

	b2, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, Quantity: 1, ExpectedReturnDate: todayPlus(1)})
	_, _ = s.Return(ctx, b2.ID, ReturnInput{Condition: "damaged", Remark: "无法修复"})
	repairs, _ = s.ListRepairs(ctx, RepairQuery{Page: 1, PageSize: 10})
	var scrapID int64
	for _, r := range repairs.Items {
		if r.BorrowOrderID == b2.ID {
			scrapID = r.ID
		}
	}
	if _, err := s.UpdateRepairStatus(ctx, scrapID, RepairScrapped, "报废"); err != nil {
		t.Fatalf("scrapped: %v", err)
	}
	tool, _ = s.GetTool(ctx, tid)
	if tool.Total != 2 || tool.Available != 2 {
		t.Fatalf("scrapped tool=%+v want available/total 2/2", tool)
	}
	records, err := s.ListRepairRecords(ctx, scrapID)
	if err != nil || len(records) != 2 {
		t.Fatalf("records=%+v err=%v want initial+transition", records, err)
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
