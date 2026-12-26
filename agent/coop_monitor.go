//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
)

type coopMonitorParam struct {
	FreezeTimeoutMs int `json:"freeze_timeout_ms"`
	PollIntervalMs  int `json:"poll_interval_ms"`
	MaxDurationMs   int `json:"max_duration_ms"`
}

type ocrDetailJSON struct {
	All []struct {
		Text  string  `json:"text"`
		Score float64 `json:"score"`
	} `json:"all"`
}

type CoopAutoMonitorAction struct {
	root string
}

func (a *CoopAutoMonitorAction) saveDebugScreenshot(img image.Image, tag string) string {
	if img == nil {
		return ""
	}
	dir := filepath.Join(a.root, "debug", "coop_freeze")
	_ = os.MkdirAll(dir, 0o755)
	name := fmt.Sprintf("%s_%s.png", time.Now().Format("2006-01-02_15-04-05"), tag)
	fullPath := filepath.Join(dir, name)
	f, err := os.Create(fullPath)
	if err != nil {
		a.logf("保存异常截图失败 (%s): %v", fullPath, err)
		return ""
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		a.logf("编码异常截图失败 (%s): %v", fullPath, err)
		return ""
	}
	a.logf("已保存异常现场截图: %s", fullPath)
	return fullPath
}

func (a *CoopAutoMonitorAction) logf(format string, args ...any) {
	logDir := filepath.Join(a.root, "debug")
	_ = os.MkdirAll(logDir, 0o755)
	logPath := filepath.Join(logDir, "met_coop_watchdog.log")
	msg := fmt.Sprintf("[%s] [Agent] %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		_, _ = f.WriteString(msg)
		_ = f.Close()
	}
}

func notifyMXU(ctx *maa.Context, msg string) {
	_, _ = ctx.RunTask("Battle_Coop_Auto_Notify", map[string]any{
		"Battle_Coop_Auto_Notify": map[string]any{
			"focus": map[string]any{
				"Node.Action.Succeeded": msg,
			},
		},
	})
}

