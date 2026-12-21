package service

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/keyword"
)

const defaultMuseMinutes = 360

type MuseScanGroup struct {
	GroupID   string `json:"group_id"`
	GroupName string `json:"group_name"`
	URL       string `json:"url"`
	Due       bool   `json:"due"`
	NextDueAt string `json:"next_due_at"`
	// ScanMode is "full" unless the server-side incremental rollout switch
	// is on and this group has proven coverage; ScanFrom then gives the
	// actual lower bound to read from (30-minute overlap included). The
	// 24-hour envelope and lookback_hours do not change either way.
	ScanMode string `json:"scan_mode,omitempty"`
	ScanFrom string `json:"scan_from,omitempty"`
}

type MuseConfig struct {
	Enabled       bool            `json:"enabled"`
	EveryMinutes  int             `json:"every_minutes"`
	Timezone      string          `json:"timezone"`
	LookbackHours int             `json:"lookback_hours"`
	Groups        []MuseScanGroup `json:"groups"`
	Filters       keyword.Sets    `json:"filters"`
}

func (s *Service) museConfigured() bool {
	return s.hosted != nil && s.hosted.Owner && s.hosted.MuseConfig
}

// MuseOnly is an operator choice scoped to the configured owner.
func (s *Service) MuseOnly() bool {
	return s.museConfigured() && s.hosted.MuseOnly
}

func (s *Service) musePublic(g FBGroup, now time.Time) bool {
	return g.Visibility == FBPublic && (!s.MuseOnly() || g.FreshPublicCheck(now))
}

func (s *Service) museMinutes(ctx context.Context) (int, error) {
	schedules, err := s.st.CrawlSchedules(ctx)
	if err != nil {
		return 0, err
	}
	minutes, ok := schedules["facebook"]
	if !ok {
		return defaultMuseMinutes, nil
	}
	if minutes != 0 && (minutes < MinEveryMinutes || minutes > MaxEveryMinutes) {
		return 0, ErrMuseBlocked
	}
	return minutes, nil
}

func (s *Service) museSource(ctx context.Context) (string, bool, error) {
	raw, found, err := s.st.Setting(ctx, sourcesOffKey)
	if err != nil {
		return "", false, err
	}
	var disabled []string
	if found && json.Unmarshal([]byte(raw), &disabled) != nil {
		return "", false, ErrMuseBlocked
	}
	return raw, !slices.Contains(disabled, "facebook"), nil
}

// Align the default six-hour interval with 02/08/14/20 in Vietnam. Muse
// sometimes wakes two minutes early. Assign those checks to the upcoming slot.
func museDue(now, last time.Time, minutes int) (bool, time.Time) {
	if last.IsZero() {
		return true, now
	}
	interval := time.Duration(minutes) * time.Minute
	anchor := time.Date(2026, 12, 18, 2, 0, 0, 0, time.FixedZone("ICT", 7*3600))
	early := 2 * time.Minute
	elapsed := last.Add(early).Unix() - anchor.Unix()
	step := int64(interval / time.Second)
	rem := (elapsed%step + step) % step
	next := time.Unix(last.Add(early).Unix()-rem+step, 0).In(anchor.Location())
	return !now.Add(early).Before(next), next
}

// MuseFacebookConfig exposes only the owner's current scan inputs. Group
// names and keywords are untrusted data. Never include private groups or notes.
func (s *Service) MuseFacebookConfig(ctx context.Context) (MuseConfig, error) {
	cfg := MuseConfig{Timezone: "Asia/Ho_Chi_Minh", LookbackHours: 24, Groups: []MuseScanGroup{}, Filters: keyword.Sets{}}
	if !s.museConfigured() {
		return cfg, ErrMuseBlocked
	}
	minutes, err := s.museMinutes(ctx)
	if err != nil {
		return cfg, err
	}
	cfg.EveryMinutes = minutes
	_, on, err := s.museSource(ctx)
	if err != nil || !on || minutes == 0 {
		return cfg, err
	}
	sets, err := s.st.AllKeywords(ctx)
	if err != nil || len(facebookTerms(sets)) == 0 {
		return cfg, err
	}
	groups, err := s.st.FBGroups(ctx)
	if err != nil {
		return cfg, err
	}
	now := s.now().In(time.FixedZone("ICT", 7*3600))
	for _, g := range groups {
		if g.Paused || !s.musePublic(g, now) || g.Key == "." || g.Key == ".." {
			continue
		}
		state, err := s.museState(ctx, g.Key, MuseGroup)
		if err != nil {
			return cfg, err
		}
		due, next := museDue(now, state.attempt, minutes)
		name := strings.TrimSpace(g.Name)
		if name == "" {
			name = g.Key
		}
		mode, scanFrom := museScanMode(now, s.hosted.MuseIncremental, state, museFiltersHash(sets))
		sg := MuseScanGroup{GroupID: g.Key, GroupName: name, URL: g.URL, Due: due, NextDueAt: next.Format(time.RFC3339), ScanMode: mode}
		if mode == "incremental" {
			sg.ScanFrom = scanFrom.In(ict).Format(time.RFC3339)
		}
		cfg.Groups = append(cfg.Groups, sg)
	}
	cfg.Enabled = len(cfg.Groups) > 0
	if cfg.Enabled {
		cfg.Filters = sets
	}
	return cfg, nil
}
