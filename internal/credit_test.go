package internal

import (
	"context"
	"strings"
	"testing"
)

// ---------- credit test helpers ----------

// creditScore reads a user's current credit score directly from the DB.
func creditScore(t *testing.T, s *Service, userID int64) int {
	t.Helper()
	var score int
	if err := s.db.QueryRow("SELECT score FROM credit_accounts WHERE user_id=?", userID).Scan(&score); err != nil {
		t.Fatalf("read credit score for user %d: %v", userID, err)
	}
	return score
}

// creditTxCount returns how many credit transactions exist for a user.
func creditTxCount(t *testing.T, s *Service, userID int64) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM credit_transactions WHERE user_id=?", userID).Scan(&n); err != nil {
		t.Fatalf("count credit tx for user %d: %v", userID, err)
	}
	return n
}

// creditTxTypes returns the transaction types (in id order) for a user.
func creditTxTypes(t *testing.T, s *Service, userID int64) []string {
	t.Helper()
	rows, err := s.db.Query("SELECT type FROM credit_transactions WHERE user_id=? ORDER BY id", userID)
	if err != nil {
		t.Fatalf("query credit tx types: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var tp string
		if err := rows.Scan(&tp); err != nil {
			t.Fatalf("scan tx type: %v", err)
		}
		out = append(out, tp)
	}
	return out
}

// lastAuditDetail returns the detail of the most recent audit log row matching
// entity_type and entity_id.
func lastAuditDetail(t *testing.T, s *Service, etype string, eid int64) string {
	t.Helper()
	var detail string
	err := s.db.QueryRow(
		"SELECT detail FROM operation_logs WHERE entity_type=? AND entity_id=? ORDER BY id DESC LIMIT 1",
		etype, eid).Scan(&detail)
	if err != nil {
		t.Fatalf("read audit detail %s/%d: %v", etype, eid, err)
	}
	return detail
}

// adjustDownTo sets a user's score to target by applying manual adjustments,
// returning the final account. Used to stage threshold scenarios.
func adjustDownTo(t *testing.T, s *Service, userID int64, target int) CreditAccount {
	t.Helper()
	ctx := context.Background()
	cur := creditScore(t, s, userID)
	delta := target - cur
	if delta == 0 {
		a, _ := s.GetUserCredit(ctx, userID)
		return a
	}
	a, err := s.AdjustCredit(ctx, AdjustInput{UserID: userID, Delta: delta, Reason: "测试调整积分"})
	if err != nil {
		t.Fatalf("adjust %d->%d: %v", cur, target, err)
	}
	if a.Score != target {
		t.Fatalf("adjust result score=%d want %d", a.Score, target)
	}
	return a
}

// ---------- normal behaviour ----------

func TestCredit_NewUserInitialised(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	uid := mustCreateUser(t, s, "信用用户", true)

	a, err := s.GetUserCredit(ctx, uid)
	if err != nil {
		t.Fatalf("get credit: %v", err)
	}
	if a.Score != CreditBaseScore {
		t.Fatalf("initial score=%d want %d", a.Score, CreditBaseScore)
	}
	if a.Level != CreditLevelExcellent {
		t.Fatalf("initial level=%s want %s", a.Level, CreditLevelExcellent)
	}
	// an init transaction should be present.
	if got := creditTxTypes(t, s, uid); len(got) != 1 || got[0] != CreditTxInit {
		t.Fatalf("init tx types=%v want [init]", got)
	}
}

func TestCredit_UserDetailIncludesScoreAndLevel(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	uid := mustCreateUser(t, s, "详情用户", true)

	u, err := s.GetUser(ctx, uid)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if u.Score != CreditBaseScore {
		t.Fatalf("user score=%d want %d", u.Score, CreditBaseScore)
	}
	if u.CreditLevel != CreditLevelExcellent {
		t.Fatalf("user level=%s want %s", u.CreditLevel, CreditLevelExcellent)
	}
}

func TestCredit_OnTimeGoodReturnRewards(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "按期归还", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	b, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(3)})
	if err != nil {
		t.Fatalf("borrow: %v", err)
	}
	before := creditScore(t, s, uid)
	out, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayPlus(2)})
	if err != nil {
		t.Fatalf("return: %v", err)
	}
	if out.Status != "returned" {
		t.Fatalf("status=%s want returned", out.Status)
	}
	after := creditScore(t, s, uid)
	if after != before+CreditRewardGood {
		t.Fatalf("score %d->%d want +%d", before, after, CreditRewardGood)
	}
	types := creditTxTypes(t, s, uid)
	if len(types) != 2 || types[1] != CreditTxReward {
		t.Fatalf("tx types=%v want [...,reward]", types)
	}
}

