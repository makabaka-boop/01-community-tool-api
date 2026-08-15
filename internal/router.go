package internal

import (
	"net/http"
)

// NewRouter wires all routes under /api/v1 plus a health check.
func NewRouter(h *Handler) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/health", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.Health}))

	const api = "/api/v1"

	// Categories
	mux.HandleFunc(api+"/categories", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.ListCategories, http.MethodPost: h.CreateCategory}))
	mux.HandleFunc(api+"/categories/{id}", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.GetCategory, http.MethodPut: h.UpdateCategory, http.MethodDelete: h.DeleteCategory}))

	// Users
	mux.HandleFunc(api+"/users", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.ListUsers, http.MethodPost: h.CreateUser}))
	mux.HandleFunc(api+"/users/{id}", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.GetUser, http.MethodPut: h.UpdateUser, http.MethodDelete: h.DeleteUser}))

	// Tools
	mux.HandleFunc(api+"/tools", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.ListTools, http.MethodPost: h.CreateTool}))
	mux.HandleFunc(api+"/tools/{id}", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.GetTool, http.MethodPut: h.UpdateTool, http.MethodDelete: h.DeleteTool}))

	// Borrow / Return
	mux.HandleFunc(api+"/borrows", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.ListBorrows, http.MethodPost: h.Borrow}))
	mux.HandleFunc(api+"/borrows/{id}", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.GetBorrow}))
	mux.HandleFunc(api+"/borrows/{id}/return", dispatch(map[string]http.HandlerFunc{http.MethodPost: h.Return}))

	// Reservations (registered without a method prefix so that disallowed
	// methods are answered with the unified 1009 envelope rather than the
	// stdlib's plain 405 body).
	mux.HandleFunc(api+"/reservations", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.ListReservations, http.MethodPost: h.CreateReservation}))
	mux.HandleFunc(api+"/reservations/{id}", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.GetReservation}))
	mux.HandleFunc(api+"/reservations/{id}/cancel", dispatch(map[string]http.HandlerFunc{http.MethodPost: h.CancelReservation}))
	mux.HandleFunc(api+"/reservations/{id}/pickup", dispatch(map[string]http.HandlerFunc{http.MethodPost: h.Pickup}))

	// Stats
	mux.HandleFunc(api+"/stats/today-due", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.StatsTodayDue}))
	mux.HandleFunc(api+"/stats/overdue", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.StatsOverdue}))
	mux.HandleFunc(api+"/stats/popular-tools", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.StatsPopularTools}))

	// Operation logs (audit)
	mux.HandleFunc(api+"/logs", dispatch(map[string]http.HandlerFunc{http.MethodGet: h.ListLogs}))

	return mux
}

func dispatch(handlers map[string]http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if handler, ok := handlers[r.Method]; ok {
			handler(w, r)
			return
		}
		WriteJSON(w, http.StatusMethodNotAllowed, Envelope{Code: CodeMethodNotAllowed, Message: "方法不允许"})
	}
}
