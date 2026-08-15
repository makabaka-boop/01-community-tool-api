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

	// Stats
	mux.HandleFunc(api+"/stats/today-due", methodGuard(http.MethodGet, h.StatsTodayDue))
	mux.HandleFunc(api+"/stats/overdue", methodGuard(http.MethodGet, h.StatsOverdue))
	mux.HandleFunc(api+"/stats/popular-tools", methodGuard(http.MethodGet, h.StatsPopularTools))

	// Credit (iteration 3)
	mux.HandleFunc(api+"/users/{id}/credit", methodGuard(http.MethodGet, h.GetUserCredit))
	mux.HandleFunc(api+"/credit/transactions", methodGuard(http.MethodGet, h.ListCreditTransactions))
	mux.HandleFunc(api+"/credit/adjust", methodGuard(http.MethodPost, h.AdjustCredit))
	mux.HandleFunc(api+"/credit/ranking", methodGuard(http.MethodGet, h.CreditRanking))

	// Operation logs (audit)
	mux.HandleFunc(api+"/logs", methodGuard(http.MethodGet, h.ListLogs))

	return mux
}
