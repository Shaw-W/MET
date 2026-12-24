//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	s.InitResume(total, 0)
}

func (s *AstralChainState) InitResume(total, resumeCompleted int) {
	if total < 1 {
		total = astralChainMaxBatch
	}
	if total > astralChainMaxTotal {
		total = astralChainMaxTotal
	}
	if resumeCompleted < 0 {
		resumeCompleted = 0
	}
	if resumeCompleted > total {
		resumeCompleted = total
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.totalTarget = total
	s.completed = resumeCompleted
	s.remaining = total - resumeCompleted
	s.round = 0
	s.currentBatch = 0
	s.claimPhase = "pre"
}

func (s *AstralChainState) Snapshot() (total, completed, remaining int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	total = s.totalTarget
	if total < 1 {
		total = astralChainMaxBatch
	}
	return total, s.completed, s.remaining
}

// RecordPartialProgress accounts for battles completed before an unexpected disconnect or freeze
// so resuming (either via relogin or PC restart) continues from the exact remaining battle count.
func (s *AstralChainState) RecordPartialProgress(sessionDelta int) (completed, remaining, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.totalTarget < 1 {
		s.totalTarget = astralChainMaxBatch
		s.remaining = astralChainMaxBatch
	}
	if sessionDelta > 0 {
		s.completed += sessionDelta
		s.remaining -= sessionDelta
		if s.remaining < 0 {
			s.remaining = 0
		}
	}
	if s.remaining > 0 {
		s.claimPhase = "mid"
	} else {
		s.claimPhase = "post"
	}
	return s.completed, s.remaining, s.totalTarget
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

func readNodeJSONMap(ctx *maa.Context, nodeName string) map[string]any {
	raw, err := ctx.GetNodeJSON(nodeName)
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil
	}
	return obj
}

func saveAstralResumeSnapshot(ctx *maa.Context, root string, state *AstralChainState) {
	if root == "" || state == nil || ctx == nil {
		return
	}
	total, completed, _ := state.Snapshot()
	override := map[string]any{
		"Activity_Astral_PlanInit": map[string]any{
			"action": map[string]any{
				"type": "Custom",
				"param": map[string]any{
					"custom_action": "AstralChainPlan",
					"custom_action_param": map[string]any{
						"mode":             "init",
						"total":            strconv.Itoa(total),
						"resume_completed": completed,
					},
				},
			},
		},
	}

	dispatchNodes := []string{
		"Activity_Astral_StepPreClaim",
		"Activity_Astral_StepBattle",
		"Activity_Astral_MidRound_Dispatch",
		"Activity_Astral_StepPostClaim",
		"Activity_Astral_Battle_RefillPopup",
		"Activity_Astral_ChainRetryDispatch",
		"Activity_Astral_ChainAPDispatch",
		"Battle_Core_Assist4_TeamElement",
		"Battle_Core_Assist4_TeamSlot",
		"Battle_Core_Assist4_SupportDispatch",
	}
	for _, n := range dispatchNodes {
		if nextList := readNodeNextList(ctx, n); len(nextList) > 0 {
			override[n] = map[string]any{"next": nextList}
		}
	}

	// Preserve selected stage recognition (AP30/AP20/AP10 or High HELL/HELL+).
	for _, n := range []string{"Activity_Astral_Battle_SelectStage", "Activity_Astral_High_SelectStage"} {
		if m := readNodeJSONMap(ctx, n); m != nil {
			if rec, ok := m["recognition"]; ok && rec != nil {
				override[n] = map[string]any{"recognition": rec}
			}
		}
	}

	// Preserve freeze timeout on Activity_Astral_ChainWaitEnd.
	if m := readNodeJSONMap(ctx, "Activity_Astral_ChainWaitEnd"); m != nil {
		if act, ok := m["action"]; ok && act != nil {
			override["Activity_Astral_ChainWaitEnd"] = map[string]any{"action": act}
		}
	}

	// Preserve ContinueClickTiming configuration.
	if m := readNodeJSONMap(ctx, "Battle_Continue_Config"); m != nil {
		cfg := map[string]any{}
		for _, k := range []string{"enabled", "pre_delay", "rate_limit", "max_hit", "timeout"} {
			if v, ok := m[k]; ok {
				cfg[k] = v
			}
		}
		if len(cfg) > 0 {
			override["Battle_Continue_Config"] = cfg
		}
	}

	data, err := json.Marshal(override)
	if err != nil {
		return
	}
	dir := filepath.Join(root, "debug")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "astral_resume.json"), data, 0o644)
}

type AstralChainPlanAction struct {
	root    string
	state   *AstralChainState
	monitor *MonitorChainBattleAction
}

type astralChainPlanParam struct {
	Mode            string   `json:"mode"`
	Total           string   `json:"total"`
	ResumeCompleted int      `json:"resume_completed"`
	RepeatNext      []string `json:"repeat_next"`
	ExitNext        []string `json:"exit_next"`
	ContinueNext    []string `json:"continue_next"`
	FinishNext      []string `json:"finish_next"`
}

func (a *AstralChainPlanAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	var p astralChainPlanParam
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		_ = json.Unmarshal([]byte(arg.CustomActionParam), &p)
	}

	switch strings.TrimSpace(p.Mode) {
	case "init":
		total := parseAstralTotalCount(p.Total)
		a.state.InitResume(total, p.ResumeCompleted)
		saveAstralResumeSnapshot(ctx, a.root, a.state)
		_, completed, rem := a.state.Snapshot()
		if completed > 0 {
			notifyMXU(ctx, fmt.Sprintf("🔄 星垣异闻续刷已恢复：此前已完成 %d / %d 场，继续剩余 %d 场", completed, total, rem))
		} else if total > astralChainMaxBatch {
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
		saveAstralResumeSnapshot(ctx, a.root, a.state)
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
		_, _, rem := a.state.Snapshot()
		if goBattle && rem > 0 {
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
