package cloud

import (
	"errors"
	"net/http"

	shared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/model"
	cloudservice "github.com/cylism/cylism-manager/internal/service/cloud"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type platformAdministratorReader interface {
	GetPlatformAdministrator(id uint, configuredUsername string) (*model.User, error)
}

func (h *Handler) WithOSSCredentials(service *cloudservice.OSSCredentialService, users platformAdministratorReader, admin string) *Handler {
	h.ossCredentials, h.credentialUsers, h.credentialAdmin = service, users, admin
	if admin == "" {
		h.credentialAdmin = "admin"
	}
	return h
}

func (h *Handler) credentialConnection(c *gin.Context) (uint, bool) {
	c.Header("Cache-Control", "no-store")
	userID := shared.UserID(c)
	if userID == 0 || shared.Username(c) == "" {
		shared.Unauthorized(c, "请先登录")
		return 0, false
	}
	if h.ossCredentials == nil || h.credentialUsers == nil {
		shared.InternalError(c, "应用访问凭据服务不可用")
		return 0, false
	}
	user, err := h.credentialUsers.GetPlatformAdministrator(userID, h.credentialAdmin)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		shared.Error(c, http.StatusForbidden, shared.CodeForbidden, "仅平台管理员可管理应用访问凭据")
		return 0, false
	}
	if err != nil {
		shared.InternalError(c, "无法核验平台管理员身份")
		return 0, false
	}
	c.Set("username", user.Username)
	return connectionID(c)
}

func (h *Handler) ListOSSCredentials(c *gin.Context) {
	connection, ok := h.credentialConnection(c)
	if !ok {
		return
	}
	items, err := h.ossCredentials.List(connection, c.Param("container"))
	if err != nil {
		ossCredentialError(c, err)
		return
	}
	shared.Success(c, items)
}

func readCredentialInput(c *gin.Context, input any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if c.ShouldBindJSON(input) != nil {
		shared.BadRequest(c, "应用访问凭据请求无效")
		return false
	}
	return true
}

func (h *Handler) PreviewOSSCredential(c *gin.Context) {
	connection, ok := h.credentialConnection(c)
	if !ok {
		return
	}
	var input cloudservice.OSSCredentialInput
	if !readCredentialInput(c, &input) {
		return
	}
	scope, err := h.ossCredentials.Preview(c.Request.Context(), connection, c.Param("container"), c.Query("region"), input)
	if err != nil {
		ossCredentialError(c, err)
		return
	}
	shared.Success(c, scope)
}

func (h *Handler) CreateOSSCredential(c *gin.Context) {
	connection, ok := h.credentialConnection(c)
	if !ok {
		return
	}
	var input cloudservice.OSSCredentialInput
	if !readCredentialInput(c, &input) {
		return
	}
	key, err := h.ossCredentials.Create(c.Request.Context(), connection, c.Param("container"), c.Query("region"), input, shared.ActorFromContext(c), shared.RequestID(c))
	if err != nil {
		ossCredentialError(c, err)
		return
	}
	shared.Success(c, key)
}

func (h *Handler) IssueOSSCredential(c *gin.Context) {
	connection, id, ok := h.credentialIDs(c)
	if !ok {
		return
	}
	key, err := h.ossCredentials.Issue(c.Request.Context(), connection, c.Param("container"), id, shared.ActorFromContext(c), shared.RequestID(c))
	if err != nil {
		ossCredentialError(c, err)
		return
	}
	shared.Success(c, key)
}

func (h *Handler) DisableOSSCredential(c *gin.Context) {
	h.changeOSSCredentialKey(c, false)
}

func (h *Handler) DeleteOSSCredentialKey(c *gin.Context) {
	h.changeOSSCredentialKey(c, true)
}

func (h *Handler) changeOSSCredentialKey(c *gin.Context, remove bool) {
	connection, id, ok := h.credentialIDs(c)
	if !ok {
		return
	}
	var input struct {
		Confirm bool `json:"confirm"`
	}
	if !readCredentialInput(c, &input) {
		return
	}
	if !input.Confirm {
		shared.BadRequest(c, "请确认密钥操作")
		return
	}
	change := h.ossCredentials.Disable
	if remove {
		change = h.ossCredentials.DeleteKey
	}
	err := change(c.Request.Context(), connection, c.Param("container"), id, c.Param("keyID"), shared.ActorFromContext(c), shared.RequestID(c))
	if err != nil {
		ossCredentialError(c, err)
		return
	}
	shared.Success(c, gin.H{"updated": true})
}

func (h *Handler) SetOSSCredentialRotationReminder(c *gin.Context) {
	connection, id, ok := h.credentialIDs(c)
	if !ok {
		return
	}
	var input struct {
		Days *int `json:"rotation_days"`
	}
	if !readCredentialInput(c, &input) {
		return
	}
	if input.Days == nil {
		shared.BadRequest(c, "请填写轮换提醒周期")
		return
	}
	if err := h.ossCredentials.SetRotationReminder(connection, c.Param("container"), id, *input.Days, shared.ActorFromContext(c), shared.RequestID(c)); err != nil {
		ossCredentialError(c, err)
		return
	}
	shared.Success(c, gin.H{"updated": true})
}

func (h *Handler) credentialIDs(c *gin.Context) (uint, uint, bool) {
	connection, ok := h.credentialConnection(c)
	if !ok {
		return 0, 0, false
	}
	id, err := shared.ParsePositiveID(c.Param("credentialID"))
	if err != nil {
		shared.BadRequest(c, "凭据 ID 无效")
		return 0, 0, false
	}
	return connection, id, true
}

func ossCredentialError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		shared.NotFound(c, "云连接或应用凭据不存在")
	case errors.Is(err, model.ErrOSSCredentialBusy), errors.Is(err, cloudservice.ErrOSSScopeExists):
		shared.Conflict(c, err.Error())
	case errors.Is(err, cloudservice.ErrOSSCredentialStorage):
		shared.InternalError(c, err.Error())
	default:
		shared.ValidationError(c, err.Error())
	}
}
