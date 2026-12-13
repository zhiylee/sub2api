package repository

import (
	"context"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Lock only for the final read-modify-write, never during the upstream probe.
func (r *accountRepository) UpdateOpenAIPromptCacheModels(ctx context.Context, account *service.Account, models []string) (time.Time, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback() }()
	match, err := lockAndMatchProbeProxyIdentity(ctx, tx.Client(), account)
	if err != nil {
		return time.Time{}, err
	}
	if !match {
		return time.Time{}, service.ErrPromptCacheSettingsChanged
	}
	_, err = tx.Account.Query().Where(dbaccount.IDEQ(account.ID), dbaccount.UpdatedAtEQ(account.UpdatedAt)).Select(dbaccount.FieldID).ForUpdate().Only(ctx)
	if dbent.IsNotFound(err) {
		return time.Time{}, service.ErrPromptCacheSettingsChanged
	}
	if err != nil {
		return time.Time{}, err
	}
	if err = r.UpdateExtra(dbent.NewTxContext(ctx, tx), account.ID, service.OpenAIPromptCacheModelUpdates(account, models)); err != nil {
		return time.Time{}, err
	}
	updated, err := tx.Account.Query().Where(dbaccount.IDEQ(account.ID)).Select(dbaccount.FieldUpdatedAt).Only(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if err = tx.Commit(); err != nil {
		return time.Time{}, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, account.ID)
	return updated.UpdatedAt, nil
}