func joinOCRText(detailJSON string, minScore float64) string {
	if detailJSON == "" {
		return ""
	}
	var d ocrDetailJSON
	if err := json.Unmarshal([]byte(detailJSON), &d); err != nil {
		return ""
	}
	var parts []string
	for _, item := range d.All {
		t := strings.TrimSpace(item.Text)
		if t != "" && item.Score >= minScore {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

func isBattleHudText(text string) bool {
	return strings.Contains(text, "回合") || strings.Contains(text, "时间") || strings.Contains(text, ":")
}

type wipedConfigNode struct {
	Enabled *bool `json:"enabled"`
	Timeout *int  `json:"timeout"`
}

func readWipedWaitConfig(ctx *maa.Context) (enabled bool, wait time.Duration) {
	enabled = true
	wait = 10 * time.Minute
	raw, err := ctx.GetNodeJSON("Battle_Coop_Auto_WipedConfig")
	if err != nil || strings.TrimSpace(raw) == "" {
		return enabled, wait
	}
	var cfg wipedConfigNode
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return enabled, wait
	}
	if cfg.Enabled != nil && !*cfg.Enabled {
		return false, 0
	}
	if cfg.Timeout != nil {
		if *cfg.Timeout < 0 {
			return false, 0
		}
		wait = time.Duration(*cfg.Timeout) * time.Millisecond
	}
	return enabled, wait
}

func sleepInterruptible(tasker *maa.Tasker, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if tasker.Stopping() {
			return false
		}
		rem := time.Until(deadline)
		if rem > 500*time.Millisecond {
			rem = 500 * time.Millisecond
		}
		time.Sleep(rem)
	}
	return !tasker.Stopping()
}

func (a *CoopAutoMonitorAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	param := coopMonitorParam{
		FreezeTimeoutMs: 300000,
		PollIntervalMs:  2000,
		MaxDurationMs:   43200000,
	}
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		_ = json.Unmarshal([]byte(arg.CustomActionParam), &param)
	}
	if param.PollIntervalMs <= 0 {
		param.PollIntervalMs = 2000
	}
	if param.MaxDurationMs <= 0 {
		param.MaxDurationMs = 43200000
	}

	tasker := ctx.GetTasker()
	ctrl := tasker.GetController()
	if ctrl == nil {
		a.logf("错误: 无法获取 Controller 实例")
		return false
	}

	// Always start fresh from 0 on each run; count each completed battle on "战斗结算" rising edge.
	completed := 0
	inSettlement := false
	lobbyStreak := 0
	var wipedSince time.Time
	wipedAutoRetreat, wipedWait := readWipedWaitConfig(ctx)

	startMsg := "⚔️ 联机自动战斗开始看护（按「战斗结算」从 0 实时计数 + 软卡死监控）"
	a.logf("%s [wipedAutoRetreat=%v wipedWait=%v]", startMsg, wipedAutoRetreat, wipedWait)
	notifyMXU(ctx, startMsg)

	startTime := time.Now()
	lastProgressTime := time.Now()
	lastScanLogTime := time.Time{}
	lastHudText := ""
	hudVisible := false
	pollInterval := time.Duration(param.PollIntervalMs) * time.Millisecond
	freezeTimeout := time.Duration(param.FreezeTimeoutMs) * time.Millisecond
	maxDuration := time.Duration(param.MaxDurationMs) * time.Millisecond

	for {
		if tasker.Stopping() {
			a.logf("收到用户停止指令，退出联机看护（本次已完成 %d 场）。", completed)
			return true
		}
		if time.Since(startTime) >= maxDuration {
			msg := fmt.Sprintf("⏱️ 联机自动战斗已达到最大看护时长，本次共完成 %d 场", completed)
			a.logf("%s", msg)
			notifyMXU(ctx, msg)
			_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_Stop"}})
			return true
		}

		job, err := ctrl.PostScreencap()
		if err != nil || job == nil {
			a.logf("截屏请求失败: %v", err)
			if !sleepInterruptible(tasker, pollInterval) {
				return true
			}
			continue
		}
		job.Wait()
		img, err := ctrl.CacheImage()
		if err != nil || img == nil {
			a.logf("获取截屏缓存失败: %v", err)
			if !sleepInterruptible(tasker, pollInterval) {
				return true
			}
			continue
		}

		// 1. Check normal finish dialog.
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_FinishedDialog", img); err == nil && rec != nil && rec.Hit {
			msg := fmt.Sprintf("✅ 联机自动战斗已结束，本次共完成 %d 场", completed)
			a.logf("%s", msg)
			notifyMXU(ctx, msg)
			_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{
				{Name: "Battle_Coop_Auto_FinishedDialog"},
				{Name: "Battle_Coop_Auto_Monitor"},
			})
			return true
		}

		// 2. Check dropped back to coop lobby (require 3 consecutive hits ~6s to ignore brief 1-2s inter-battle lobby flashes).
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_FinishedLobby", img); err == nil && rec != nil && rec.Hit {
			lobbyStreak++
			if lobbyStreak >= 3 {
				msg := fmt.Sprintf("🔄 检测到持续停留在联机大厅（本轮已完成 %d 场），检查是否进入下一轮", completed)
				a.logf("%s", msg)
				notifyMXU(ctx, msg)
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{
					{Name: "Battle_Coop_Auto_FinishedLobby"},
					{Name: "Battle_Coop_Auto_Monitor"},
				})
				return true
			}
		} else {
			lobbyStreak = 0
		}

		// 3. Check network disconnect.
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_NetworkDisconnect", img); err == nil && rec != nil && rec.Hit {
			a.saveDebugScreenshot(img, "network_disconnect")
			msg := fmt.Sprintf("⚠️ 检测到网络连接断开（本次已完成 %d 场），正在尝试重连续刷...", completed)
			a.logf("%s", msg)
			notifyMXU(ctx, msg)
			_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{
				{Name: "Battle_Coop_Auto_NetworkDisconnect"},
				{Name: "Battle_Coop_Auto_WaitRelogin"},
			})
			return true
		}

		// 3.5 Check "全员重伤" (all party wiped):
		// Wait for teammates to finish the boss (default 10 min, configurable via CoopWipedWaitTimeout).
		// Only after waiting wipedWait do we select right card "无力战斗，全员撤退" and confirm (never spend revive items).
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_AllWiped", img); err == nil && rec != nil && rec.Hit {
			lastProgressTime = time.Now()
			if wipedSince.IsZero() {
				wipedSince = time.Now()
				a.saveDebugScreenshot(img, "all_wiped")
				if !wipedAutoRetreat {
					msg := fmt.Sprintf("⚠️ 检测到「全员重伤」（已设为不自动撤退，等待队友或倒计时结束，本次已完成 %d 场）", completed)
					a.logf("%s", msg)
					notifyMXU(ctx, msg)
				} else if wipedWait > 0 {
					msg := fmt.Sprintf("⚠️ 检测到「全员重伤」，等待队友输出 %.0f 分钟后再撤退（本次已完成 %d 场）", wipedWait.Minutes(), completed)
					a.logf("%s", msg)
					notifyMXU(ctx, msg)
				}
			}
			if wipedAutoRetreat && time.Since(wipedSince) >= wipedWait {
				msg := fmt.Sprintf("⚠️ 「全员重伤」已等待 %.0f 分钟，自动选择「全员撤退」并继续看护（本次已完成 %d 场）", time.Since(wipedSince).Minutes(), completed)
				a.logf("%s", msg)
				notifyMXU(ctx, msg)
				_, _ = ctx.RunTask("Battle_Coop_Auto_AllWiped")
				wipedSince = time.Time{}
				lastProgressTime = time.Now()
				if !sleepInterruptible(tasker, 3*time.Second) {
					return true
				}
				continue
			}
		} else if !wipedSince.IsZero() {
			a.logf("[Scan] 「全员重伤」弹窗已消失（队友已击杀或已结算），取消撤退计时")
			wipedSince = time.Time{}
		}

		// 4. Rising-edge detection on "战斗结算" screen ([40, 5, 200, 55]).
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_Settlement", img); err == nil && rec != nil && rec.Hit {
			if !inSettlement {
				inSettlement = true
				completed++
				lastProgressTime = time.Now()
				stage := ""
				if stageRec, sErr := ctx.RunRecognition("Battle_Coop_Auto_StageName", img); sErr == nil && stageRec != nil {
					stage = joinOCRText(stageRec.DetailJson, 0.5)
				}
				var msg string
				if stage != "" {
					msg = fmt.Sprintf("⚔️ 联机连战：已完成第 %d 场（%s）", completed, stage)
				} else {
					msg = fmt.Sprintf("⚔️ 联机连战：已完成第 %d 场", completed)
				}
				a.logf("%s", msg)
				notifyMXU(ctx, msg)
			}
			// Auto-click "继续" button with configurable delay & vanish-verification retry.
			if cRec, cErr := ctx.RunRecognition("Battle_Coop_Auto_ClickContinue", img); cErr == nil && cRec != nil && cRec.Hit {
				clickContinueWithRetry(ctx, tasker, ctrl, a.logf)
			}
		} else {
			inSettlement = false
		}

		// 5. Progress & soft-lock detection:
		// Check top-left battle HUD ("回合 X 时间 MM:SS").
		// Healthy battles keep advancing the timer; UI-disappeared soft-locks (boss animating with no HUD),
		// frozen-turn soft-locks, or infinite LOADING screens fail to advance HUD text.
		hudText := ""
		rawHudText := ""
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_BattleHud", img); err == nil && rec != nil {
			rawHudText = joinOCRText(rec.DetailJson, 0.4)
			if isBattleHudText(rawHudText) {
				hudText = rawHudText
			}
		}
		nowHudVisible := hudText != ""
		if nowHudVisible != hudVisible {
			hudVisible = nowHudVisible
			if hudVisible {
				a.logf("[Scan] 检测到战斗 HUD 出现: hud=%q completed=%d", hudText, completed)
			} else {
				a.logf("[Scan] 战斗 HUD 消失: raw=%q lastHud=%q completed=%d", rawHudText, lastHudText, completed)
			}
		}
		if hudText != "" && hudText != lastHudText {
			lastHudText = hudText
			lastProgressTime = time.Now()
		}

		stalled := time.Since(lastProgressTime)
		logInterval := 30 * time.Second
		if stalled >= 30*time.Second {
			logInterval = 15 * time.Second
		}
		if lastScanLogTime.IsZero() || time.Since(lastScanLogTime) >= logInterval {
			lastScanLogTime = time.Now()
			a.logf("[Scan] completed=%d inSettlement=%v hud=%q raw=%q stalled=%.0fs/%.0fs",
				completed, inSettlement, hudText, rawHudText, stalled.Seconds(), freezeTimeout.Seconds())
		}

		if freezeTimeout > 0 && stalled >= freezeTimeout {
			shot := a.saveDebugScreenshot(img, "freeze")
			var msg string
			if hudText == "" {
				msg = fmt.Sprintf("⚠️ 连续 %.0f 分钟未检测到战斗 HUD / 进度推进（疑似无UI软卡死或加载卡住），触发自动强杀重启续刷（本次已完成 %d 场）", freezeTimeout.Minutes(), completed)
			} else {
				msg = fmt.Sprintf("⚠️ 战斗计时连续 %.0f 分钟无变化（%s），触发自动强杀重启续刷（本次已完成 %d 场）", freezeTimeout.Minutes(), hudText, completed)
			}
			a.logf("%s [hud=%q raw=%q shot=%s]", msg, hudText, rawHudText, shot)
			notifyMXU(ctx, msg)
			_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Battle_Coop_Auto_FreezeRecover"}})
			return true
		}

		if !sleepInterruptible(tasker, pollInterval) {
			return true
		}
	}
}

type SaveRewardSnapshotAction struct {
	root string
}

type snapshotParam struct {
	Tag string `json:"tag"`
}

func (a *SaveRewardSnapshotAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	tag := "reward"
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		var p snapshotParam
		if err := json.Unmarshal([]byte(arg.CustomActionParam), &p); err == nil && strings.TrimSpace(p.Tag) != "" {
			tag = strings.TrimSpace(p.Tag)
		}
	}
	ctrl := ctx.GetTasker().GetController()
	if ctrl == nil {
		return true
	}
	if job, err := ctrl.PostScreencap(); err == nil && job != nil {
		job.Wait()
	}
	img, err := ctrl.CacheImage()
	if err != nil || img == nil {
		return true
	}
	dir := filepath.Join(a.root, "debug", "rewards")
	_ = os.MkdirAll(dir, 0o755)
	name := fmt.Sprintf("%s_%s.png", time.Now().Format("2006-01-02_15-04-05"), tag)
	fullPath := filepath.Join(dir, name)
	if f, err := os.Create(fullPath); err == nil {
		_ = png.Encode(f, img)
		_ = f.Close()
		notifyMXU(ctx, fmt.Sprintf("📸 已留档扫荡产物截图：%s", name))
	}
	return true
}

