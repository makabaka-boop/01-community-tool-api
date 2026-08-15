package internal

import (
	"net/http"
	"strconv"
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

func queryInt(r *http.Request, key string, def int) (int, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, ErrInvalidParam
	}
	return n, nil
}

func queryInt64(r *http.Request, key string) (int64, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, ErrInvalidParam
	}
	return n, nil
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
	b, err := strconv.ParseBool(s)
	if err != nil {
		return nil, ErrInvalidParam
	}
	return &b, nil
}

func queryStatus(value string, allowed ...string) (string, error) {
	if value == "" {
		return "", nil
	}
	for _, a := range allowed {
		if value == a {
			return value, nil
		}
	}
	return "", ErrInvalidParam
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
	status, err := queryStatus(q.Get("status"), "enabled", "disabled")
	if err != nil {
		WriteError(w, err)
		return
	}
	uid, err := queryInt64(r, "user_id")
	if err != nil {
		WriteError(w, err)
		return
	}
	page, err := queryInt(r, "page", 1)
	if err != nil {
		WriteError(w, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 10)
	if err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.ListUsers(r.Context(), BorrowQuery{
		Status:   status,
		UserID:   uid,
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
	catID, err := queryInt64(r, "category_id")
	if err != nil {
		WriteError(w, err)
		return
	}
	available, err := parseBoolPtr(q.Get("available"))
	if err != nil {
		WriteError(w, err)
		return
	}
	page, err := queryInt(r, "page", 1)
	if err != nil {
		WriteError(w, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 10)
	if err != nil {
		WriteError(w, err)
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
	uid, err := queryInt64(r, "user_id")
	if err != nil {
		WriteError(w, err)
		return
	}
	tid, err := queryInt64(r, "tool_id")
	if err != nil {
		WriteError(w, err)
		return
	}
	status, err := queryStatus(q.Get("status"), "borrowed", "returned")
	if err != nil {
		WriteError(w, err)
		return
	}
	page, err := queryInt(r, "page", 1)
	if err != nil {
		WriteError(w, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 10)
	if err != nil {
		WriteError(w, err)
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

// ---------- Repairs ----------

func (h *Handler) ListRepairs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	toolID, err := queryInt64(r, "tool_id")
	if err != nil {
		WriteError(w, err)
		return
	}
	borrowID, err := queryInt64(r, "borrow_order_id")
	if err != nil {
		WriteError(w, err)
		return
	}
	status, err := queryStatus(q.Get("status"), RepairPending, Repairing, RepairRepaired, RepairScrapped, RepairCancelled)
	if err != nil {
		WriteError(w, err)
		return
	}
	page, err := queryInt(r, "page", 1)
	if err != nil {
		WriteError(w, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 10)
	if err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.ListRepairs(r.Context(), RepairQuery{
		Status: status, ToolID: toolID, BorrowOrderID: borrowID,
		StartDate: q.Get("start_date"), EndDate: q.Get("end_date"),
		Page: page, PageSize: pageSize,
	})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

func (h *Handler) GetRepair(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.GetRepair(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

type repairStatusInput struct {
	Status string `json:"status"`
	Remark string `json:"remark"`
}

func (h *Handler) UpdateRepairStatus(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var in repairStatusInput
	if err := ReadJSON(r, &in); err != nil {
		WriteError(w, err)
		return
	}
	res, err := h.svc.UpdateRepairStatus(r.Context(), id, in.Status, in.Remark)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, res)
}

func (h *Handler) ListRepairRecords(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	items, err := h.svc.ListRepairRecords(r.Context(), id)
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, items)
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
	limit, err := queryInt(r, "limit", 10)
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

func (h *Handler) StatsRepairs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	stats, err := h.svc.RepairStatistics(r.Context(), RepairQuery{StartDate: q.Get("start_date"), EndDate: q.Get("end_date")})
	if err != nil {
		WriteError(w, err)
		return
	}
	WriteOK(w, stats)
}

// ---------- Logs ----------

func (h *Handler) ListLogs(w http.ResponseWriter, r *http.Request) {
	page, err := queryInt(r, "page", 1)
	if err != nil {
		WriteError(w, err)
		return
	}
	pageSize, err := queryInt(r, "page_size", 20)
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