func TestCredit_OverdueReturnPenalty(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "逾期归还", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	// return 5 days late -> overdue_days=4
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayPlus(5)}); err != nil {
		t.Fatalf("return: %v", err)
	}
	before := CreditBaseScore
	want := before - 4*CreditPenaltyOverduePerDay
	if got := creditScore(t, s, uid); got != want {
		t.Fatalf("overdue score=%d want %d", got, want)
	}
	types := creditTxTypes(t, s, uid)
	if len(types) != 2 || types[1] != CreditTxPenaltyOverdue {
		t.Fatalf("tx types=%v want [...,penalty_overdue]", types)
	}
}

func TestCredit_OverduePenaltyCapped(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "长期逾期", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	// 30 days late -> penalty should be capped at CreditPenaltyOverdueCap
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayPlus(31)}); err != nil {
		t.Fatalf("return: %v", err)
	}
	want := CreditBaseScore - CreditPenaltyOverdueCap
	if got := creditScore(t, s, uid); got != want {
		t.Fatalf("capped overdue score=%d want %d", got, want)
	}
}

func TestCredit_DamagedReturnPenalty(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "损坏归还", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(3)})
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "damaged", Remark: "钻头断裂", ActualReturnDate: todayPlus(2)}); err != nil {
		t.Fatalf("return: %v", err)
	}
	want := CreditBaseScore - CreditPenaltyDamaged
	if got := creditScore(t, s, uid); got != want {
		t.Fatalf("damaged score=%d want %d", got, want)
	}
}

func TestCredit_LostReturnPenalty(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "丢失归还", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(3)})
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "lost", Remark: "工具丢失", ActualReturnDate: todayPlus(2)}); err != nil {
		t.Fatalf("return: %v", err)
	}
	want := CreditBaseScore - CreditPenaltyLost
	if got := creditScore(t, s, uid); got != want {
		t.Fatalf("lost score=%d want %d", got, want)
	}
}

func TestCredit_DamagedAndOverdueTwoTransactions(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "损坏加逾期", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "damaged", Remark: "外壳破裂", ActualReturnDate: todayPlus(3)}); err != nil {
		t.Fatalf("return: %v", err)
	}
	// 2 days overdue + damaged: two penalty txns (init + overdue + damaged).
	types := creditTxTypes(t, s, uid)
	wantTypes := []string{CreditTxInit, CreditTxPenaltyOverdue, CreditTxPenaltyDamaged}
	if len(types) != len(wantTypes) {
		t.Fatalf("tx types=%v want %v", types, wantTypes)
	}
	for i := range wantTypes {
		if types[i] != wantTypes[i] {
			t.Fatalf("tx[%d]=%s want %s (all=%v)", i, types[i], wantTypes[i], types)
		}
	}
	want := CreditBaseScore - 2*CreditPenaltyOverduePerDay - CreditPenaltyDamaged
	if got := creditScore(t, s, uid); got != want {
		t.Fatalf("damaged+overdue score=%d want %d", got, want)
	}
}

// ---------- access threshold ----------

func TestCredit_BorrowBlockedBelowThreshold(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "低信用用户", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	// drop the user just below the borrowing threshold.
	adjustDownTo(t, s, uid, CreditMinBorrow-1)

	_, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	ae, ok := err.(*AppError)
	if !ok {
		t.Fatalf("err type=%T want *AppError", err)
	}
	if ae.Code != CodeLowCredit {
		t.Fatalf("err code=%d want %d", ae.Code, CodeLowCredit)
	}
	// stock must be untouched.
	tl, _ := s.GetTool(ctx, tid)
	if tl.Available != 3 {
		t.Fatalf("available=%d want 3 (blocked borrow must not touch stock)", tl.Available)
	}
}

