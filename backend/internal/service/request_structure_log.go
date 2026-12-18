package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/requestshape"
)

const requestStructureLogKey = "request_structure_log"

func normalizeRequestLogGroups(scope string, ids []int64, requireSelection bool) ([]int64, error) {
	switch scope {
	case "all":
		if len(ids) != 0 {
			return nil, infraerrors.BadRequest("INVALID_SCOPE", "All groups cannot be combined with selected group IDs")
		}
		return []int64{}, nil
	case "selected_groups":
		if len(ids) == 0 && !requireSelection {
			return []int64{}, nil
		}
		ids = slices.Clone(ids)
		slices.Sort(ids)
		if len(ids) == 0 || ids[0] <= 0 {
			return nil, infraerrors.BadRequest("INVALID_GROUP_IDS", "Select at least one group and use positive group IDs")
		}
		return slices.Compact(ids), nil
	default:
		return nil, infraerrors.BadRequest("INVALID_SCOPE", "Select all groups or specific groups")
	}
}

func normalizeRequestStructureLog(settings requestshape.Settings) (requestshape.Settings, error) {
	var err error
	settings.GroupIDs, err = normalizeRequestLogGroups(settings.Scope, settings.GroupIDs, true)
	if err != nil {
		return requestshape.Settings{}, err
	}
	if settings.InstructionScope == "" {
		settings.InstructionScope = "selected_groups"
	}
	settings.InstructionGroupIDs, err = normalizeRequestLogGroups(settings.InstructionScope, settings.InstructionGroupIDs, settings.Enabled && settings.CaptureInstructions)
	if err != nil {
		return requestshape.Settings{}, err
	}
	return settings, nil
}

func (s *SettingService) GetRequestStructureLog(ctx context.Context) (requestshape.Settings, error) {
	raw, err := s.settingRepo.GetValue(ctx, requestStructureLogKey)
	if errors.Is(err, ErrSettingNotFound) || (err == nil && raw == "") {
		return normalizeRequestStructureLog(requestshape.Settings{Scope: "all"})
	}
	if err != nil {
		return requestshape.Settings{}, fmt.Errorf("get request structure log settings: %w", err)
	}
	var settings requestshape.Settings
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return requestshape.Settings{}, fmt.Errorf("decode request structure log settings: %w", err)
	}
	return normalizeRequestStructureLog(settings)
}

func (s *SettingService) SetRequestStructureLog(ctx context.Context, settings requestshape.Settings) (requestshape.Settings, error) {
	settings, err := normalizeRequestStructureLog(settings)
	if err != nil {
		return requestshape.Settings{}, err
	}
	missingGroup := false
	if settings.Enabled {
		if !requestshape.CurrentStatus().Configured {
			return requestshape.Settings{}, infraerrors.BadRequest("REQUEST_STRUCTURE_LOG_NOT_CONFIGURED", "Configure the Cloudflare endpoint and send token before enabling")
		}
		ids := settings.GroupIDs
		if settings.CaptureInstructions {
			ids = slices.Concat(ids, settings.InstructionGroupIDs)
		}
		if len(ids) > 0 {
			reader, ok := s.defaultSubGroupReader.(groupExistenceBatchReader)
			if !ok {
				return requestshape.Settings{}, errors.New("request structure log group reader unavailable")
			}
			exists, err := reader.ExistsByIDs(ctx, ids)
			if err != nil {
				return requestshape.Settings{}, fmt.Errorf("check request structure log groups: %w", err)
			}
			missingGroup = slices.ContainsFunc(ids, func(id int64) bool { return !exists[id] })
		}
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return requestshape.Settings{}, err
	}
	// Serialize writes with refreshes so a prior read cannot re-enable a disabled log.
	s.requestStructureLogMu.Lock()
	defer s.requestStructureLogMu.Unlock()
	if missingGroup {
		// A deleted group must not prevent revoking text capture for the remaining groups.
		invalid := infraerrors.BadRequest("INVALID_GROUP_IDS", "Selected group no longer exists")
		if settings.CaptureInstructions {
			return requestshape.Settings{}, invalid
		}
		previous, err := s.GetRequestStructureLog(ctx)
		if err != nil {
			return requestshape.Settings{}, err
		}
		if !previous.Enabled || !previous.CaptureInstructions || previous.Scope != settings.Scope || !slices.Equal(previous.GroupIDs, settings.GroupIDs) {
			return requestshape.Settings{}, invalid
		}
	}
	if err := s.settingRepo.Set(ctx, requestStructureLogKey, string(data)); err != nil {
		return requestshape.Settings{}, fmt.Errorf("save request structure log settings: %w", err)
	}
	requestshape.Apply(settings)
	return settings, nil
}

func (s *SettingService) refreshRequestStructureLog(ctx context.Context) {
	s.requestStructureLogMu.Lock()
	defer s.requestStructureLogMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// Only successful refreshes extend the runtime snapshot's lifetime.
	if settings, err := s.GetRequestStructureLog(ctx); err == nil && ctx.Err() == nil {
		requestshape.Apply(settings)
	}
}

// StartRequestStructureLog keeps configuration reads off the gateway path.
// Stop refreshing before the exporter drains its final batch.
func (s *SettingService) StartRequestStructureLog(version string) func() {
	stop := requestshape.Start(os.Getenv("REQUEST_STRUCTURE_LOG_ENDPOINT"), os.Getenv("REQUEST_STRUCTURE_LOG_SEND_TOKEN"), version, os.Getenv("REQUEST_STRUCTURE_LOG_ENV"))
	if !requestshape.CurrentStatus().Configured {
		return stop
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.refreshRequestStructureLog(ctx)
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.refreshRequestStructureLog(ctx)
			}
		}
	}()
	return func() {
		cancel()
		stop()
	}
}
