//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
)

const (
	astralChainMaxBatch = 300
	astralChainMaxTotal = 3000
)

type AstralChainState struct {
	mu           sync.Mutex
	totalTarget  int
	remaining    int
	completed    int
	round        int
	currentBatch int
	claimPhase   string // "pre" | "mid" | "post"
}

func parseAstralTotalCount(raw string) int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return astralChainMaxBatch
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return astralChainMaxBatch
	}
	if n > astralChainMaxTotal {
		return astralChainMaxTotal
	}
	return n
}

func (s *AstralChainState) Init(total int) {
	if total < 1 {
		total = astralChainMaxBatch
	}
	if total > astralChainMaxTotal {
		total = astralChainMaxTotal
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.totalTarget = total
	s.remaining = total
	s.completed = 0
	s.round = 0
	s.currentBatch = 0
	s.claimPhase = "pre"
}

func (s *AstralChainState) NextBatch() (round, batch, remaining, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.totalTarget < 1 {
		s.totalTarget = astralChainMaxBatch
		s.remaining = astralChainMaxBatch
	}
	rem := s.remaining
	if rem < 1 {
		rem = 1
	}
	batch = rem
	if batch > astralChainMaxBatch {
		batch = astralChainMaxBatch
	}
	s.round++
	s.currentBatch = batch
	s.claimPhase = "post"
	return s.round, batch, s.remaining, s.totalTarget
}

func (s *AstralChainState) FinishRound(sessionCount int, goalCompleted, stoppedOutOfAP bool) (shouldContinue bool, doneTotal, remaining, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.totalTarget < 1 {
		s.totalTarget = astralChainMaxBatch
	}
	roundDone := sessionCount
	if goalCompleted && s.currentBatch > 0 {
		roundDone = s.currentBatch
	}
	if roundDone < 0 {
		roundDone = 0
	}
	s.completed += roundDone
	s.remaining -= roundDone
	if s.remaining < 0 {
		s.remaining = 0
	}
	if stoppedOutOfAP || s.remaining <= 0 || roundDone == 0 {
		s.claimPhase = "post"
		return false, s.completed, s.remaining, s.totalTarget
	}
	s.claimPhase = "mid"
	return true, s.completed, s.remaining, s.totalTarget
}

// ConsumeClaimPhase returns whether the claim flow should proceed to battle ("pre"/"mid")
// or finish the task ("post"), resetting the phase to "post" so any subsequent early abort
// always exits cleanly after final claiming.
func (s *AstralChainState) ConsumeClaimPhase() (goBattle bool, phase string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	phase = s.claimPhase
	if phase == "" {
		phase = "post"
	}
	s.claimPhase = "post"
	return phase == "pre" || phase == "mid", phase
}

type AstralChainPlanAction struct {
	state   *AstralChainState
	monitor *MonitorChainBattleAction
}

type astralChainPlanParam struct {
	Mode         string   `json:"mode"`
	Total        string   `json:"total"`
	RepeatNext   []string `json:"repeat_next"`
	ExitNext     []string `json:"exit_next"`
	ContinueNext []string `json:"continue_next"`
	FinishNext   []string `json:"finish_next"`
}

func (a *AstralChainPlanAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	var p astralChainPlanParam
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		_ = json.Unmarshal([]byte(arg.CustomActionParam), &p)
	}

	switch strings.TrimSpace(p.Mode) {
	case "init":
		total := parseAstralTotalCount(p.Total)
		a.state.Init(total)
		if total > astralChainMaxBatch {
			notifyMXU(ctx, fmt.Sprintf("🎯 星垣异闻连战计划：目标总计 %d 场（将按每轮最多 %d 场自动分批续刷，每轮间隔自动领奖）", total, astralChainMaxBatch))
		}
		return true

	case "apply_batch":
		round, batch, rem, total := a.state.NextBatch()
		batchStr := strconv.Itoa(batch)

		curVal := -1
		if ctrl := ctx.GetTasker().GetController(); ctrl != nil {
			helper := &SetSweepCountAction{}
			curVal = helper.readCurrentCount(ctx, ctrl, "Activity_Astral_ChainReadCount")
		}
		if curVal != batch {
			_, _ = ctx.RunTask("Activity_Astral_ChainFocusCount")
			_, _ = ctx.RunTask("Activity_Astral_ChainClearCount")
			_, _ = ctx.RunTask("Activity_Astral_ChainInputCount", map[string]any{
				"Activity_Astral_ChainInputCount": map[string]any{
					"action": map[string]any{
						"type": "InputText",
						"param": map[string]any{
							"input_text": batchStr,
						},
					},
				},
			})
		}
		if total > astralChainMaxBatch {
			notifyMXU(ctx, fmt.Sprintf("🎯 星垣异闻连战：第 %d 轮设定 %d 场（总目标 %d 场，本轮前剩余 %d 场）", round, batch, total, rem))
		}
		return true

	case "after_round":
		sessionCount, goalCompleted, stoppedOutOfAP := 0, false, false
		if a.monitor != nil {
			sessionCount, goalCompleted, stoppedOutOfAP = a.monitor.LastResult()
		}
		shouldContinue, doneTotal, rem, total := a.state.FinishRound(sessionCount, goalCompleted, stoppedOutOfAP)
		if stoppedOutOfAP {
			notifyMXU(ctx, fmt.Sprintf("⚠️ 星垣异闻连战：体力/补剂不足提前结束（累计完成 %d / %d 场）", doneTotal, total))
			if items := parseNextItems(p.ExitNext); len(items) > 0 {
				_ = ctx.OverrideNext(arg.CurrentTaskName, items)
			}
			return true
		}
		if shouldContinue {
			notifyMXU(ctx, fmt.Sprintf("🔁 星垣异闻连战：累计已完成 %d / %d 场（剩余 %d 场），准备领奖后开启下一轮…", doneTotal, total, rem))
			if items := parseNextItems(p.RepeatNext); len(items) > 0 {
				_ = ctx.OverrideNext(arg.CurrentTaskName, items)
			}
			return true
		}
		if total > astralChainMaxBatch {
			notifyMXU(ctx, fmt.Sprintf("✅ 星垣异闻连战：多轮连战结束（累计完成 %d / %d 场），准备回大厅领奖", doneTotal, total))
		}
		if items := parseNextItems(p.ExitNext); len(items) > 0 {
			_ = ctx.OverrideNext(arg.CurrentTaskName, items)
		}
		return true

	case "after_claim":
		goBattle, _ := a.state.ConsumeClaimPhase()
		if goBattle {
			if items := parseNextItems(p.ContinueNext); len(items) > 0 {
				_ = ctx.OverrideNext(arg.CurrentTaskName, items)
			}
		} else {
			if items := parseNextItems(p.FinishNext); len(items) > 0 {
				_ = ctx.OverrideNext(arg.CurrentTaskName, items)
			}
		}
		return true
	}

	return true
}