func TestCredit_BorrowAllowedAtThreshold(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "临界用户", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	adjustDownTo(t, s, uid, CreditMinBorrow)
	if _, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)}); err != nil {
		t.Fatalf("borrow at threshold: %v", err)
	}
}

// ---------- transactional consistency ----------

func TestCredit_ReturnAtomicWithCredit(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "事务用户", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(3)})
	before := creditScore(t, s, uid)
	txCountBefore := creditTxCount(t, s, uid)

	out, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayPlus(2)})
	if err != nil {
		t.Fatalf("return: %v", err)
	}
	// Both the order status and the credit change must be committed together.
	if out.Status != "returned" {
		t.Fatalf("status=%s want returned", out.Status)
	}
	if got := creditScore(t, s, uid); got != before+CreditRewardGood {
		t.Fatalf("score=%d want %d (atomic with return)", got, before+CreditRewardGood)
	}
	if creditTxCount(t, s, uid) != txCountBefore+1 {
		t.Fatalf("tx count not incremented atomically")
	}

	// A second (duplicate) return must NOT apply another credit change.
	_, err = s.Return(ctx, b.ID, ReturnInput{Condition: "good"})
	if err != ErrDuplicateReturn {
		t.Fatalf("duplicate return err=%v want ErrDuplicateReturn", err)
	}
	if got := creditScore(t, s, uid); got != before+CreditRewardGood {
		t.Fatalf("score changed after duplicate return: %d", got)
	}
	if creditTxCount(t, s, uid) != txCountBefore+1 {
		t.Fatalf("tx count changed after duplicate return")
	}
}

func TestCredit_ReturnWritesAuditLogWithCredit(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "审计用户", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	b, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayPlus(3)}); err != nil {
		t.Fatalf("return: %v", err)
	}
	detail := lastAuditDetail(t, s, "borrow", b.ID)
	if !strings.Contains(detail, "credit=") {
		t.Fatalf("audit detail %q missing credit change", detail)
	}
}

func TestCredit_ReturnRollsBackWhenAuditWriteFails(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "审计失败用户", true)
	tid := mustCreateTool(t, s, "电钻", cat, 1)
	b, err := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(1)})
	if err != nil {
		t.Fatalf("borrow: %v", err)
	}
	beforeScore := creditScore(t, s, uid)
	beforeTxCount := creditTxCount(t, s, uid)
	if _, err := s.db.Exec("DROP TABLE operation_logs"); err != nil {
		t.Fatalf("drop audit table: %v", err)
	}

	if _, err := s.Return(ctx, b.ID, ReturnInput{Condition: "good", ActualReturnDate: todayPlus(1)}); err == nil {
		t.Fatal("return succeeded despite audit write failure")
	}
	out, err := s.GetBorrow(ctx, b.ID)
	if err != nil {
		t.Fatalf("get borrow after rollback: %v", err)
	}
	if out.Status != "borrowed" {
		t.Fatalf("status=%s want borrowed after rollback", out.Status)
	}
	tool, err := s.GetTool(ctx, tid)
	if err != nil {
		t.Fatalf("get tool after rollback: %v", err)
	}
	if tool.Available != 0 {
		t.Fatalf("available=%d want 0 after rollback", tool.Available)
	}
	if got := creditScore(t, s, uid); got != beforeScore {
		t.Fatalf("score=%d want %d after rollback", got, beforeScore)
	}
	if got := creditTxCount(t, s, uid); got != beforeTxCount {
		t.Fatalf("credit tx count=%d want %d after rollback", got, beforeTxCount)
	}
}

func TestCredit_AdjustRollsBackWhenAuditWriteFails(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	uid := mustCreateUser(t, s, "人工调整审计失败", true)
	beforeScore := creditScore(t, s, uid)
	beforeTxCount := creditTxCount(t, s, uid)
	if _, err := s.db.Exec("DROP TABLE operation_logs"); err != nil {
		t.Fatalf("drop audit table: %v", err)
	}

	if _, err := s.AdjustCredit(ctx, AdjustInput{UserID: uid, Delta: -10, Reason: "测试"}); err == nil {
		t.Fatal("adjust succeeded despite audit write failure")
	}
	if got := creditScore(t, s, uid); got != beforeScore {
		t.Fatalf("score=%d want %d after rollback", got, beforeScore)
	}
	if got := creditTxCount(t, s, uid); got != beforeTxCount {
		t.Fatalf("credit tx count=%d want %d after rollback", got, beforeTxCount)
	}
}

