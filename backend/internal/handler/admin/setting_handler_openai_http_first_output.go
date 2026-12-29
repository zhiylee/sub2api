package admin

import (
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type openAIHTTPFirstOutputSettingsResponse struct {
	service.OpenAIHTTPFirstOutputSettings
	InheritedTimeoutSeconds           int `json:"inherited_timeout_seconds"`
	InheritedHighEffortTimeoutSeconds int `json:"inherited_high_effort_timeout_seconds"`
}

func (h *SettingHandler) GetOpenAIHTTPFirstOutputSettings(c *gin.Context) {
	settings, err := h.settingService.GetOpenAIHTTPFirstOutputSettings(c.Request.Context())
	if response.ErrorFrom(c, err) {
		return
	}
	h.respondOpenAIHTTPFirstOutputSettings(c, settings)
}

func (h *SettingHandler) UpdateOpenAIHTTPFirstOutputSettings(c *gin.Context) {
	var settings *service.OpenAIHTTPFirstOutputSettings
	if err := json.NewDecoder(c.Request.Body).Decode(&settings); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if settings == nil {
		response.BadRequest(c, "Settings must be a JSON object")
		return
	}
	if response.ErrorFrom(c, h.settingService.SetOpenAIHTTPFirstOutputSettings(c.Request.Context(), *settings)) {
		return
	}
	h.respondOpenAIHTTPFirstOutputSettings(c, *settings)
}

func (h *SettingHandler) respondOpenAIHTTPFirstOutputSettings(c *gin.Context, settings service.OpenAIHTTPFirstOutputSettings) {
	timeout, highEffortTimeout := h.settingService.InheritedOpenAIHTTPFirstOutputTimeouts()
	response.Success(c, openAIHTTPFirstOutputSettingsResponse{
		OpenAIHTTPFirstOutputSettings:     settings,
		InheritedTimeoutSeconds:           timeout,
		InheritedHighEffortTimeoutSeconds: highEffortTimeout,
	})
}