type ReportBattleResultAction struct {
	mu     sync.Mutex
	counts map[string]int
	total  int
}

type reportBattleParam struct {
	Label string `json:"label"`
	Reset bool   `json:"reset"`
}

func normalizeStageKey(s string) string {
	s = strings.TrimSpace(s)
	replacer := strings.NewReplacer(
		" ", "",
		"\t", "",
		"\u3000", "",
		"•", "·",
		"・", "·",
		"．", "·",
		".", "·",
		"【", "[",
		"】", "]",
	)
	return replacer.Replace(s)
}

func (a *ReportBattleResultAction) recordAndNotify(ctx *maa.Context, label, stage string) {
	normStage := normalizeStageKey(stage)
	key := normStage
	if key == "" {
		key = normalizeStageKey(label)
	}
	a.mu.Lock()
	if a.counts == nil {
		a.counts = make(map[string]int)
	}
	a.counts[key]++
	stageCount := a.counts[key]
	a.total++
	totalCount := a.total
	a.mu.Unlock()

	var msg string
	if normStage != "" {
		msg = fmt.Sprintf("⚔️ %s：已完成第 %d 场（本次累计 %d 场）", normStage, stageCount, totalCount)
	} else {
		msg = fmt.Sprintf("⚔️ %s：已完成第 %d 场", label, stageCount)
	}
	notifyMXU(ctx, msg)
}

func (a *ReportBattleResultAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	p := reportBattleParam{Label: "战斗"}
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		_ = json.Unmarshal([]byte(arg.CustomActionParam), &p)
	}
	if strings.TrimSpace(p.Label) == "" {
		p.Label = "战斗"
	}

	if p.Reset {
		a.mu.Lock()
		a.counts = make(map[string]int)
		a.total = 0
		a.mu.Unlock()
		return true
	}

	stage := ""
	tasker := ctx.GetTasker()
	var ctrl *maa.Controller
	if tasker != nil {
		ctrl = tasker.GetController()
	}
	if ctrl != nil {
		if job, err := ctrl.PostScreencap(); err == nil && job != nil {
			job.Wait()
		}
		if img, err := ctrl.CacheImage(); err == nil && img != nil {
			if stageRec, sErr := ctx.RunRecognition("Battle_Coop_Auto_StageName", img); sErr == nil && stageRec != nil {
				stage = strings.TrimSpace(joinOCRText(stageRec.DetailJson, 0.5))
			}
		}
	}

	a.recordAndNotify(ctx, p.Label, stage)
	return true
}

type MonitorChainBattleAction struct {
	root               string
	reporter           *ReportBattleResultAction
	astralState        *AstralChainState
	mu                 sync.Mutex
	origNext           map[string][]maa.NextItem
	lastSessionCount   int
	lastGoalCompleted  bool
	lastStoppedOutOfAP bool
}

func (a *MonitorChainBattleAction) setLastResult(sessionCount int, goalCompleted, stoppedOutOfAP bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lastSessionCount = sessionCount
	a.lastGoalCompleted = goalCompleted
	a.lastStoppedOutOfAP = stoppedOutOfAP
}

func (a *MonitorChainBattleAction) LastResult() (sessionCount int, goalCompleted, stoppedOutOfAP bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastSessionCount, a.lastGoalCompleted, a.lastStoppedOutOfAP
}

type monitorChainParam struct {
	Label           string   `json:"label"`
	ReturnNode      string   `json:"return_node"`
	NormalNext      []string `json:"normal_next"`
	DisconnectNext  []string `json:"disconnect_next"`
	FreezeNext      []string `json:"freeze_next"`
	FreezeTimeoutMs int      `json:"freeze_timeout_ms"`
	TrackAstral     bool     `json:"track_astral"`
}

