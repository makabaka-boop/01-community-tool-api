package internal

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Handlers translate HTTP requests to service calls and write unified responses.

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, Envelope{Code: CodeOK, Message: "success", Data: map[string]any{
		"status": "ok", "service": "community-tool-api", "port": 8101,
	}})
}

func parsePage(values url.Values) (int, int, error) {
	page, err := parseInt(values.Get("page"), 1, 1, 0)
	if err != nil {
		return 0, 0, err
	}
	pageSize, err := parseInt(values.Get("page_size"), 10, 1, 100)
	if err != nil {
		return 0, 0, err
	}
	return page, pageSize, nil
}

func parseInt(s string, def, min, max int) (int, error) {
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < min || (max > 0 && n > max) {
		return 0, ErrInvalidParam
	}
	return n, nil
}

func parseOptionalID(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, ErrInvalidParam
	}
	return id, nil
}

func pathID(r *http.Request) (int64, error) {
	v := r.PathValue("id")
	if v == "" {
		return 0, ErrInvalidParam
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, ErrInvalidParam
	}
	if id <= 0 {
		return 0, ErrInvalidParam
	}
	return id, nil
}

func parseBoolPtr(s string) (*bool, error) {
	if s == "" {
		return nil, nil
	}
	var b bool
	switch {
	case s == "1" || strings.EqualFold(s, "true"):
		b = true
	case s == "0" || strings.EqualFold(s, "false"):
		b = false
	default:
		return nil, ErrInvalidParam
	}
	return &b, nil
}

// ---------- Categories ----------

func (h *Handler) ListCategories(w http.ResponseWriter, r *http.Request) {
	cats, err := h.svc.ListCategories(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, cats)
}

func (h *Handler) GetCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	c, err := h.svc.GetCategory(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, c)
}

func (h *Handler) CreateCategory(w http.ResponseWriter, r *http.Request) {
	var in CategoryInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	c, err := h.svc.CreateCategory(r.Context(), in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteCreated(w, c)
}

func (h *Handler) UpdateCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var in CategoryInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	c, err := h.svc.UpdateCategory(r.Context(), id, in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, c)
}

func (h *Handler) DeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	if err := h.svc.DeleteCategory(r.Context(), id); err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, map[string]any{"deleted": id})
}

// ---------- Users ----------

