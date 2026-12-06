package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/core/notify"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

const (
	notifyClosingWindowDays = 7
	notifySchedulerTimeout  = 45 * time.Second
)

// DailyNotificationResult summarizes one daily alert evaluation.
type DailyNotificationResult struct {
	Ran          bool                   `json:"ran"`
	FoundToday   int                    `json:"found_today"`
	ClosingCount int                    `json:"closing_count"`
	Results      []notify.ChannelResult `json:"results,omitempty"`
}

func (s *Service) notificationsIfDue(ctx context.Context) {
	dctx, cancel := context.WithTimeout(ctx, notifySchedulerTimeout)
	defer cancel()
	_, _ = s.RunDailyNotifications(dctx)
}

// RunDailyNotifications evaluates whether today's daily notification is due,
// aggregates found-today and closing-soon jobs, dispatches to enabled channels,
// and records sent reminders and notify_last_daily_date upon delivery.
func (s *Service) RunDailyNotifications(ctx context.Context) (DailyNotificationResult, error) {
	s.notifyRunMu.Lock()
	defer s.notifyRunMu.Unlock()

	now := s.now()
	todayStr := now.Format("2006-01-02")

	cfg, allCfg, preFailed, shouldRun, err := s.snapshotDailyNotifications(ctx, now, todayStr)
	if err != nil || !shouldRun {
		return DailyNotificationResult{}, err
	}

	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	end := start.AddDate(0, 0, 1)
	foundToday, err := s.st.CountJobsSavedBetween(ctx, start, end)
	if err != nil {
		return DailyNotificationResult{}, err
	}

	closing, err := s.collectClosingJobs(ctx, now, cfg.ClosingOnlyAB)
	if err != nil {
		return DailyNotificationResult{}, err
	}

	if foundToday == 0 && len(closing) == 0 {
		if err := s.st.SetSetting(ctx, notifyLastDailyDateKey, todayStr); err != nil {
			return DailyNotificationResult{}, err
		}
		return DailyNotificationResult{Ran: true}, nil
	}

	msg := buildDailyNotificationMessage(todayStr, foundToday, closing)
	results := s.dispatchDailyChannels(ctx, allCfg, msg, preFailed)

	var (
		okChannels []string
		failedDesc []string
	)
	for _, r := range results {
		if r.OK {
			okChannels = append(okChannels, r.Channel)
		} else {
			failedDesc = append(failedDesc, fmt.Sprintf("%s: %s", r.Channel, r.Error))
		}
	}

	res := DailyNotificationResult{
		Ran:          true,
		FoundToday:   foundToday,
		ClosingCount: len(closing),
		Results:      results,
	}

	if len(okChannels) == 0 {
		if len(failedDesc) > 0 {
			s.logEvent(ctx, "error", fmt.Sprintf("Daily notification failed: %s", strings.Join(failedDesc, "; ")))
		}
		return res, nil
	}

	if len(closing) > 0 {
		sentAt := now.UTC().Format(time.RFC3339)
		marks := make([]store.ClosingReminderMark, 0, len(closing))
		for _, c := range closing {
			marks = append(marks, store.ClosingReminderMark{
				JobID:     c.job.ID,
				ExpiresAt: c.job.ExpiresAt,
				SentAt:    sentAt,
			})
		}
		if err := s.st.MarkClosingRemindersSent(ctx, marks); err != nil {
			return res, err
		}
	}

	if err := s.st.SetSetting(ctx, notifyLastDailyDateKey, todayStr); err != nil {
		return res, err
	}

	summary := fmt.Sprintf("Daily notification sent via %s (%d found today, %d closing soon)",
		strings.Join(okChannels, ", "), foundToday, len(closing))
	if len(failedDesc) > 0 {
		summary += fmt.Sprintf("; failed: %s", strings.Join(failedDesc, "; "))
	}
	s.logEvent(ctx, "info", summary)
	return res, nil
}

type closingCandidate struct {
	job      jobs.Job
	daysLeft int
	date     string
}

