package internal

import (
	"net/http"
)

// NewRouter wires all routes under /api/v1 plus a health check.
func NewRouter(h *Handler) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/health", methodGuard(http.MethodGet, h.Health))

	const api = "/api/v1"

	// Categories
	mux.HandleFunc(api+"/categories", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			h.ListCategories(w, r)
		case http.MethodPost:
			h.CreateCategory(w, r)
		default:
			WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
		}
	})
	mux.HandleFunc(api+"/categories/{id}", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			h.GetCategory(w, r)
		case http.MethodPut:
			h.UpdateCategory(w, r)
		case http.MethodDelete:
			h.DeleteCategory(w, r)
		default:
			WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
		}
	})

	// Users
	mux.HandleFunc(api+"/users", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			h.ListUsers(w, r)
		case http.MethodPost:
			h.CreateUser(w, r)
		default:
			WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
		}
	})
	mux.HandleFunc(api+"/users/{id}", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			h.GetUser(w, r)
		case http.MethodPut:
			h.UpdateUser(w, r)
		case http.MethodDelete:
			h.DeleteUser(w, r)
		default:
			WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
		}
	})

	// Tools
	mux.HandleFunc(api+"/tools", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			h.ListTools(w, r)
		case http.MethodPost:
			h.CreateTool(w, r)
		default:
			WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
		}
	})
	mux.HandleFunc(api+"/tools/{id}", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			h.GetTool(w, r)
		case http.MethodPut:
			h.UpdateTool(w, r)
		case http.MethodDelete:
			h.DeleteTool(w, r)
		default:
			WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
		}
	})

	// Borrow / Return
	mux.HandleFunc(api+"/borrows", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			h.ListBorrows(w, r)
		case http.MethodPost:
			h.Borrow(w, r)
		default:
			WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
		}
	})
	mux.HandleFunc(api+"/borrows/{id}", methodGuard(http.MethodGet, h.GetBorrow))
	mux.HandleFunc(api+"/borrows/{id}/return", methodGuard(http.MethodPost, h.Return))

	// Damaged tool repairs
	mux.HandleFunc(api+"/repairs", methodGuard(http.MethodGet, h.ListRepairs))
	mux.HandleFunc(api+"/repairs/{id}", methodGuard(http.MethodGet, h.GetRepair))
	mux.HandleFunc(api+"/repairs/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPatch, http.MethodPut, http.MethodPost:
			h.UpdateRepairStatus(w, r)
		default:
			WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
		}
	})
	mux.HandleFunc(api+"/repairs/{id}/transition", methodGuard(http.MethodPost, h.UpdateRepairStatus))
	mux.HandleFunc(api+"/repairs/{id}/process", methodGuard(http.MethodPost, h.UpdateRepairStatus))
	mux.HandleFunc(api+"/repairs/{id}/records", methodGuard(http.MethodGet, h.ListRepairRecords))
	mux.HandleFunc(api+"/repairs/{id}/history", methodGuard(http.MethodGet, h.ListRepairRecords))

	// Stats
	mux.HandleFunc(api+"/stats/today-due", methodGuard(http.MethodGet, h.StatsTodayDue))
	mux.HandleFunc(api+"/stats/overdue", methodGuard(http.MethodGet, h.StatsOverdue))
	mux.HandleFunc(api+"/stats/popular-tools", methodGuard(http.MethodGet, h.StatsPopularTools))
	mux.HandleFunc(api+"/stats/repairs", methodGuard(http.MethodGet, h.StatsRepairs))
	mux.HandleFunc(api+"/stats/repair", methodGuard(http.MethodGet, h.StatsRepairs))

	// Operation logs (audit)
	mux.HandleFunc(api+"/logs", methodGuard(http.MethodGet, h.ListLogs))

	return mux
}
