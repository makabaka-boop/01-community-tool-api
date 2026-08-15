package internal

import (
	"net/http"
)

// NewRouter wires all routes under /api/v1 plus a health check.
func NewRouter(h *Handler) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", h.Health)

	const api = "/api/v1"

	// Categories
	mux.HandleFunc("GET "+api+"/categories", h.ListCategories)
	mux.HandleFunc("POST "+api+"/categories", h.CreateCategory)
	mux.HandleFunc("GET "+api+"/categories/{id}", h.GetCategory)
	mux.HandleFunc("PUT "+api+"/categories/{id}", h.UpdateCategory)
	mux.HandleFunc("DELETE "+api+"/categories/{id}", h.DeleteCategory)

	// Users
	mux.HandleFunc("GET "+api+"/users", h.ListUsers)
	mux.HandleFunc("POST "+api+"/users", h.CreateUser)
	mux.HandleFunc("GET "+api+"/users/{id}", h.GetUser)
	mux.HandleFunc("PUT "+api+"/users/{id}", h.UpdateUser)
	mux.HandleFunc("DELETE "+api+"/users/{id}", h.DeleteUser)

	// Tools
	mux.HandleFunc("GET "+api+"/tools", h.ListTools)
	mux.HandleFunc("POST "+api+"/tools", h.CreateTool)
	mux.HandleFunc("GET "+api+"/tools/{id}", h.GetTool)
	mux.HandleFunc("PUT "+api+"/tools/{id}", h.UpdateTool)
	mux.HandleFunc("DELETE "+api+"/tools/{id}", h.DeleteTool)

	// Borrow / Return
	mux.HandleFunc("GET "+api+"/borrows", h.ListBorrows)
	mux.HandleFunc("POST "+api+"/borrows", h.Borrow)
	mux.HandleFunc("GET "+api+"/borrows/{id}", h.GetBorrow)
	mux.HandleFunc("POST "+api+"/borrows/{id}/return", h.Return)

	// Reservations (registered without a method prefix so that disallowed
	// methods are answered with the unified 1009 envelope rather than the
	// stdlib's plain 405 body).
	mux.HandleFunc(api+"/reservations", h.ReservationsCollection)
	mux.HandleFunc(api+"/reservations/{id}", methodGuard(http.MethodGet, h.GetReservation))
	mux.HandleFunc(api+"/reservations/{id}/cancel", methodGuard(http.MethodPost, h.CancelReservation))
	mux.HandleFunc(api+"/reservations/{id}/pickup", methodGuard(http.MethodPost, h.Pickup))

	// Stats
	mux.HandleFunc("GET "+api+"/stats/today-due", h.StatsTodayDue)
	mux.HandleFunc("GET "+api+"/stats/overdue", h.StatsOverdue)
	mux.HandleFunc("GET "+api+"/stats/popular-tools", h.StatsPopularTools)

	// Operation logs (audit)
	mux.HandleFunc("GET "+api+"/logs", h.ListLogs)

	return mux
}