func (h *Handler) ListUsers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if status != "" && status != "enabled" && status != "disabled" {
		WriteError(w, ErrInvalidParam)
		return
	}
	userID, err := parseOptionalID(q.Get("user_id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	page, pageSize, err := parsePage(q)
	if err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.ListUsers(r.Context(), BorrowQuery{
		Status:   status,
		UserID:   userID,
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

func (h *Handler) GetUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	u, err := h.svc.GetUser(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, u)
}

func (h *Handler) CreateUser(w http.ResponseWriter, r *http.Request) {
	var in UserInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	u, err := h.svc.CreateUser(r.Context(), in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteCreated(w, u)
}

func (h *Handler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var in UserInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	u, err := h.svc.UpdateUser(r.Context(), id, in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, u)
}

func (h *Handler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	if err := h.svc.DeleteUser(r.Context(), id); err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, map[string]any{"deleted": id})
}

// ---------- Tools ----------

func (h *Handler) ListTools(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	catID, err := parseOptionalID(q.Get("category_id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	available, err := parseBoolPtr(q.Get("available"))
	if err != nil {
		WriteError(w, err)
		return
	}
	page, pageSize, err := parsePage(q)
	if err != nil {
		WriteError(w, err)
		return
	}
	if sortBy := q.Get("sort_by"); sortBy != "" && sortBy != "name" && sortBy != "total" && sortBy != "available" && sortBy != "created_at" {
		WriteError(w, ErrInvalidParam)
		return
	}
	if order := q.Get("order"); order != "" && !strings.EqualFold(order, "asc") && !strings.EqualFold(order, "desc") {
		WriteError(w, ErrInvalidParam)
		return
	}
	res, err := h.svc.ListTools(r.Context(), ToolQuery{
		Name:       q.Get("name"),
		CategoryID: catID,
		Available:  available,
		Page:       page,
		PageSize:   pageSize,
		SortBy:     q.Get("sort_by"),
		Order:      q.Get("order"),
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

func (h *Handler) GetTool(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	t, err := h.svc.GetTool(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, t)
}

func (h *Handler) CreateTool(w http.ResponseWriter, r *http.Request) {
	var in ToolInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	t, err := h.svc.CreateTool(r.Context(), in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteCreated(w, t)
}

func (h *Handler) UpdateTool(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var in ToolInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	t, err := h.svc.UpdateTool(r.Context(), id, in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, t)
}

func (h *Handler) DeleteTool(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	if err := h.svc.DeleteTool(r.Context(), id); err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, map[string]any{"deleted": id})
}

// ---------- Borrow / Return ----------

func (h *Handler) ListBorrows(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	uid, err := parseOptionalID(q.Get("user_id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	tid, err := parseOptionalID(q.Get("tool_id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	page, pageSize, err := parsePage(q)
	if err != nil {
		WriteError(w, err)
		return
	}
	status := q.Get("status")
	if status != "" && status != "borrowed" && status != "returned" {
		WriteError(w, ErrInvalidParam)
		return
	}
	res, err := h.svc.ListBorrows(r.Context(), BorrowQuery{
		Status: status, UserID: uid, ToolID: tid,
		Page: page, PageSize: pageSize,
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

func (h *Handler) GetBorrow(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	b, err := h.svc.GetBorrow(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, b)
}

func (h *Handler) Borrow(w http.ResponseWriter, r *http.Request) {
	var in BorrowInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	b, err := h.svc.Borrow(r.Context(), in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteCreated(w, b)
}

func (h *Handler) Return(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var in ReturnInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	b, err := h.svc.Return(r.Context(), id, in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, b)
}

// ---------- Reservations ----------

// ReservationsCollection routes POST -> create and GET -> list. Any other
// method is rejected with the unified method-not-allowed envelope.
func (h *Handler) ReservationsCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.CreateReservation(w, r)
	case http.MethodGet:
		h.ListReservations(w, r)
	default:
		WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
	}
}

// readJSONOptional decodes a JSON body into v when a non-empty body is present.
// An absent or empty body leaves v at its zero value, so endpoints with an
// optional body (e.g. pickup confirmation) need not require one.
func readJSONOptional(r *http.Request, v any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return ErrInvalidParam
	}
	return nil
}

func (h *Handler) ListReservations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	uid, err := parseOptionalID(q.Get("user_id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	tid, err := parseOptionalID(q.Get("tool_id"))
	if err != nil {
		WriteError(w, err)
		return
	}
	page, pageSize, err := parsePage(q)
	if err != nil {
		WriteError(w, err)
		return
	}
	status := q.Get("status")
	if status != "" && status != "pending" && status != "cancelled" && status != "fulfilled" {
		WriteError(w, ErrInvalidParam)
		return
	}
	res, err := h.svc.ListReservations(r.Context(), ReservationQuery{
		Status: status, UserID: uid, ToolID: tid,
		Page: page, PageSize: pageSize,
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

func (h *Handler) CreateReservation(w http.ResponseWriter, r *http.Request) {
	var in ReservationInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.CreateReservation(r.Context(), in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteCreated(w, res)
}

func (h *Handler) GetReservation(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.GetReservation(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

func (h *Handler) CancelReservation(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.CancelReservation(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

func (h *Handler) Pickup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var in PickupInput
	if err := readJSONOptional(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.Pickup(r.Context(), id, in)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

// ---------- Stats ----------

func (h *Handler) StatsTodayDue(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.StatsTodayDue(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, map[string]any{"date": todayDate(), "items": items})
}

func (h *Handler) StatsOverdue(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.StatsOverdue(r.Context())
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, map[string]any{"date": todayDate(), "items": items})
}

func (h *Handler) StatsPopularTools(w http.ResponseWriter, r *http.Request) {
	limit, err := parseInt(r.URL.Query().Get("limit"), 10, 1, 100)
	if err != nil {
		WriteError(w, err)
		return
	}
	items, err := h.svc.StatsPopularTools(r.Context(), limit)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, items)
}

// ---------- Logs ----------

func (h *Handler) ListLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, err := parseInt(q.Get("page"), 1, 1, 0)
	if err != nil {
		WriteError(w, err)
		return
	}
	pageSize, err := parseInt(q.Get("page_size"), 20, 1, 100)
	if err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.ListLogs(r.Context(), page, pageSize)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

// methodGuard ensures only the given method is accepted, else 405.
func methodGuard(method string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
			return
		}
		next(w, r)
	}
}