// ---------- manual adjustment & ranking ----------

func TestCredit_ManualAdjustment(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	uid := mustCreateUser(t, s, "调整用户", true)

	a, err := s.AdjustCredit(ctx, AdjustInput{UserID: uid, Delta: -20, Reason: "违规操作"})
	if err != nil {
		t.Fatalf("adjust: %v", err)
	}
	if a.Score != CreditBaseScore-20 {
		t.Fatalf("score=%d want %d", a.Score, CreditBaseScore-20)
	}
	types := creditTxTypes(t, s, uid)
	if len(types) != 2 || types[1] != CreditTxAdjust {
		t.Fatalf("tx types=%v want [...,adjust]", types)
	}
}

func TestCredit_ManualAdjustValidation(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	uid := mustCreateUser(t, s, "校验用户", true)

	cases := []struct {
		name string
		in   AdjustInput
	}{
		{"zero delta", AdjustInput{UserID: uid, Delta: 0, Reason: "x"}},
		{"empty reason", AdjustInput{UserID: uid, Delta: 5, Reason: ""}},
		{"missing user", AdjustInput{UserID: 0, Delta: 5, Reason: "x"}},
	}
	for _, c := range cases {
		_, err := s.AdjustCredit(ctx, c.in)
		ae, ok := err.(*AppError)
		if !ok || ae.Code != CodeInvalidParam {
			t.Fatalf("%s: err=%v want code %d", c.name, err, CodeInvalidParam)
		}
	}
	// nonexistent user.
	if _, err := s.AdjustCredit(ctx, AdjustInput{UserID: 9999, Delta: 5, Reason: "x"}); err != ErrNotFound {
		t.Fatalf("nonexistent user err=%v want ErrNotFound", err)
	}
}

func TestCredit_RankingByScore(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	u1 := mustCreateUser(t, s, "高分", true) // starts at 100
	u2 := mustCreateUser(t, s, "中分", true)
	u3 := mustCreateUser(t, s, "低分", true)

	adjustDownTo(t, s, u2, 80)
	adjustDownTo(t, s, u3, 50)

	items, err := s.CreditRanking(ctx, 10)
	if err != nil {
		t.Fatalf("ranking: %v", err)
	}
	if len(items) < 3 {
		t.Fatalf("ranking items=%d want >=3", len(items))
	}
	// ordering by score desc: u1(100) > u2(80) > u3(50).
	if items[0].UserID != u1 || items[1].UserID != u2 || items[2].UserID != u3 {
		t.Fatalf("ranking order=%d,%d,%d want %d,%d,%d",
			items[0].UserID, items[1].UserID, items[2].UserID, u1, u2, u3)
	}
	if items[2].Level != CreditLevelLow {
		t.Fatalf("u3 level=%s want low", items[2].Level)
	}
}

// ---------- intentional defects ----------