func (a *MonitorChainBattleAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	label := "涤魂之仪连战"
	returnNode := "Battle_SoulPurify_OneBattleDone"
	var p monitorChainParam
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		if err := json.Unmarshal([]byte(arg.CustomActionParam), &p); err == nil {
			if strings.TrimSpace(p.Label) != "" {
				label = strings.TrimSpace(p.Label)
			}
			if strings.TrimSpace(p.ReturnNode) != "" {
				returnNode = strings.TrimSpace(p.ReturnNode)
			}
		}
	}

	tasker := ctx.GetTasker()
	ctrl := tasker.GetController()
	if ctrl == nil {
		return false
	}

	var normalNext []maa.NextItem
	if len(p.NormalNext) > 0 {
		normalNext = parseNextItems(p.NormalNext)
	} else if p.TrackAstral {
		normalNext = []maa.NextItem{{Name: "Activity_Astral_Battle_NextRoundGate"}}
	} else {
		a.mu.Lock()
		if a.origNext == nil {
			a.origNext = make(map[string][]maa.NextItem)
		}
		if cached, ok := a.origNext[arg.CurrentTaskName]; ok {
			normalNext = cached
		} else if raw := readNodeNextList(ctx, arg.CurrentTaskName); len(raw) > 0 {
			normalNext = parseNextItems(raw)
			a.origNext[arg.CurrentTaskName] = normalNext
		}
		a.mu.Unlock()
	}

	freezeTimeout := time.Duration(p.FreezeTimeoutMs) * time.Millisecond
	if freezeTimeout > 0 {
		notifyMXU(ctx, fmt.Sprintf("⚔️ %s：系统连战已开始，实时监测每场结算与卡死看护（超时 %d 分钟自动重启续刷）…", label, int(freezeTimeout.Minutes())))
	} else {
		notifyMXU(ctx, fmt.Sprintf("⚔️ %s：系统连战已开始，实时监测每场结算…", label))
	}

	inSettlement := false
	var settlementSince time.Time
	chainTerminated := false
	goalCompleted := false
	stoppedOutOfAP := false
	sessionCount := 0
	lastProgressAt := time.Now()
	lastHudText := ""
	screencapFailStreak := 0
	lobbyNetErrStreak := 0
	a.setLastResult(0, false, false)

	persistPartial := func() {
		if p.TrackAstral && a.astralState != nil {
			a.astralState.RecordPartialProgress(sessionCount)
			saveAstralResumeSnapshot(ctx, a.root, a.astralState)
		}
	}

	for {
		if tasker.Stopping() {
			a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
			return true
		}

		if job, err := ctrl.PostScreencap(); err == nil && job != nil {
			job.Wait()
		}
		img, err := ctrl.CacheImage()
		if err != nil || img == nil {
			screencapFailStreak++
			if len(p.FreezeNext) > 0 && screencapFailStreak >= 10 {
				a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
				persistPartial()
				notifyMXU(ctx, fmt.Sprintf("🚨 %s：连续截屏失败（游戏窗口可能已关闭/崩溃），触发自动重启续刷！", label))
				_ = ctx.OverrideNext(arg.CurrentTaskName, parseNextItems(p.FreezeNext))
				return true
			}
			if !sleepInterruptible(tasker, 2*time.Second) {
				a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
				return true
			}
			continue
		}
		screencapFailStreak = 0

		// 0a. Server maintenance popup -> stop cleanly without restarting.
		if rec, err := ctx.RunRecognition("Common_ServerMaintenance", img); err == nil && rec != nil && rec.Hit {
			a.setLastResult(sessionCount, goalCompleted, true)
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：检测到服务器维护提示，已自动停止任务", label))
			_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_Stop"}})
			return true
		}

		// 0b. Network disconnect / daily reset relogin popup -> immediately handle relogin & resume!
		if len(p.DisconnectNext) > 0 {
			if rec, err := ctx.RunRecognition("Battle_Coop_Auto_NetworkDisconnect", img); err == nil && rec != nil && rec.Hit {
				a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
				saveOutlierFreezeShot(a.root, img, "chain_network_disconnect")
				persistPartial()
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：检测到网络断开/重新登录弹窗（本轮已完成 %d 场），正在自动重登并续刷…", label, sessionCount))
				_ = ctx.OverrideNext(arg.CurrentTaskName, parseNextItems(p.DisconnectNext))
				return true
			}
		}

		// 0c. Pixel lobby top-left network error ("连接失败，请检查网络设置") -> restart & resume without waiting full freezeTimeout.
		if p.TrackAstral && len(p.FreezeNext) > 0 {
			if rec, err := ctx.RunRecognition("Activity_Astral_LobbyNetworkError", img); err == nil && rec != nil && rec.Hit {
				lobbyNetErrStreak++
				if lobbyNetErrStreak >= 3 {
					a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
					saveOutlierFreezeShot(a.root, img, "chain_lobby_network_error")
					persistPartial()
					notifyMXU(ctx, fmt.Sprintf("🚨 %s：检测到星垣异闻大厅网络异常（连接失败），立即触发重启续刷（本轮已完成 %d 场）！", label, sessionCount))
					_ = ctx.OverrideNext(arg.CurrentTaskName, parseNextItems(p.FreezeNext))
					return true
				}
				if !sleepInterruptible(tasker, 2*time.Second) {
					a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
					return true
				}
				continue
			} else {
				lobbyNetErrStreak = 0
			}
		}

		// 1. Returned to stage page -> chain finished!
		if rec, err := ctx.RunRecognition(returnNode, img); err == nil && rec != nil && rec.Hit {
			a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
			if len(normalNext) > 0 {
				_ = ctx.OverrideNext(arg.CurrentTaskName, normalNext)
			}
			notifyMXU(ctx, fmt.Sprintf("✅ %s：系统连战已结束（本轮共完成 %d 场），继续后续流程", label, sessionCount))
			return true
		}

		// 2a. Out-of-AP "回复AP" popup -> close it and mark chain terminated.
		if rec, err := ctx.RunRecognition("Battle_SoulPurify_VH_CloseRefillKeepGoing", img); err == nil && rec != nil && rec.Hit {
			if !chainTerminated {
				chainTerminated = true
				stoppedOutOfAP = true
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：检测到体力不足（回复AP弹窗），关闭并终止连战", label))
			}
			_, _ = ctx.RunTask("Battle_SoulPurify_VH_CloseRefillKeepGoing")
			if !sleepInterruptible(tasker, 1*time.Second) {
				a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
				return true
			}
			continue
		}

		// 2b. Chain goal completed modal ("已完成连战设置目标" + "查看物资" + X) -> close X and mark terminated.
		if rec, err := ctx.RunRecognition("Battle_SoulPurify_VH_ChainGoalClose", img); err == nil && rec != nil && rec.Hit {
			if !chainTerminated {
				chainTerminated = true
				goalCompleted = true
				notifyMXU(ctx, fmt.Sprintf("✅ %s：已完成连战设置目标，正在关闭弹窗并返回", label))
			}
			_, _ = ctx.RunTask("Battle_SoulPurify_VH_ChainGoalClose")
			if !sleepInterruptible(tasker, 1*time.Second) {
				a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
				return true
			}
			continue
		}

		// 2c. Out-of-AP / chain-stopped text popup -> mark terminated and dismiss confirm/cancel.
		// NOTE: Never treat a bare "确定/确认" button (such as the "获得物资" loot preview modal)
		// as chain termination; only explicit termination modals (2a/2b/2c) or >=12s idle settlement
		// should terminate the chain.
		if rec, err := ctx.RunRecognition("Battle_SoulPurify_VH_ChainOutOfAP", img); err == nil && rec != nil && rec.Hit {
			if !chainTerminated {
				chainTerminated = true
				stoppedOutOfAP = true
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：检测到体力不足/连战终止提示，正在关闭弹窗并结束连战", label))
			}
			if cRec, cErr := ctx.RunRecognition("Battle_SoulPurify_VH_ChainEndConfirm", img); cErr == nil && cRec != nil && cRec.Hit {
				_, _ = ctx.RunTask("Battle_SoulPurify_VH_ChainEndConfirm")
			} else if cRec, cErr := ctx.RunRecognition("Common_ClickCancel", img); cErr == nil && cRec != nil && cRec.Hit {
				_, _ = ctx.RunTask("Common_ClickCancel")
			}
			if !sleepInterruptible(tasker, 1*time.Second) {
				return true
			}
			continue
		}

		// 3. Rising-edge settlement logging.
		// Never click 返回 during active chaining; only click 返回 once chain is terminated
		// or settlement has stayed on screen >= 12s without auto-advancing.
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_Settlement", img); err == nil && rec != nil && rec.Hit {
			if !inSettlement {
				inSettlement = true
				settlementSince = time.Now()
				lastProgressAt = time.Now()
				sessionCount++
				stage := ""
				if stageRec, sErr := ctx.RunRecognition("Battle_Coop_Auto_StageName", img); sErr == nil && stageRec != nil {
					stage = strings.TrimSpace(joinOCRText(stageRec.DetailJson, 0.5))
				}
				a.reporter.recordAndNotify(ctx, label, stage)
			}
			if !chainTerminated {
				checkImg := img
				if fresh, fErr := ctrl.CacheImage(); fErr == nil && fresh != nil {
					checkImg = fresh
				}
				if cRec, cErr := ctx.RunRecognition("Battle_Coop_Auto_ClickContinue", checkImg); cErr == nil && cRec != nil && cRec.Hit {
					clickContinueWithRetry(ctx, tasker, ctrl, nil)
					if !sleepInterruptible(tasker, 800*time.Millisecond) {
						return true
					}
					continue
				}
			}
			if chainTerminated || time.Since(settlementSince) >= 12*time.Second {
				if !chainTerminated {
					chainTerminated = true
					notifyMXU(ctx, fmt.Sprintf("✅ %s：结算页未继续自动连战，点击返回结束连战", label))
				}
				if rRec, rErr := ctx.RunRecognition("Battle_SoulPurify_ClickReturn", img); rErr == nil && rRec != nil && rRec.Hit {
					_, _ = ctx.RunTask("Battle_SoulPurify_ClickReturn", map[string]any{
						"Battle_SoulPurify_ClickReturn": map[string]any{
							"next": []string{},
						},
					})
					if !sleepInterruptible(tasker, 1500*time.Millisecond) {
						return true
					}
					continue
				}
			}
		} else {
			inSettlement = false
			settlementSince = time.Time{}
		}

		// 3b. If terminated and a blank-close overlay appears, dismiss it.
		if chainTerminated {
			if rec, err := ctx.RunRecognition("Common_ClickBlankClose", img); err == nil && rec != nil && rec.Hit {
				_, _ = ctx.RunTask("Common_ClickBlankClose")
			}
		}

		// 4. Keep auto-battle enabled if manual appears, and track live battle HUD progress for freeze watchdog.
		if !chainTerminated {
			if rec, err := ctx.RunRecognition("Battle_Core_EnableAuto", img); err == nil && rec != nil && rec.Hit {
				_, _ = ctx.RunTask("Battle_Core_EnableAuto")
			}
			if freezeTimeout > 0 {
				if hudRec, hErr := ctx.RunRecognition("Battle_Coop_Auto_BattleHud", img); hErr == nil && hudRec != nil {
					hudText := strings.TrimSpace(joinOCRText(hudRec.DetailJson, 0.5))
					if isBattleHudText(hudText) && hudText != lastHudText {
						lastHudText = hudText
						lastProgressAt = time.Now()
					}
				}
			}
		}

		// 5. Freeze watchdog: if no settlement or battle HUD progress for freezeTimeout, restart & resume.
		if freezeTimeout > 0 && len(p.FreezeNext) > 0 && time.Since(lastProgressAt) >= freezeTimeout {
			a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
			saveOutlierFreezeShot(a.root, img, "chain_freeze_timeout")
			persistPartial()
			notifyMXU(ctx, fmt.Sprintf("🚨 %s：已连续 %d 分钟无战斗进度更新（疑似卡死/黑屏），触发自动重启续刷！", label, int(time.Since(lastProgressAt).Minutes())))
			_ = ctx.OverrideNext(arg.CurrentTaskName, parseNextItems(p.FreezeNext))
			return true
		}

		if !sleepInterruptible(tasker, 2*time.Second) {
			a.setLastResult(sessionCount, goalCompleted, stoppedOutOfAP)
			return true
		}
	}
}

