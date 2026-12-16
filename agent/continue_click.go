//go:build windows

package main

import (
	"encoding/json"
	"strings"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
)

type continueConfigNode struct {
	Enabled   *bool `json:"enabled"`
	PreDelay  *int  `json:"pre_delay"`
	RateLimit *int  `json:"rate_limit"`
	MaxHit    *int  `json:"max_hit"`
	Timeout   *int  `json:"timeout"`
}

type continueClickOpts struct {
	enabled       bool
	delay         time.Duration
	retryInterval time.Duration
	maxRetry      int
	vanishTimeout time.Duration
}

func readContinueClickOpts(ctx *maa.Context) continueClickOpts {
	opts := continueClickOpts{
		enabled:       true,
		delay:         1000 * time.Millisecond,
		retryInterval: 250 * time.Millisecond,
		maxRetry:      6,
		vanishTimeout: 3000 * time.Millisecond,
	}
	raw, err := ctx.GetNodeJSON("Battle_Continue_Config")
	if err != nil || strings.TrimSpace(raw) == "" {
		return opts
	}
	var cfg continueConfigNode
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return opts
	}
	if cfg.Enabled != nil {
		opts.enabled = *cfg.Enabled
	}
	if cfg.PreDelay != nil && *cfg.PreDelay >= 0 {
		opts.delay = time.Duration(*cfg.PreDelay) * time.Millisecond
	}
	if cfg.RateLimit != nil && *cfg.RateLimit >= 80 {
		opts.retryInterval = time.Duration(*cfg.RateLimit) * time.Millisecond
	}
	if cfg.MaxHit != nil && *cfg.MaxHit > 0 {
		opts.maxRetry = *cfg.MaxHit
	}
	if cfg.Timeout != nil && *cfg.Timeout >= 500 {
		opts.vanishTimeout = time.Duration(*cfg.Timeout) * time.Millisecond
	}
	return opts
}

// clickContinueWithRetry waits for the configured delay, clicks the settlement "继续" button
// (TemplateMatch), and retries until the button vanishes or max retries / vanish timeout is reached.
func clickContinueWithRetry(ctx *maa.Context, tasker *maa.Tasker, ctrl *maa.Controller, logf func(string, ...any)) {
	opts := readContinueClickOpts(ctx)
	if !opts.enabled {
		return
	}
	if opts.delay > 0 {
		if !sleepInterruptible(tasker, opts.delay) {
			return
		}
	}

	start := time.Now()
	for attempt := 1; attempt <= opts.maxRetry; attempt++ {
		if tasker != nil && tasker.Stopping() {
			return
		}
		_, _ = ctx.RunTask("Battle_Coop_Auto_ClickContinue")

		if !sleepInterruptible(tasker, opts.retryInterval) {
			return
		}
		if time.Since(start) >= opts.vanishTimeout || ctrl == nil {
			break
		}
		if job, err := ctrl.PostScreencap(); err == nil && job != nil {
			job.Wait()
		}
		fresh, err := ctrl.CacheImage()
		if err != nil || fresh == nil {
			break
		}
		rec, err := ctx.RunRecognition("Battle_Coop_Auto_ClickContinue", fresh)
		if err != nil || rec == nil || !rec.Hit {
			if logf != nil && attempt > 1 {
				logf("[Continue] 「继续」按钮在第 %d 次点击后消失", attempt)
			}
			break
		}
	}
}
