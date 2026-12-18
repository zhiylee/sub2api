package admin

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

func (h *AccountHandler) UpdateOpenAIPromptCacheModel(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return
	}
	var req struct {
		ModelID      string `json:"model_id" binding:"required"`
		FinalModel   string `json:"final_model" binding:"required"`
		Version      string `json:"version" binding:"required"`
		Enabled      *bool  `json:"enabled" binding:"required"`
		LegacyCompat *bool  `json:"legacy_compat"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid prompt cache model selection")
		return
	}
	result, err := h.accountTestService.UpdateOpenAIPromptCacheModel(c.Request.Context(), id, req.ModelID, req.FinalModel, req.Version, *req.Enabled, req.LegacyCompat)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}
