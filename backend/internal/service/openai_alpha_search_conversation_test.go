package service

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIAlphaSearchConversationAccountIsThreadAndKeyScoped(t *testing.T) {
	ctx := context.Background()
	cache := &compositePoolTestCache{}
	gateway := &OpenAIGatewayService{cache: cache}
	groupID, otherGroupID := int64(11), int64(12)
	conversation, _ := gin.CreateTestContext(httptest.NewRecorder())
	conversation.Request = httptest.NewRequest("GET", "/v1/responses", nil)
	conversation.Set("api_key", &APIKey{ID: 4})
	conversation.Request.Header.Set("session-id", "shared-cache-session")
	conversation.Request.Header.Set(openAIWSTurnMetadataHeader, `{"thread_id":"handshake-thread","request_kind":"prewarm"}`)
	frame := []byte(`{"type":"response.create","response":{"client_metadata":{"x-codex-turn-metadata":"{\"thread_id\":\"current-thread\",\"request_kind\":\"turn\"}"}}}`)
	gateway.RecordOpenAIAlphaSearchConversationAccount(ctx, conversation, &groupID, frame, &Account{ID: 20, Platform: PlatformOpenAI})
	gateway.RecordOpenAIAlphaSearchConversationAccount(ctx, conversation, &groupID, frame, &Account{ID: 21, Platform: PlatformOpenAI})

	search, _ := gin.CreateTestContext(httptest.NewRecorder())
	search.Request = httptest.NewRequest("POST", "/v1/alpha/search", nil)
	search.Set("api_key", &APIKey{ID: 4})
	search.Request.Header.Set(openAIWSTurnMetadataHeader, `{"thread_id":"current-thread","request_kind":"turn"}`)
	body := []byte(`{"id":"shared-cache-session"}`)
	require.EqualValues(t, 21, gateway.LookupOpenAIAlphaSearchConversationAccount(ctx, search, &groupID, body))
	require.Zero(t, gateway.LookupOpenAIAlphaSearchConversationAccount(ctx, search, &otherGroupID, body))
	search.Set("api_key", &APIKey{ID: 5})
	require.Zero(t, gateway.LookupOpenAIAlphaSearchConversationAccount(ctx, search, &groupID, body))
	search.Set("api_key", &APIKey{ID: 4})
	search.Request.Header.Set(openAIWSTurnMetadataHeader, `{"thread_id":"other-thread","request_kind":"turn"}`)
	require.Zero(t, gateway.LookupOpenAIAlphaSearchConversationAccount(ctx, search, &groupID, body))
	search.Request.Header.Del(openAIWSTurnMetadataHeader)
	require.Zero(t, gateway.LookupOpenAIAlphaSearchConversationAccount(ctx, search, &groupID, body))
	require.Len(t, cache.setKeys, 2)
	require.Empty(t, cache.delKeys)
}

func TestOpenAIAlphaSearchConversationAccountExplicitSessionFallback(t *testing.T) {
	ctx := context.Background()
	cache := &compositePoolTestCache{}
	gateway := &OpenAIGatewayService{cache: cache}
	groupID := int64(11)
	conversation, _ := gin.CreateTestContext(httptest.NewRecorder())
	conversation.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	conversation.Set("api_key", &APIKey{ID: 4})
	account := &Account{ID: 20, Platform: PlatformOpenAI}
	gateway.RecordOpenAIAlphaSearchConversationAccount(ctx, conversation, &groupID, []byte(`{"input":"hello"}`), account)
	require.Empty(t, cache.setKeys)
	gateway.RecordOpenAIAlphaSearchConversationAccount(ctx, conversation, &groupID, []byte(`{"prompt_cache_key":"client-session"}`), account)

	search, _ := gin.CreateTestContext(httptest.NewRecorder())
	search.Request = httptest.NewRequest("POST", "/v1/alpha/search", nil)
	search.Set("api_key", &APIKey{ID: 4})
	body := []byte(`{"id":"client-session"}`)
	require.EqualValues(t, 20, gateway.LookupOpenAIAlphaSearchConversationAccount(ctx, search, &groupID, body))
	search.Request.Header.Set("session-id", "client-session")
	require.Zero(t, gateway.LookupOpenAIAlphaSearchConversationAccount(ctx, search, &groupID, []byte(`{"id":"other-session"}`)))
	search.Request.Header.Del("session-id")
	search.Request.Header.Set(openAIWSTurnMetadataHeader, `{"thread_id":"known-thread"}`)
	require.Zero(t, gateway.LookupOpenAIAlphaSearchConversationAccount(ctx, search, &groupID, body))
	conversation.Request.Header.Set(openAIWSTurnMetadataHeader, `{"request_kind":"memory"}`)
	gateway.RecordOpenAIAlphaSearchConversationAccount(ctx, conversation, &groupID, []byte(`{"prompt_cache_key":"client-session"}`), &Account{ID: 21, Platform: PlatformOpenAI})
	search.Request.Header.Del(openAIWSTurnMetadataHeader)
	require.EqualValues(t, 20, gateway.LookupOpenAIAlphaSearchConversationAccount(ctx, search, &groupID, body))
	require.Len(t, cache.setKeys, 1)
}