type LogAPRefillAction struct{}

type logAPRefillParam struct {
	Stage string `json:"stage"`
	Item  string `json:"item"`
}

func extractDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (a *LogAPRefillAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	p := logAPRefillParam{Item: "活力补剂 ×1"}
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		_ = json.Unmarshal([]byte(arg.CustomActionParam), &p)
	}
	if strings.TrimSpace(p.Item) == "" {
		p.Item = "活力补剂 ×1"
	}

	beforeAP := ""
	afterAP := ""
	if ctrl := ctx.GetTasker().GetController(); ctrl != nil {
		if job, err := ctrl.PostScreencap(); err == nil && job != nil {
			job.Wait()
		}
		if img, err := ctrl.CacheImage(); err == nil && img != nil {
			if rec, err := ctx.RunRecognition("Battle_SoulPurify_AP_Before", img); err == nil && rec != nil {
				beforeAP = extractDigits(joinOCRText(rec.DetailJson, 0.4))
			}
			if rec, err := ctx.RunRecognition("Battle_SoulPurify_AP_After", img); err == nil && rec != nil {
				afterAP = extractDigits(joinOCRText(rec.DetailJson, 0.4))
			}
		}
	}

	prefix := "🔋 自动补体"
	if strings.TrimSpace(p.Stage) != "" {
		prefix = fmt.Sprintf("🔋 自动补体（%s）", strings.TrimSpace(p.Stage))
	}
	var msg string
	if beforeAP != "" && afterAP != "" {
		msg = fmt.Sprintf("%s：AP %s -> %s，使用了 %s", prefix, beforeAP, afterAP, p.Item)
	} else {
		msg = fmt.Sprintf("%s：使用了 %s", prefix, p.Item)
	}
	notifyMXU(ctx, msg)
	return true
}

type SetSweepCountAction struct{}

type setSweepCountParam struct {
	Target  string `json:"target"`
	NumNode string `json:"num_node"`
}

func (a *SetSweepCountAction) readCurrentCount(ctx *maa.Context, ctrl *maa.Controller, numNode string) int {
	if job, err := ctrl.PostScreencap(); err == nil && job != nil {
		job.Wait()
	}
	img, err := ctrl.CacheImage()
	if err != nil || img == nil {
		return -1
	}
	rec, err := ctx.RunRecognition(numNode, img)
	if err != nil || rec == nil {
		return -1
	}
	raw := strings.TrimSpace(joinOCRText(rec.DetailJson, 0.3))
	digits := make([]rune, 0, len(raw))
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			digits = append(digits, r)
		}
	}
	if len(digits) == 0 {
		return -1
	}
	n, err := strconv.Atoi(string(digits))
	if err != nil {
		return -1
	}
	return n
}

func (a *SetSweepCountAction) clickPoint(ctrl *maa.Controller, x, y int32) {
	if job, err := ctrl.PostClick(x, y); err == nil && job != nil {
		job.Wait()
	}
}

func (a *SetSweepCountAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	p := setSweepCountParam{Target: "1", NumNode: "Battle_Ziwei_SweepCurrentNum"}
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		_ = json.Unmarshal([]byte(arg.CustomActionParam), &p)
	}
	if strings.TrimSpace(p.NumNode) == "" {
		p.NumNode = "Battle_Ziwei_SweepCurrentNum"
	}
	target, err := strconv.Atoi(strings.TrimSpace(p.Target))
	if err != nil || target < 1 {
		target = 1
	}
	if target > 60 {
		target = 60
	}

	tasker := ctx.GetTasker()
	ctrl := tasker.GetController()
	if ctrl == nil {
		return false
	}

	// 720p sweep modal button centers: MIN (469,340), - (558,340), + (719,340)
	const (
		minX, minY     int32 = 469, 340
		minusX, minusY int32 = 558, 340
		plusX, plusY   int32 = 719, 340
	)

	cur := a.readCurrentCount(ctx, ctrl, p.NumNode)
	if cur > 0 && cur <= target {
		notifyMXU(ctx, fmt.Sprintf("🎯 扫荡次数：目标 %d 次，当前最大可扫 %d 次，按最大次数扫荡", target, cur))
		return true
	}

	if cur <= 0 || (target-1) <= (cur-target) {
		// Faster from MIN
		a.clickPoint(ctrl, minX, minY)
		if !sleepInterruptible(tasker, 150*time.Millisecond) {
			return true
		}
		for i := 1; i < target; i++ {
			if tasker.Stopping() {
				return true
			}
			a.clickPoint(ctrl, plusX, plusY)
			if !sleepInterruptible(tasker, 70*time.Millisecond) {
				return true
			}
		}
	} else {
		// Faster stepping down from current MAX
		steps := cur - target
		for i := 0; i < steps; i++ {
			if tasker.Stopping() {
				return true
			}
			a.clickPoint(ctrl, minusX, minusY)
			if !sleepInterruptible(tasker, 70*time.Millisecond) {
				return true
			}
		}
	}

	// Fine-tune up to 5 times in case a click was dropped
	for retry := 0; retry < 5; retry++ {
		if !sleepInterruptible(tasker, 150*time.Millisecond) {
			return true
		}
		now := a.readCurrentCount(ctx, ctrl, p.NumNode)
		if now <= 0 || now == target {
			break
		}
		if now < target {
			a.clickPoint(ctrl, plusX, plusY)
		} else {
			a.clickPoint(ctrl, minusX, minusY)
		}
	}

	finalVal := a.readCurrentCount(ctx, ctrl, p.NumNode)
	if finalVal > 0 {
		notifyMXU(ctx, fmt.Sprintf("🎯 扫荡次数：已调整为 %d 次（目标 %d 次）", finalVal, target))
	} else {
		notifyMXU(ctx, fmt.Sprintf("🎯 扫荡次数：已按目标 %d 次调整完成", target))
	}
	return true
}

type LogSweepCountAction struct{}

type logSweepParam struct {
	Label   string `json:"label"`
	NumNode string `json:"num_node"`
}

