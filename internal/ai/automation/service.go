package automation

import (
	"context"
	"fmt"
	"time"

	aidocs "saopanel/internal/ai/docs"
)

// Service ties the config, survey and docs store together. Every run is
// read-only except for its own report row and last-run marker.
type Service struct {
	Config   *Store
	Docs     *aidocs.Store
	Survey   Surveyor
	Notifier Notifier
	Now      func() time.Time
}

// Run executes one inspection and stores it as a completed board item.
func (s *Service) Run(ctx context.Context) (RunResult, error) {
	if s == nil || s.Config == nil || s.Docs == nil || s.Survey == nil {
		return RunResult{}, fmt.Errorf("ai automation is not wired")
	}
	cfg, err := s.Config.Get(ctx)
	if err != nil {
		return RunResult{}, err
	}
	report, err := s.Survey.Survey(ctx)
	if err != nil {
		return RunResult{}, err
	}
	doc, err := s.Docs.Create(ctx, aidocs.CreateInput{
		Title:  "每日巡检 " + report.GeneratedAt.In(loc(s)).Format("2006-01-02 15:04"),
		Goal:   "只读采集健康、节点、站点、数据库、安全与备份状态；不执行修复。",
		Status: aidocs.Done,
		Step: &aidocs.Step{
			Title: "采集巡检报告", Result: report.Text(),
		},
	})
	if err != nil {
		return RunResult{}, err
	}
	result := RunResult{Report: report, DocID: doc.ID}
	if s.Notifier != nil {
		delivery, notifyErr := s.Notifier.Notify(ctx, report, cfg.ChannelIDs)
		result.Delivery = delivery
		if notifyErr != nil {
			result.Delivery.Errors = append(result.Delivery.Errors, notifyErr.Error())
		}
	}
	if err := s.Config.MarkRun(ctx, s.now().UTC().UnixMilli(), doc.ID); err != nil {
		return result, err
	}
	return result, nil
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func loc(s *Service) *time.Location {
	if s != nil && s.Now != nil {
		return s.Now().Location()
	}
	return time.Local
}
