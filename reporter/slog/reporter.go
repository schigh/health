// Package slog reports health checks through the standard library's log/slog.
package slog

import (
	"context"
	"log/slog"

	"github.com/schigh/health/v2"
	"github.com/schigh/health/v2/internal/syncmap"
)

var _ health.Reporter = (*Reporter)(nil)

// Reporter logs a snapshot of the latest checks on each update.
// The zero value uses slog.Default.
type Reporter struct {
	logger *slog.Logger
	checks syncmap.Map[string, slog.Value]
}

// Option configures a Reporter.
type Option func(*Reporter)

// WithLogger selects the logger used for health reports.
func WithLogger(logger *slog.Logger) Option {
	return func(r *Reporter) { r.logger = logger }
}

// New creates a structured logging reporter.
func New(opts ...Option) *Reporter {
	r := &Reporter{}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

func (r *Reporter) log(ctx context.Context, attr slog.Attr) {
	logger := r.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.LogAttrs(ctx, slog.LevelInfo, "health", attr)
}

// Run and Stop are no-ops because reporting is synchronous.
func (r *Reporter) Run(context.Context) error  { return nil }
func (r *Reporter) Stop(context.Context) error { return nil }

func (r *Reporter) SetLiveness(ctx context.Context, live bool) {
	r.log(ctx, slog.Bool("liveness", live))
}

func (r *Reporter) SetReadiness(ctx context.Context, ready bool) {
	r.log(ctx, slog.Bool("readiness", ready))
}

func (r *Reporter) SetStartup(ctx context.Context, started bool) {
	r.log(ctx, slog.Bool("startup", started))
}

// UpdateHealthChecks merges partial updates from the manager and logs all known checks.
func (r *Reporter) UpdateHealthChecks(ctx context.Context, results map[string]*health.CheckResult) {
	updates := make(map[string]slog.Value, len(results))
	for name, result := range results {
		if result == nil {
			continue
		}
		attrs := []slog.Attr{
			slog.Bool("healthy", result.Status == health.StatusHealthy || result.Status == health.StatusDegraded),
			slog.String("status", result.Status.String()),
			slog.Bool("affects_liveness", result.AffectsLiveness),
			slog.Bool("affects_readiness", result.AffectsReadiness),
			slog.Bool("affects_startup", result.AffectsStartup),
		}
		if result.Error != nil {
			attrs = append(attrs, slog.String("error", result.Error.Error()))
			if !result.ErrorSince.IsZero() {
				attrs = append(attrs, slog.Time("error_since", result.ErrorSince))
			}
		}
		if name == "" {
			// slog inlines groups with empty keys. Keep the check under its original name.
			fields := make(map[string]any, len(attrs))
			for _, attr := range attrs {
				fields[attr.Key] = attr.Value.Any()
			}
			updates[name] = slog.AnyValue(fields)
		} else {
			updates[name] = slog.GroupValue(attrs...)
		}
	}
	if len(updates) == 0 {
		return
	}
	r.checks.AbsorbMap(updates)
	checks := make([]slog.Attr, 0, r.checks.Size())
	r.checks.Each(func(name string, value slog.Value) bool {
		checks = append(checks, slog.Attr{Key: name, Value: value})
		return true
	})
	r.log(ctx, slog.Attr{Key: "checks", Value: slog.GroupValue(checks...)})
}