func (a *LogSweepCountAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	p := logSweepParam{Label: "紫微星垣扫荡", NumNode: "Battle_Ziwei_SweepCurrentNum"}
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		_ = json.Unmarshal([]byte(arg.CustomActionParam), &p)
	}
	if strings.TrimSpace(p.Label) == "" {
		p.Label = "紫微星垣扫荡"
	}
	if strings.TrimSpace(p.NumNode) == "" {
		p.NumNode = "Battle_Ziwei_SweepCurrentNum"
	}
	ctrl := ctx.GetTasker().GetController()
	if ctrl == nil {
		return true
	}
	helper := &SetSweepCountAction{}
	n := helper.readCurrentCount(ctx, ctrl, p.NumNode)
	if n > 0 {
		notifyMXU(ctx, fmt.Sprintf("⚡ %s：确认扫荡 %d 次", p.Label, n))
	} else {
		notifyMXU(ctx, fmt.Sprintf("⚡ %s：确认执行扫荡", p.Label))
	}
	return true
}

type ZiweiSweepState struct {
	mu         sync.Mutex
	clickNode  string
	target     int
	refillMode string
	label      string
}

type ConfigZiweiSweepAction struct {
	state *ZiweiSweepState
}

type configZiweiSweepParam struct {
	ClickNode  string `json:"click_node"`
	Target     string `json:"target"`
	RefillMode string `json:"refill_mode"`
	Label      string `json:"label"`
}

func (a *ConfigZiweiSweepAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	if strings.TrimSpace(arg.CustomActionParam) == "" {
		return true
	}
	var p configZiweiSweepParam
	if err := json.Unmarshal([]byte(arg.CustomActionParam), &p); err != nil {
		return true
	}
	a.state.mu.Lock()
	defer a.state.mu.Unlock()
	if strings.TrimSpace(p.ClickNode) != "" {
		a.state.clickNode = strings.TrimSpace(p.ClickNode)
	}
	if strings.TrimSpace(p.Target) != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(p.Target)); err == nil && n >= 0 {
			a.state.target = n
		}
	}
	if strings.TrimSpace(p.RefillMode) != "" {
		a.state.refillMode = strings.TrimSpace(p.RefillMode)
	}
	if strings.TrimSpace(p.Label) != "" {
		a.state.label = strings.TrimSpace(p.Label)
	}
	return true
}

type RunZiweiSweepLoopAction struct {
	state *ZiweiSweepState
}

func (a *RunZiweiSweepLoopAction) captureImage(ctrl *maa.Controller) image.Image {
	if job, err := ctrl.PostScreencap(); err == nil && job != nil {
		job.Wait()
	}
	img, err := ctrl.CacheImage()
	if err != nil {
		return nil
	}
	return img
}

func readAPModalValues(ctx *maa.Context, img image.Image) (beforeAP, afterAP int) {
	beforeAP, afterAP = -1, -1
	if img == nil {
		return
	}
	if rec, err := ctx.RunRecognition("Battle_SoulPurify_AP_Before", img); err == nil && rec != nil {
		if d := extractDigits(joinOCRText(rec.DetailJson, 0.35)); d != "" {
			if n, convErr := strconv.Atoi(d); convErr == nil {
				beforeAP = n
			}
		}
	}
	if rec, err := ctx.RunRecognition("Battle_SoulPurify_AP_After", img); err == nil && rec != nil {
		if d := extractDigits(joinOCRText(rec.DetailJson, 0.35)); d != "" {
			if n, convErr := strconv.Atoi(d); convErr == nil {
				afterAP = n
			}
		}
	}
	return
}

// refillAPOnceDynamic handles both 2-bottle (left Big +100 AP, right Small +50 AP) and 1-bottle centered
// layouts in the "回复AP" modal, strictly enforcing mode ("BothPotions", "SmallPotion", "BigPotion").
func refillAPOnceDynamic(ctx *maa.Context, tasker *maa.Tasker, ctrl *maa.Controller, mode, stage string) bool {
	img := captureFrame(ctrl)
	if img == nil {
		return false
	}

	beforeAP, afterAP := readAPModalValues(ctx, img)
	rawSlots, sawZeroOnly := detectBPBottleSlots(ctx, img)
	if sawZeroOnly {
		notifyMXU(ctx, fmt.Sprintf("⚠️ %s：大小活力补剂库存均为 0，停止补体", stage))
		_, _ = ctx.RunTask("Battle_Ziwei_SweepRefillCloseOnly")
		return false
	}

	var bigSlot, smallSlot *bpBottleSlot
	switch len(rawSlots) {
	case 2:
		rawSlots[0].stepBP = 100
		rawSlots[0].kind = "大包活力补剂"
		rawSlots[1].stepBP = 50
		rawSlots[1].kind = "小支活力补剂"
		bigSlot = &rawSlots[0]
		smallSlot = &rawSlots[1]
	case 1:
		// Single centered bottle: distinguish +100 AP (Big) vs +50 AP (Small) from initial pre-selected delta.
		if beforeAP >= 0 && afterAP > beforeAP && (afterAP-beforeAP) < 75 {
			rawSlots[0].stepBP = 50
			rawSlots[0].kind = "小支活力补剂"
			smallSlot = &rawSlots[0]
		} else {
			rawSlots[0].stepBP = 100
			rawSlots[0].kind = "大包活力补剂"
			bigSlot = &rawSlots[0]
		}
	default:
		// Fallback to calibrated dual layout when OCR misses stock numbers.
		b := bpBottleSlot{centerX: 578, iconY: 282, minusX: 614, minusY: 250, stock: 1, stepBP: 100, kind: "大包活力补剂"}
		s := bpBottleSlot{centerX: 701, iconY: 282, minusX: 737, minusY: 250, stock: 1, stepBP: 50, kind: "小支活力补剂"}
		bigSlot = &b
		smallSlot = &s
	}

	var chosen *bpBottleSlot
	var deselect *bpBottleSlot
	switch mode {
	case "BothPotions":
		if smallSlot != nil {
			chosen = smallSlot
			deselect = bigSlot
		} else if bigSlot != nil {
			chosen = bigSlot
		}
	case "SmallPotion":
		if smallSlot == nil {
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：未检测到小支活力补剂（+50 AP），停止补体", stage))
			_, _ = ctx.RunTask("Battle_Ziwei_SweepRefillCloseOnly")
			return false
		}
		chosen = smallSlot
		deselect = bigSlot
	case "BigPotion":
		if bigSlot == nil {
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：未检测到大包活力补剂（+100 AP），停止补体", stage))
			_, _ = ctx.RunTask("Battle_Ziwei_SweepRefillCloseOnly")
			return false
		}
		chosen = bigSlot
		deselect = smallSlot
	default:
		_, _ = ctx.RunTask("Battle_Ziwei_SweepRefillCloseOnly")
		return false
	}

	if chosen == nil {
		notifyMXU(ctx, fmt.Sprintf("⚠️ %s：无可用活力补剂，停止补体", stage))
		_, _ = ctx.RunTask("Battle_Ziwei_SweepRefillCloseOnly")
		return false
	}

	// If another bottle type is currently pre-selected, deselect it first and select 1 of the chosen bottle.
	if deselect != nil && hasBPMinusBadge(img, deselect.centerX) {
		clickXY(ctrl, deselect.minusX, deselect.minusY)
		if !sleepInterruptible(tasker, 350*time.Millisecond) {
			return false
		}
		clickXY(ctrl, chosen.centerX, chosen.iconY)
		if !sleepInterruptible(tasker, 350*time.Millisecond) {
			return false
		}
		if imgSel := captureFrame(ctrl); imgSel != nil {
			beforeAP, afterAP = readAPModalValues(ctx, imgSel)
		}
	} else if !hasBPMinusBadge(img, chosen.centerX) {
		clickXY(ctrl, chosen.centerX, chosen.iconY)
		if !sleepInterruptible(tasker, 350*time.Millisecond) {
			return false
		}
		if imgSel := captureFrame(ctrl); imgSel != nil {
			beforeAP, afterAP = readAPModalValues(ctx, imgSel)
		}
	}

	prefix := "🔋 自动补体"
	if strings.TrimSpace(stage) != "" {
		prefix = fmt.Sprintf("🔋 自动补体（%s）", strings.TrimSpace(stage))
	}
	if beforeAP >= 0 && afterAP > beforeAP {
		notifyMXU(ctx, fmt.Sprintf("%s：AP %d -> %d，使用了 %s ×1", prefix, beforeAP, afterAP, chosen.kind))
	} else {
		notifyMXU(ctx, fmt.Sprintf("%s：使用了 %s ×1", prefix, chosen.kind))
	}

	_, _ = ctx.RunTask("Battle_Ziwei_SweepRefillConfirmOnly")
	if !sleepInterruptible(tasker, 750*time.Millisecond) {
		return false
	}

	for i := 0; i < 4; i++ {
		if tasker.Stopping() {
			return false
		}
		img2 := captureFrame(ctrl)
		if img2 == nil {
			break
		}
		if rec, err := ctx.RunRecognition("Common_ClickBlankClose", img2); err == nil && rec != nil && rec.Hit {
			_, _ = ctx.RunTask("Common_ClickBlankClose")
			if !sleepInterruptible(tasker, 450*time.Millisecond) {
				return false
			}
			continue
		}
		if rec, err := ctx.RunRecognition("Battle_SoulPurify_VH_CloseRefillKeepGoing", img2); err == nil && rec != nil && rec.Hit {
			_, _ = ctx.RunTask("Battle_SoulPurify_VH_CloseRefillKeepGoing")
			if !sleepInterruptible(tasker, 450*time.Millisecond) {
				return false
			}
			continue
		}
		break
	}
	return true
}

