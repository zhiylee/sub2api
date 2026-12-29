package admin

import (
	"context"
	"log/slog"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Admin bulk imports can submit many accounts in one request. Limit upstream
// traffic and queued work. Accounts beyond the queue can still be discovered
// by real searches or checked again from the account editor.
var (
	openAIAlphaSearchProbeQueue = make(chan struct{}, 64)
	openAIAlphaSearchProbeSlots = make(chan struct{}, 3)
)

func (h *AccountHandler) scheduleOpenAIAlphaSearchProbe(account *service.Account) {
	if h.accountTestService == nil || !account.IsOpenAIAlphaSearchProbeAccount() ||
		account.IsSyntheticUITest() || account.OpenAIAlphaSearchMode() == service.OpenAIAlphaSearchModeDisabled ||
		account.OpenAIAlphaSearchProbe() != nil {
		return
	}

	select {
	case openAIAlphaSearchProbeQueue <- struct{}{}:
	default:
		slog.Debug("openai_alpha_search_probe_queue_full", "account_id", account.ID)
		return
	}
	go func(accountID int64) {
		defer func() { <-openAIAlphaSearchProbeQueue }()
		openAIAlphaSearchProbeSlots <- struct{}{}
		defer func() {
			<-openAIAlphaSearchProbeSlots
			if recover() != nil {
				slog.Error("openai_alpha_search_probe_panic", "account_id", accountID)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if err := h.accountTestService.ProbeOpenAIAPIKeyAlphaSearch(ctx, accountID); err != nil {
			slog.Warn("openai_alpha_search_probe_failed", "account_id", accountID)
		}
	}(account.ID)
}

func (h *AccountHandler) scheduleBulkOpenAIAlphaSearchProbes(ctx context.Context, req BulkUpdateAccountsRequest, ids []int64) {
	_, setsAlphaMode := req.Extra[service.OpenAIAlphaSearchModeExtraKey]
	if h.accountTestService == nil || len(ids) == 0 || (req.ProxyID == nil && len(req.Credentials) == 0 && !setsAlphaMode) {
		return
	}
	accounts, err := h.adminService.GetAccountsByIDs(ctx, ids)
	if err != nil {
		slog.Warn("openai_alpha_search_probe_accounts_unavailable")
		return
	}
	for _, account := range accounts {
		h.scheduleOpenAIAlphaSearchProbe(account)
	}
}