func (s *Service) collectClosingJobs(ctx context.Context, now time.Time, onlyAB bool) ([]closingCandidate, error) {
	saved, err := s.st.List(ctx, ListFilter{Status: jobs.StageSaved})
	if err != nil {
		return nil, err
	}
	waiting, err := s.st.List(ctx, ListFilter{Status: jobs.StageWaiting})
	if err != nil {
		return nil, err
	}
	reminded, err := s.st.SentClosingReminderIDs(ctx)
	if err != nil {
		return nil, err
	}

	candidates := make([]closingCandidate, 0)
	for _, list := range [][]jobs.Job{saved, waiting} {
		for _, j := range list {
			if !jobs.IsOpen(j.Status) || reminded[j.ID] {
				continue
			}
			p := jobs.ParseExpiry(j.ExpiresAt)
			if p.Kind != jobs.KindDeadline || p.Date == "" {
				continue
			}
			info := jobs.ExpiryStateOf(j.ExpiresAt, now)
			if !info.HasDays || info.DaysLeft < 0 || info.DaysLeft > notifyClosingWindowDays {
				continue
			}
			if onlyAB && !(j.ScoreStatus == jobs.ScoreScored && (j.ScoreLetter == "A" || j.ScoreLetter == "B")) {
				continue
			}
			candidates = append(candidates, closingCandidate{
				job:      j,
				daysLeft: info.DaysLeft,
				date:     p.Date,
			})
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].daysLeft != candidates[j].daysLeft {
			return candidates[i].daysLeft < candidates[j].daysLeft
		}
		return candidates[i].job.ID < candidates[j].job.ID
	})
	return candidates, nil
}

func buildDailyNotificationMessage(todayStr string, foundToday int, closing []closingCandidate) notify.Message {
	summaries := make([]notify.JobSummary, 0, len(closing))
	var lines []string
	if foundToday > 0 {
		lines = append(lines, fmt.Sprintf("%d job found today", foundToday))
	}
	if len(closing) > 0 {
		lines = append(lines, fmt.Sprintf("%d job is nearly closed, please send cv", len(closing)))
		for _, c := range closing {
			score := ""
			if c.job.ScoreStatus == jobs.ScoreScored {
				score = c.job.ScoreLetter
			}
			summaries = append(summaries, notify.JobSummary{
				ID:        c.job.ID,
				Title:     c.job.Title,
				Company:   c.job.Company,
				URL:       c.job.URL,
				ExpiresAt: c.date,
				DaysLeft:  c.daysLeft,
				Score:     score,
			})
			label := c.job.Title
			if c.job.Company != "" {
				label += " (" + c.job.Company + ")"
			}
			lines = append(lines, fmt.Sprintf("- %s — %s (%s)", label, closesIn(c.daysLeft), c.date))
		}
	}

	return notify.Message{
		Title:        "Braveduck Daily Job Alert — " + todayStr,
		Body:         strings.Join(lines, "\n"),
		Event:        "daily_alert",
		Date:         todayStr,
		FoundToday:   foundToday,
		ClosingCount: len(closing),
		Jobs:         summaries,
	}
}

func (s *Service) snapshotDailyNotifications(ctx context.Context, now time.Time, todayStr string) (storedNotifyConfig, notify.AllConfig, map[string]notify.ChannelResult, bool, error) {
	s.notifyCfgMu.Lock()
	defer s.notifyCfgMu.Unlock()

	cfg, err := s.loadNotifyConfigLocked(ctx)
	if err != nil {
		return storedNotifyConfig{}, notify.AllConfig{}, nil, false, err
	}
	if !cfg.Enabled || !hasAnyEnabledChannel(cfg) {
		return storedNotifyConfig{}, notify.AllConfig{}, nil, false, nil
	}

	lastDate, ok, err := s.st.Setting(ctx, notifyLastDailyDateKey)
	if err != nil {
		return storedNotifyConfig{}, notify.AllConfig{}, nil, false, err
	}
	if ok && lastDate == todayStr {
		return storedNotifyConfig{}, notify.AllConfig{}, nil, false, nil
	}

	schedTime := cfg.ScheduleTime
	if schedTime == "" {
		schedTime = defaultNotifyScheduleTime
	}
	if now.Format("15:04") < schedTime {
		return storedNotifyConfig{}, notify.AllConfig{}, nil, false, nil
	}

	allCfg, preFailed := s.unsealEnabledChannelsLocked(ctx, cfg)
	return cfg, allCfg, preFailed, true, nil
}