type RefillAPOnceAction struct{}

type refillAPOnceParam struct {
	Mode     string `json:"mode"`
	Stage    string `json:"stage"`
	OkNext   string `json:"ok_next"`
	FailNext string `json:"fail_next"`
}

func (a *RefillAPOnceAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	p := refillAPOnceParam{Mode: "BothPotions", Stage: "自动补体"}
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		_ = json.Unmarshal([]byte(arg.CustomActionParam), &p)
	}
	tasker := ctx.GetTasker()
	ctrl := tasker.GetController()
	if ctrl == nil {
		return false
	}
	ok := refillAPOnceDynamic(ctx, tasker, ctrl, p.Mode, p.Stage)
	if ok && strings.TrimSpace(p.OkNext) != "" {
		_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: strings.TrimSpace(p.OkNext)}})
	} else if !ok && strings.TrimSpace(p.FailNext) != "" {
		_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: strings.TrimSpace(p.FailNext)}})
	}
	return true
}

func (a *RunZiweiSweepLoopAction) tryRefillOnce(ctx *maa.Context, tasker *maa.Tasker, ctrl *maa.Controller, mode, label string) bool {
	return refillAPOnceDynamic(ctx, tasker, ctrl, mode, label)
}

func (a *RunZiweiSweepLoopAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	a.state.mu.Lock()
	clickNode := a.state.clickNode
	target := a.state.target
	refillMode := a.state.refillMode
	label := a.state.label
	a.state.mu.Unlock()

	if clickNode == "" {
		clickNode = "Battle_Ziwei_Stage6_ClickSweepOnly"
	}
	if refillMode == "" {
		refillMode = "Disabled"
	}
	if label == "" {
		label = "紫微星垣扫荡"
	}

	tasker := ctx.GetTasker()
	ctrl := tasker.GetController()
	if ctrl == nil {
		return false
	}

	helper := &SetSweepCountAction{}
	const (
		minX, minY     int32 = 469, 340
		minusX, minusY int32 = 558, 340
		plusX, plusY   int32 = 719, 340
	)

	totalDone := 0
	round := 0
	refillsUsed := 0
	const maxRefillsPerRun = 50

	for {
		if tasker.Stopping() {
			return true
		}
		if target > 0 && totalDone >= target {
			notifyMXU(ctx, fmt.Sprintf("✅ %s完成：已达成目标，共扫荡 %d / %d 次", label, totalDone, target))
			return true
		}

		// Step A: Click target stage sweep button
		_, _ = ctx.RunTask(clickNode)
		if !sleepInterruptible(tasker, 750*time.Millisecond) {
			return true
		}

		img := a.captureImage(ctrl)
		if img == nil {
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：截图失败，本轮共扫荡 %d 次", label, totalDone))
			return true
		}

		// Step B: Out-of-AP "回复AP" popup
		if rec, rErr := ctx.RunRecognition("Battle_Ziwei_SweepRefillPopup", img); rErr == nil && rec != nil && rec.Hit {
			if refillMode == "Disabled" {
				_, _ = ctx.RunTask("Battle_Ziwei_SweepRefillCloseOnly")
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：体力不足（未开启自动补体），本轮共扫荡 %d 次", label, totalDone))
				return true
			}
			// In "Clear current AP" mode (target == 0), stop once current AP is exhausted (allow at most 1 opening refill if 0 done)
			if target == 0 && totalDone > 0 {
				_, _ = ctx.RunTask("Battle_Ziwei_SweepRefillCloseOnly")
				notifyMXU(ctx, fmt.Sprintf("✅ %s完成：当前体力已清空，共扫荡 %d 次", label, totalDone))
				return true
			}
			if refillsUsed >= maxRefillsPerRun {
				_, _ = ctx.RunTask("Battle_Ziwei_SweepRefillCloseOnly")
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：已达到单次任务补体上限（%d 次），本轮共扫荡 %d 次", label, maxRefillsPerRun, totalDone))
				return true
			}
			if !a.tryRefillOnce(ctx, tasker, ctrl, refillMode, label) {
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：无法继续补体，本轮共扫荡 %d 次", label, totalDone))
				return true
			}
			refillsUsed++
			continue
		}

		// Step C: "请选择扫荡次数" popup
		if rec, rErr := ctx.RunRecognition("Battle_Ziwei_SweepPopup", img); rErr != nil || rec == nil || !rec.Hit {
			_, _ = ctx.RunTask(clickNode)
			if !sleepInterruptible(tasker, 800*time.Millisecond) {
				return true
			}
			img = a.captureImage(ctrl)
			if img == nil {
				return true
			}
			if rec2, rErr2 := ctx.RunRecognition("Battle_Ziwei_SweepRefillPopup", img); rErr2 == nil && rec2 != nil && rec2.Hit {
				continue
			}
			if rec2, rErr2 := ctx.RunRecognition("Battle_Ziwei_SweepPopup", img); rErr2 != nil || rec2 == nil || !rec2.Hit {
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：未检测到扫荡弹窗（可能探险加速器不足或已无法扫荡），本轮共扫荡 %d 次", label, totalDone))
				return true
			}
		}

		curMax := helper.readCurrentCount(ctx, ctrl, "Battle_Ziwei_SweepCurrentNum")
		if curMax <= 0 {
			curMax = 1
		}

		batch := curMax
		if target > 0 {
			rem := target - totalDone
			if rem < curMax {
				batch = rem
			}
		}

		if batch < curMax {
			if (batch - 1) <= (curMax - batch) {
				helper.clickPoint(ctrl, minX, minY)
				if !sleepInterruptible(tasker, 150*time.Millisecond) {
					return true
				}
				for i := 1; i < batch; i++ {
					if tasker.Stopping() {
						return true
					}
					helper.clickPoint(ctrl, plusX, plusY)
					if !sleepInterruptible(tasker, 65*time.Millisecond) {
						return true
					}
				}
			} else {
				steps := curMax - batch
				for i := 0; i < steps; i++ {
					if tasker.Stopping() {
						return true
					}
					helper.clickPoint(ctrl, minusX, minusY)
					if !sleepInterruptible(tasker, 65*time.Millisecond) {
						return true
					}
				}
			}
			for retry := 0; retry < 5; retry++ {
				if !sleepInterruptible(tasker, 150*time.Millisecond) {
					return true
				}
				now := helper.readCurrentCount(ctx, ctrl, "Battle_Ziwei_SweepCurrentNum")
				if now <= 0 || now == batch {
					break
				}
				if now < batch {
					helper.clickPoint(ctrl, plusX, plusY)
				} else {
					helper.clickPoint(ctrl, minusX, minusY)
				}
			}
			if verified := helper.readCurrentCount(ctx, ctrl, "Battle_Ziwei_SweepCurrentNum"); verified > 0 {
				batch = verified
			}
		}

		round++
		if target > 0 {
			notifyMXU(ctx, fmt.Sprintf("⚡ %s：第 %d 批扫荡 %d 次（预计累计 %d / %d 次）", label, round, batch, totalDone+batch, target))
		} else {
			notifyMXU(ctx, fmt.Sprintf("⚡ %s：第 %d 批扫荡 %d 次（清空当前体力）", label, round, batch))
		}

		_, _ = ctx.RunTask("Battle_Ziwei_SweepConfirmOnly")
		if !sleepInterruptible(tasker, 900*time.Millisecond) {
			return true
		}

		// Step D: Wait for sweep result, dismiss result/blank-close, and return to stage list
		returned := false
		deadline := time.Now().Add(25 * time.Second)
		for time.Now().Before(deadline) {
			if tasker.Stopping() {
				return true
			}
			imgRes := a.captureImage(ctrl)
			if imgRes == nil {
				if !sleepInterruptible(tasker, 500*time.Millisecond) {
					return true
				}
				continue
			}
			if rec, err := ctx.RunRecognition("Battle_Ziwei_SweepResultConfirmOnly", imgRes); err == nil && rec != nil && rec.Hit {
				_, _ = ctx.RunTask("Battle_Ziwei_SweepResultConfirmOnly")
				if !sleepInterruptible(tasker, 700*time.Millisecond) {
					return true
				}
				continue
			}
			if rec, err := ctx.RunRecognition("Common_ClickBlankClose", imgRes); err == nil && rec != nil && rec.Hit {
				_, _ = ctx.RunTask("Common_ClickBlankClose")
				if !sleepInterruptible(tasker, 500*time.Millisecond) {
					return true
				}
				continue
			}
			if rec, err := ctx.RunRecognition("Battle_Ziwei_OnStageList", imgRes); err == nil && rec != nil && rec.Hit {
				returned = true
				break
			}
			if !sleepInterruptible(tasker, 500*time.Millisecond) {
				return true
			}
		}

		totalDone += batch
		if !returned {
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：扫荡结算后等待返回列表超时，本轮共扫荡 %d 次", label, totalDone))
			return true
		}

		if target == 0 && batch < 60 {
			notifyMXU(ctx, fmt.Sprintf("✅ %s完成：当前体力已清空，共扫荡 %d 次", label, totalDone))
			return true
		}
	}
}

