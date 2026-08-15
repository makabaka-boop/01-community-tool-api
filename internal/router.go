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

	// Damaged tool repairs
	mux.HandleFunc("GET "+api+"/repairs", h.ListRepairs)
	mux.HandleFunc("GET "+api+"/repairs/{id}", h.GetRepair)
	mux.HandleFunc("PATCH "+api+"/repairs/{id}/status", h.UpdateRepairStatus)
	mux.HandleFunc("PUT "+api+"/repairs/{id}/status", h.UpdateRepairStatus)
	mux.HandleFunc("POST "+api+"/repairs/{id}/status", h.UpdateRepairStatus)
	mux.HandleFunc("POST "+api+"/repairs/{id}/transition", h.UpdateRepairStatus)
	mux.HandleFunc("POST "+api+"/repairs/{id}/process", h.UpdateRepairStatus)
	mux.HandleFunc("GET "+api+"/repairs/{id}/records", h.ListRepairRecords)
	mux.HandleFunc("GET "+api+"/repairs/{id}/history", h.ListRepairRecords)

	// Stats
	mux.HandleFunc("GET "+api+"/stats/today-due", h.StatsTodayDue)
	mux.HandleFunc("GET "+api+"/stats/overdue", h.StatsOverdue)
	mux.HandleFunc("GET "+api+"/stats/popular-tools", h.StatsPopularTools)
	mux.HandleFunc("GET "+api+"/stats/repairs", h.StatsRepairs)
	mux.HandleFunc("GET "+api+"/stats/repair", h.StatsRepairs)

	// Operation logs (audit)
	mux.HandleFunc("GET "+api+"/logs", h.ListLogs)

	return mux
}
