package admin

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/requestshape"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetRequestStructureLog(c *gin.Context) {
	settings, err := h.settingService.GetRequestStructureLog(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"settings": settings, "status": requestshape.CurrentStatus()})
}

func (h *SettingHandler) UpdateRequestStructureLog(c *gin.Context) {
	var input struct {
		Enabled             *bool   `json:"enabled" binding:"required"`
		Scope               string  `json:"scope" binding:"required"`
		GroupIDs            []int64 `json:"group_ids"`
		CaptureInstructions bool    `json:"capture_instructions"`
		InstructionScope    string  `json:"instruction_scope"`
		InstructionGroupIDs []int64 `json:"instruction_group_ids"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		response.BadRequest(c, "Invalid request structure log settings")
		return
	}
	settings, err := h.settingService.SetRequestStructureLog(c.Request.Context(), requestshape.Settings{
		Enabled:             *input.Enabled,
		Scope:               input.Scope,
		GroupIDs:            input.GroupIDs,
		CaptureInstructions: input.CaptureInstructions,
		InstructionScope:    input.InstructionScope,
		InstructionGroupIDs: input.InstructionGroupIDs,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"settings": settings, "status": requestshape.CurrentStatus()})
}

func (h *SettingHandler) TestRequestStructureLog(c *gin.Context) {
	// Only the exporter can construct the diagnostic event and choose its destination.
	if c.Request.ContentLength != 0 {
		response.BadRequest(c, "The delivery test accepts no payload")
		return
	}
	if !requestshape.CurrentStatus().Configured {
		response.BadRequest(c, "Cloudflare delivery is not configured")
		return
	}
	traceID, err := requestshape.Test(c.Request.Context())
	if err != nil {
		response.Error(c, http.StatusBadGateway, "Cloudflare test delivery failed")
		return
	}
	response.Success(c, gin.H{"trace_id": traceID, "status": requestshape.CurrentStatus()})
}