func runAgentServer(identifier string) int {
	go watchParentProcess(func() {
		maa.AgentServerShutDown()
	})

	root := rootDir()
	libDir := filepath.Join(root, "maafw")
	if err := maa.Init(maa.WithLibDir(libDir)); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] maa.Init(%s) failed: %v\n", libDir, err)
		return 1
	}
	defer func() { _ = maa.Release() }()

	if err := maa.AgentServerRegisterCustomAction("CoopAutoMonitor", &CoopAutoMonitorAction{root: root}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register CoopAutoMonitor failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("SaveRewardSnapshot", &SaveRewardSnapshotAction{root: root}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register SaveRewardSnapshot failed: %v\n", err)
		return 1
	}
	reporter := &ReportBattleResultAction{}
	if err := maa.AgentServerRegisterCustomAction("ReportBattleResult", reporter); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register ReportBattleResult failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("TaskRepeat", &TaskRepeatAction{}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register TaskRepeat failed: %v\n", err)
		return 1
	}
	astralChainState := &AstralChainState{totalTarget: astralChainMaxBatch, remaining: astralChainMaxBatch}
	chainMonitor := &MonitorChainBattleAction{root: root, reporter: reporter, astralState: astralChainState}
	if err := maa.AgentServerRegisterCustomAction("MonitorChainBattle", chainMonitor); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register MonitorChainBattle failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("AstralChainPlan", &AstralChainPlanAction{root: root, state: astralChainState, monitor: chainMonitor}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register AstralChainPlan failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("LogAPRefill", &LogAPRefillAction{}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register LogAPRefill failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("RefillAPOnce", &RefillAPOnceAction{}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register RefillAPOnce failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("SetSweepCount", &SetSweepCountAction{}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register SetSweepCount failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("LogSweepCount", &LogSweepCountAction{}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register LogSweepCount failed: %v\n", err)
		return 1
	}
	ziweiSweepState := &ZiweiSweepState{}
	if err := maa.AgentServerRegisterCustomAction("ConfigZiweiSweep", &ConfigZiweiSweepAction{state: ziweiSweepState}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register ConfigZiweiSweep failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("RunZiweiSweepLoop", &RunZiweiSweepLoopAction{state: ziweiSweepState}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register RunZiweiSweepLoop failed: %v\n", err)
		return 1
	}
	outlierRoomState := &OutlierRoomState{
		bossLabel:       "特异点讨伐战",
		visibility:      "Private",
		refillMode:      "OnInsufficient",
		potionPref:      "SmallFirst",
		targetBP:        600,
		autoRecreate:    true,
		freezeTimeoutMs: 300000,
	}
	if err := maa.AgentServerRegisterCustomAction("ConfigOutlierRoom", &ConfigOutlierRoomAction{state: outlierRoomState, root: root}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register ConfigOutlierRoom failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("ConfirmCreateOutlierRoom", &ConfirmCreateOutlierRoomAction{state: outlierRoomState, root: root}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register ConfirmCreateOutlierRoom failed: %v\n", err)
		return 1
	}
	if err := maa.AgentServerRegisterCustomAction("RunOutlierRoomSession", &RunOutlierRoomSessionAction{state: outlierRoomState, root: root}); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] register RunOutlierRoomSession failed: %v\n", err)
		return 1
	}

	if err := maa.AgentServerStartUp(identifier); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] AgentServerStartUp(%s) failed: %v\n", identifier, err)
		return 1
	}
	maa.AgentServerJoin()
	// Guard against any C++ teardown hang in AgentServerShutDown / maa.Release after task stop.
	watchdog := time.AfterFunc(3*time.Second, func() {
		os.Exit(0)
	})
	defer watchdog.Stop()
	maa.AgentServerShutDown()
	return 0
}