// TestCreditTransactions_TypeFilterNotAppliedToTotal demonstrates DEFECT (a):
// the `type` filter narrows the returned rows but the pagination total still
// counts ALL of the user's transactions, so page.total != len(filtered items).
func TestCreditTransactions_TypeFilterNotAppliedToTotal(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "流水用户", true)
	tid := mustCreateTool(t, s, "电钻", cat, 3)

	// produce transactions of several types:
	// init, then a good on-time return (reward), then a damaged return (penalty).
	b1, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(3)})
	_, _ = s.Return(ctx, b1.ID, ReturnInput{Condition: "good", ActualReturnDate: todayPlus(2)})
	b2, _ := s.Borrow(ctx, BorrowInput{UserID: uid, ToolID: tid, ExpectedReturnDate: todayPlus(3)})
	_, _ = s.Return(ctx, b2.ID, ReturnInput{Condition: "damaged", Remark: "损坏", ActualReturnDate: todayPlus(2)})

	// total transactions for the user: init + reward + penalty_damaged = 3.
	allTotal := creditTxCount(t, s, uid)

	// filter by type=reward: only 1 item matches.
	res, err := s.ListCreditTransactions(ctx, CreditQuery{UserID: uid, Type: CreditTxReward, Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("list tx: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("filtered items=%d want 1", len(res.Items))
	}
	if res.Items[0].Type != CreditTxReward {
		t.Fatalf("filtered item type=%s want reward", res.Items[0].Type)
	}
	// DEFECT (a): the total is NOT narrowed by the type filter; it still
	// reports the full count instead of the filtered count (1).
	if res.Page.Total != allTotal {
		t.Fatalf("DEFECT (a) not present: total=%d want %d (unfiltered count)", res.Page.Total, allTotal)
	}
	if res.Page.Total == 1 {
		t.Fatalf("DEFECT (a) not present: total was correctly narrowed to 1")
	}
}

// TestCreditRanking_TiedScoresUnstable demonstrates DEFECT (b): the ranking
// orders only by score DESC with no tiebreaker, so users sharing a score come
// back in an undefined (rowid/insertion) order rather than a stable secondary
// order such as by name. The test pins the current buggy behaviour: tied users
// are returned in insertion order, NOT in name order.
func TestCreditRanking_TiedScoresUnstable(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()

	// Three users with names deliberately out of alphabetical order, all tied
	// at the same score (the base score).
	uC := mustCreateUser(t, s, "C-名", true)
	uA := mustCreateUser(t, s, "A-名", true)
	uB := mustCreateUser(t, s, "B-名", true)

	// add a distinct high scorer so there is a real ranking above the tie.
	uTop := mustCreateUser(t, s, "Top-名", true)
	adjustDownTo(t, s, uTop, 200) // well above base via two +50 adjustments? adjustDownTo handles it

	items, err := s.CreditRanking(ctx, 10)
	if err != nil {
		t.Fatalf("ranking: %v", err)
	}
	// the high scorer must be first.
	if items[0].UserID != uTop {
		t.Fatalf("top of ranking=%d want %d", items[0].UserID, uTop)
	}

	// Collect the three tied users in result order.
	var order []int64
	for _, it := range items[1:] {
		if it.Score == CreditBaseScore {
			order = append(order, it.UserID)
		}
	}
	if len(order) != 3 {
		t.Fatalf("tied users=%d want 3", len(order))
	}
	// DEFECT (b): there is no stable tiebreaker. The current behaviour returns
	// tied users in insertion (rowid) order [uC, uA, uB], NOT alphabetical
	// [uA, uB, uC]. If a stable secondary sort (e.g. by name) were added, this
	// assertion would fail and the test would need updating.
	wantInsertion := []int64{uC, uA, uB}
	for i := range wantInsertion {
		if order[i] != wantInsertion[i] {
			t.Fatalf("DEFECT (b) not present: tied order=%v want insertion order %v (stable sort would differ)",
				order, wantInsertion)
		}
	}
	// Explicitly assert the result is NOT name-ordered, to document the defect.
	nameOrdered := order[0] == uA && order[1] == uB && order[2] == uC
	if nameOrdered {
		t.Fatalf("DEFECT (b) not present: tied users came back name-ordered (a stable tiebreaker exists)")
	}
}

// TestAdjustCredit_AuditOmitsReason demonstrates DEFECT (c): the audit log
// entry for a manual credit adjustment records the delta but does NOT record
// the adjustment reason supplied by the caller.
func TestAdjustCredit_AuditOmitsReason(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	uid := mustCreateUser(t, s, "审计调整用户", true)

	reason := "客服补偿-特殊工单"
	if _, err := s.AdjustCredit(ctx, AdjustInput{UserID: uid, Delta: 10, Reason: reason}); err != nil {
		t.Fatalf("adjust: %v", err)
	}
	detail := lastAuditDetail(t, s, "credit", uid)
	// The delta should be recorded...
	if !strings.Contains(detail, "delta=+10") {
		t.Fatalf("audit detail %q missing delta", detail)
	}
	// DEFECT (c): the reason must NOT be present in the audit detail.
	if strings.Contains(detail, reason) {
		t.Fatalf("DEFECT (c) not present: audit detail %q unexpectedly contains the reason", detail)
	}
}
