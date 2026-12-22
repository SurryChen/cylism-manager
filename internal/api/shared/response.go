package shared

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// APIResponse is the stable envelope returned by HTTP endpoints.
// It belongs to the API layer rather than the persistence/domain model.
type APIResponse struct {
	Code      int         `json:"code"`
	ErrorCode string      `json:"error_code,omitempty"`
	Message   string      `json:"message"`
	Data      interface{} `json:"data"`
}

// API error codes shared by all HTTP handlers.
const (
	CodeSuccess = 0

	CodeBadRequest                 = 40001
	CodeValidationFail             = 40002
	CodeUnauthorized               = 40101
	CodeTokenExpired               = 40102
	CodeForbidden                  = 40301
	CodeNotFound                   = 40401
	CodeConflict                   = 40901
	CodeApplicationMigrationActive = 40902

	CodeInternalError  = 50001
	CodeDBError        = 50002
	CodeK8sUnavailable = 50101
	CodeK8sAPIError    = 50102
)

func Success(c *gin.Context, data interface{}) {
	c.JSON(http.StatusOK, APIResponse{Code: CodeSuccess, Message: "ok", Data: data})
}

func SuccessWithMessage(c *gin.Context, data interface{}, message string) {
	c.JSON(http.StatusOK, APIResponse{Code: CodeSuccess, Message: message, Data: data})
}

func Error(c *gin.Context, status, code int, message string) {
	c.JSON(status, APIResponse{Code: code, Message: message, Data: nil})
}

func ErrorWithData(c *gin.Context, status, code int, message string, data interface{}) {
	c.JSON(status, APIResponse{Code: code, Message: message, Data: data})
}

// ApplicationMigrationActive reports a release or mutation blocked by an
// active runtime migration. It is distinct from generic conflicts so CI and
// UI can retry with the same request later.
func ApplicationMigrationActive(c *gin.Context, message string) {
	if message == "" {
		message = "应用正在迁移运行环境，请完成或取消迁移后重试"
	}
	c.JSON(http.StatusConflict, APIResponse{Code: CodeApplicationMigrationActive, ErrorCode: "application_migration_active", Message: message})
}