func (s *Service) unsealEnabledChannelsLocked(ctx context.Context, cfg storedNotifyConfig) (notify.AllConfig, map[string]notify.ChannelResult) {
	var all notify.AllConfig
	preFailed := map[string]notify.ChannelResult{}

	if cfg.Ntfy.Enabled {
		tok, err := s.sealedSetting(ctx, notifyNtfyTokenKey, notifyNtfyTokenAAD)
		if err != nil {
			preFailed["ntfy"] = notify.ChannelResult{Channel: "ntfy", OK: false, Error: err.Error()}
		} else {
			all.Ntfy = notify.NtfyConfig{
				Enabled:  true,
				URL:      cfg.Ntfy.URL,
				Topic:    cfg.Ntfy.Topic,
				Token:    tok,
				Priority: cfg.Ntfy.Priority,
			}
		}
	}
	if cfg.Email.Enabled {
		pass, err := s.sealedSetting(ctx, notifySMTPPassKey, notifySMTPPassAAD)
		if err != nil {
			preFailed["email"] = notify.ChannelResult{Channel: "email", OK: false, Error: err.Error()}
		} else {
			all.Email = notify.EmailConfig{
				Enabled:  true,
				Host:     cfg.Email.Host,
				Port:     cfg.Email.Port,
				Username: cfg.Email.Username,
				Password: pass,
				From:     cfg.Email.From,
				To:       cfg.Email.To,
				TLSMode:  cfg.Email.TLSMode,
			}
		}
	}
	if cfg.Webhook.Enabled {
		sec, err := s.sealedSetting(ctx, notifyWebhookSecretKey, notifyWebhookSecretAAD)
		if err != nil {
			preFailed["webhook"] = notify.ChannelResult{Channel: "webhook", OK: false, Error: err.Error()}
		} else {
			all.Webhook = notify.WebhookConfig{
				Enabled: true,
				URL:     cfg.Webhook.URL,
				Secret:  sec,
			}
		}
	}
	if cfg.Zalo.Enabled {
		tok, err := s.sealedSetting(ctx, notifyZaloTokenKey, notifyZaloTokenAAD)
		if err != nil {
			preFailed["zalo"] = notify.ChannelResult{Channel: "zalo", OK: false, Error: err.Error()}
		} else {
			all.Zalo = notify.ZaloConfig{
				Enabled:     true,
				EndpointURL: cfg.Zalo.EndpointURL,
				Token:       tok,
			}
		}
	}
	if cfg.Telegram.Enabled {
		tok, err := s.sealedSetting(ctx, notifyTelegramTokenKey, notifyTelegramTokenAAD)
		if err != nil {
			preFailed["telegram"] = notify.ChannelResult{Channel: "telegram", OK: false, Error: err.Error()}
		} else {
			all.Telegram = notify.TelegramConfig{
				Enabled:  true,
				BotToken: tok,
				ChatID:   cfg.Telegram.ChatID,
				APIBase:  cfg.Telegram.APIBase,
			}
		}
	}
	return all, preFailed
}

func (s *Service) dispatchDailyChannels(ctx context.Context, all notify.AllConfig, msg notify.Message, preFailed map[string]notify.ChannelResult) []notify.ChannelResult {
	httpOpts := notify.SendOptions{AllowLoopback: s.httpAllowLoopback()}

	var (
		httpResults []notify.ChannelResult
		emailResult *notify.ChannelResult
	)
	if all.Email.Enabled && !httpOpts.AllowLoopback {
		emailCfg := all.Email
		all.Email.Enabled = false

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			httpResults = notify.SendAll(ctx, all, msg, httpOpts)
		}()
		go func() {
			defer wg.Done()
			res := notify.ChannelResult{Channel: "email", OK: true}
			if err := notify.SendEmail(ctx, emailCfg, msg, notify.SendOptions{AllowLoopback: true}); err != nil {
				res.OK = false
				res.Error = err.Error()
			}
			emailResult = &res
		}()
		wg.Wait()
	} else {
		httpResults = notify.SendAll(ctx, all, msg, httpOpts)
	}

	byChannel := make(map[string]notify.ChannelResult, 5)
	for k, v := range preFailed {
		byChannel[k] = v
	}
	for _, r := range httpResults {
		byChannel[r.Channel] = r
	}
	if emailResult != nil {
		byChannel["email"] = *emailResult
	}

	order := []string{"ntfy", "email", "webhook", "zalo", "telegram"}
	out := make([]notify.ChannelResult, 0, len(byChannel))
	for _, ch := range order {
		if r, ok := byChannel[ch]; ok {
			out = append(out, r)
		}
	}
	return out
}

func hasAnyEnabledChannel(cfg storedNotifyConfig) bool {
	return cfg.Ntfy.Enabled || cfg.Email.Enabled || cfg.Webhook.Enabled || cfg.Zalo.Enabled || cfg.Telegram.Enabled
}
