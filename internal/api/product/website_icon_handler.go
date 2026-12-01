package productapi

import (
	"errors"
	"net/http"

	shared "github.com/cylism/cylism-manager/internal/api/shared"
	"github.com/cylism/cylism-manager/internal/service/websiteicon"
	"github.com/gin-gonic/gin"
)

func (h *Handler) FindWebsiteIcon(c *gin.Context) {
	if !authenticated(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var input struct {
		URL string `json:"url" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		shared.ValidationError(c, "请输入有效的网站地址，例如 https://example.com")
		return
	}
	icon, err := websiteicon.Find(c.Request.Context(), input.URL)
	if errors.Is(err, websiteicon.ErrInvalidWebsite) {
		shared.ValidationError(c, "请输入有效的公网网站地址，例如 https://example.com")
		return
	}
	if err != nil {
		shared.NotFound(c, "未找到可用的网站图标，可以手动填写图标地址。")
		return
	}
	shared.Success(c, gin.H{"url": icon})
}
