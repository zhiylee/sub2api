package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetAccountErrorPolicyDefaults(c *gin.Context) {
	settings, err := h.settingService.GetAccountErrorPolicyDefaults(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, settings)
}

func (h *SettingHandler) UpdateAccountErrorPolicyDefaults(c *gin.Context) {
	var settings service.AccountErrorPolicyDefaults
	if err := c.ShouldBindJSON(&settings); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if settings.PoolModeRetryStatusCodes == nil || settings.CustomErrorCodes == nil {
		response.BadRequest(c, "pool_mode_retry_status_codes and custom_error_codes must be arrays")
		return
	}
	settings, err := h.settingService.SetAccountErrorPolicyDefaults(c.Request.Context(), settings)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, settings)
}
