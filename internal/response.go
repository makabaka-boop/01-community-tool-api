package internal

import (
	"encoding/json"
	"net/http"
)

// Standard business error codes.
const (
	CodeOK                  = 0
	CodeInvalidParam        = 1001
	CodeNotFound            = 1002
	CodeUserDisabled        = 1003
	CodeNoStock             = 1004
	CodeDateTooEarly        = 1005
	CodeTooManyBorrow       = 1006
	CodeDuplicateReturn     = 1007
	CodeConflict            = 1008
	CodeMethodNotAllowed    = 1009
	CodeInvalidRepairStatus = 1010
	CodeRepairTransition    = 1011
	CodeInternal            = 5000
)

// AppError carries a business error code, message and HTTP status.
type AppError struct {
	Code       int
	Message    string
	HTTPStatus int
}

func (e *AppError) Error() string { return e.Message }

func NewAppError(code int, httpStatus int, msg string) *AppError {
	return &AppError{Code: code, HTTPStatus: httpStatus, Message: msg}
}

// Sentinel business errors used across the service.
var (
	ErrInvalidParam        = NewAppError(CodeInvalidParam, http.StatusBadRequest, "参数校验失败")
	ErrNotFound            = NewAppError(CodeNotFound, http.StatusNotFound, "资源不存在")
	ErrUserDisabled        = NewAppError(CodeUserDisabled, http.StatusUnprocessableEntity, "用户已停用")
	ErrNoStock             = NewAppError(CodeNoStock, http.StatusUnprocessableEntity, "库存不足")
	ErrDateTooEarly        = NewAppError(CodeDateTooEarly, http.StatusUnprocessableEntity, "预计归还日期不能早于当天")
	ErrTooManyBorrow       = NewAppError(CodeTooManyBorrow, http.StatusUnprocessableEntity, "该用户未归还借用单已达上限(5)")
	ErrDuplicateReturn     = NewAppError(CodeDuplicateReturn, http.StatusUnprocessableEntity, "该借用单已归还，请勿重复归还")
	ErrConflict            = NewAppError(CodeConflict, http.StatusConflict, "资源冲突")
	ErrInvalidRepairStatus = NewAppError(CodeInvalidRepairStatus, http.StatusBadRequest, "维修状态无效")
	ErrRepairTransition    = NewAppError(CodeRepairTransition, http.StatusUnprocessableEntity, "维修状态无法流转")
	ErrInternal            = NewAppError(CodeInternal, http.StatusInternalServerError, "服务器内部错误")
)

// Envelope is the unified API response structure.
type Envelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteOK writes a success envelope with 200.
func WriteOK(w http.ResponseWriter, data any) {
	WriteJSON(w, http.StatusOK, Envelope{Code: CodeOK, Message: "success", Data: data})
}

// WriteCreated writes a success envelope with 201.
func WriteCreated(w http.ResponseWriter, data any) {
	WriteJSON(w, http.StatusCreated, Envelope{Code: CodeOK, Message: "created", Data: data})
}

// WriteError writes an error envelope. If err is an *AppError its code/status
// are used, otherwise it is treated as an internal error.
func WriteError(w http.ResponseWriter, err error) {
	if ae, ok := err.(*AppError); ok {
		WriteJSON(w, ae.HTTPStatus, Envelope{Code: ae.Code, Message: ae.Message})
		return
	}
	WriteJSON(w, http.StatusInternalServerError, Envelope{Code: CodeInternal, Message: "服务器内部错误"})
}

// ReadJSON decodes the request body into v. Returns ErrInvalidParam on failure.
func ReadJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return ErrInvalidParam
	}
	return nil
}
