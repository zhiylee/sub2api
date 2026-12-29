package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const openAIAlphaSearchConversationCacheTimeout = 200 * time.Millisecond

// RecordOpenAIAlphaSearchConversationAccount publishes the admitted Responses
// account as a first-search preference in a separate, API-key-scoped cache.
func (s *OpenAIGatewayService) RecordOpenAIAlphaSearchConversationAccount(ctx context.Context, c *gin.Context, groupID *int64, body []byte, account *Account) {
	if s == nil || s.cache == nil || account == nil || account.ID <= 0 || account.Platform != PlatformOpenAI {
		return
	}
	key := openAIAlphaSearchConversationCacheKey(c, body, false)
	if key == "" {
		return
	}
	cacheCtx, cancel := context.WithTimeout(ctx, openAIAlphaSearchConversationCacheTimeout)
	defer cancel()
	_ = s.cache.SetSessionAccountID(cacheCtx, derefGroupID(groupID), key, account.ID, s.openAIWSSessionStickyTTL())
}

// LookupOpenAIAlphaSearchConversationAccount reads an account preference.
// Search traffic never updates this preference or the Responses sticky keys.
func (s *OpenAIGatewayService) LookupOpenAIAlphaSearchConversationAccount(ctx context.Context, c *gin.Context, groupID *int64, body []byte) int64 {
	if s == nil || s.cache == nil {
		return 0
	}
	key := openAIAlphaSearchConversationCacheKey(c, body, true)
	if key == "" {
		return 0
	}
	cacheCtx, cancel := context.WithTimeout(ctx, openAIAlphaSearchConversationCacheTimeout)
	defer cancel()
	accountID, err := s.cache.GetSessionAccountID(cacheCtx, derefGroupID(groupID), key)
	if err != nil || accountID <= 0 {
		return 0
	}
	return accountID
}

func openAIAlphaSearchConversationCacheKey(c *gin.Context, body []byte, search bool) string {
	apiKeyID := getAPIKeyIDFromContext(c)
	if apiKeyID <= 0 || c.Request == nil {
		return ""
	}

	metadata, _ := parseCodexTurnMetadata(c.GetHeader(openAIWSTurnMetadataHeader))
	threadID := strings.TrimSpace(c.GetHeader(openAIWSThreadIDHeader))
	sessionID := explicitOpenAIHeaderSessionID(c)
	if search {
		if id := gjson.GetBytes(body, "id"); id.Type == gjson.String && strings.TrimSpace(id.String()) != "" {
			// Codex can send a separate cache session identifier. The search
			// request's own session is the safer fallback for matching.
			sessionID = strings.TrimSpace(id.String())
		}
	} else {
		payload := openAIRequestPayloadView(body)
		// A reused WebSocket can carry newer metadata in its current frame.
		if current, ok := parseCodexTurnMetadata(payload.Get("client_metadata." + openAIWSTurnMetadataHeader).String()); ok {
			metadata = current
		}
		if currentThread := payload.Get("client_metadata.thread_id"); currentThread.Type == gjson.String && strings.TrimSpace(currentThread.String()) != "" {
			threadID = strings.TrimSpace(currentThread.String())
		}
		if id := payload.Get("prompt_cache_key"); sessionID == "" && id.Type == gjson.String {
			sessionID = strings.TrimSpace(id.String())
		}
	}
	if metadata.RequestKind != "" && metadata.RequestKind != openAIWSRequestKindTurn {
		return ""
	}
	identity, scope := firstNonEmptyString(metadata.ThreadID, threadID), "thread"
	if identity == "" {
		identity, scope = sessionID, "session"
	}
	if identity == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(identity))
	return "openai:alpha_search_conversation:" + strconv.FormatInt(apiKeyID, 10) + ":" + scope + ":" + hex.EncodeToString(digest[:])
}
