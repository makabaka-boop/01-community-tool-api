package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
)

// newTestHandler wires a fresh in-memory service behind the real router.
func newTestHandler(t *testing.T) (http.Handler, *Service) {
	t.Helper()
	db, err := OpenDB(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	svc := NewService(db, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	h := NewHandler(svc)
	return NewRouter(h), svc
}

func do(t *testing.T, mux http.Handler, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == nil {
		r = httptest.NewRequest(method, target, nil)
	} else {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		r = httptest.NewRequest(method, target, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestHTTP_ReservationHappyPath(t *testing.T) {
	ctx := context.Background()
	mux, s := newTestHandler(t)
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "HTTP甲", true)
	tid := mustCreateTool(t, s, "电钻", cat, 5)

	// POST /reservations -> 201, stock decremented.
	w := do(t, mux, "POST", "/api/v1/reservations", ReservationInput{
		UserID: uid, ToolID: tid, Quantity: 2,
		ExpectedPickupDate: todayPlus(1), ExpectedReturnDate: todayPlus(5),
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var created Envelope
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Code != 0 {
		t.Fatalf("create code=%d", created.Code)
	}
	tl, _ := s.GetTool(ctx, tid)
	if tl.Available != 3 {
		t.Fatalf("available=%d want 3", tl.Available)
	}

	// GET /reservations -> 200, list item has category_name.
	w = do(t, mux, "GET", "/api/v1/reservations?status=pending", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d", w.Code)
	}
	var list PagedResult[Reservation]
	_ = json.Unmarshal(extractData(t, w.Body.Bytes()), &list)
	if len(list.Items) != 1 || list.Items[0].CategoryName == "" {
		t.Fatalf("list item missing category_name: %+v", list.Items)
	}

	// POST /reservations/{id}/pickup with empty body -> 200, no second decrement.
	rid := list.Items[0].ID
	w = do(t, mux, "POST", "/api/v1/reservations/"+itoa(rid)+"/pickup", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("pickup status=%d body=%s", w.Code, w.Body.String())
	}
	tl, _ = s.GetTool(ctx, tid)
	if tl.Available != 3 {
		t.Fatalf("after pickup available=%d want 3", tl.Available)
	}

	// GET /reservations/{id} -> 200 and returns the reservation core fields.
	w = do(t, mux, "GET", "/api/v1/reservations/"+itoa(rid), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("detail status=%d", w.Code)
	}
	var det Reservation
	_ = json.Unmarshal(extractData(t, w.Body.Bytes()), &det)
	if det.ID != rid || det.Status != "fulfilled" || det.BorrowOrderID == 0 {
		t.Fatalf("detail mismatch: %+v", det)
	}

	// POST /reservations/{id}/cancel on a fulfilled reservation -> 1010.
	w = do(t, mux, "POST", "/api/v1/reservations/"+itoa(rid)+"/cancel", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("cancel fulfilled status=%d", w.Code)
	}
}

func TestHTTP_ReservationMethodNotAllowed(t *testing.T) {
	mux, s := newTestHandler(t)
	cat := mustCreateCategory(t, s, "电动工具")
	uid := mustCreateUser(t, s, "HTTP乙", true)
	tid := mustCreateTool(t, s, "电钻", cat, 5)
	w := do(t, mux, "POST", "/api/v1/reservations", ReservationInput{
		UserID: uid, ToolID: tid, Quantity: 1,
		ExpectedPickupDate: todayPlus(1), ExpectedReturnDate: todayPlus(5),
	})
	var env Envelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	raw := env.Data.(map[string]any)
	rid := int64(raw["id"].(float64))

	cases := []struct{ method, path string }{
		{"PUT", "/api/v1/reservations"},
		{"DELETE", "/api/v1/reservations"},
		{"PUT", "/api/v1/reservations/" + itoa(rid)},
		{"GET", "/api/v1/reservations/" + itoa(rid) + "/cancel"},
		{"GET", "/api/v1/reservations/" + itoa(rid) + "/pickup"},
	}
	for _, c := range cases {
		w := do(t, mux, c.method, c.path, nil)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: status=%d want 405", c.method, c.path, w.Code)
		}
		var env Envelope
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		if env.Code != CodeMethodNotAllowed {
			t.Errorf("%s %s: code=%d want %d", c.method, c.path, env.Code, CodeMethodNotAllowed)
		}
	}
}

func extractData(t *testing.T, b []byte) []byte {
	t.Helper()
	var env Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v body=%s", err, b)
	}
	out, err := json.Marshal(env.Data)
	if err != nil {
		t.Fatalf("marshal data: %v", err)
	}
	return out
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
