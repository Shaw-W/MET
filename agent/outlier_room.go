//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
)

type OutlierRoomState struct {
	mu              sync.Mutex
	bossLabel       string
	visibility      string
	refillMode      string
	potionPref      string
	targetBP        int
	autoRecreate    bool
	freezeTimeoutMs int
	sessionTotal    int
	roomIndex       int
}

func (s *OutlierRoomState) snapshot() (bossLabel, visibility, refillMode, potionPref string, targetBP int, autoRecreate bool, freezeTimeoutMs, total, roomIdx int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bossLabel = s.bossLabel
	if bossLabel == "" {
		bossLabel = "特异点讨伐战"
	}
	visibility = s.visibility
	if visibility == "" {
		visibility = "Private"
	}
	refillMode = s.refillMode
	if refillMode == "" {
		refillMode = "OnInsufficient"
	}
	potionPref = s.potionPref
	if potionPref == "" {
		potionPref = "SmallFirst"
	}
	targetBP = s.targetBP
	if targetBP < 3 {
		targetBP = 600
	}
	if targetBP > 900 {
		targetBP = 900
	}
	autoRecreate = s.autoRecreate
	freezeTimeoutMs = s.freezeTimeoutMs
	total = s.sessionTotal
	roomIdx = s.roomIndex
	return
}

func (s *OutlierRoomState) nextRoomIndex() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.roomIndex++
	return s.roomIndex
}

func (s *OutlierRoomState) incTotal() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionTotal++
	return s.sessionTotal
}

func (s *OutlierRoomState) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionTotal
}

type ConfigOutlierRoomAction struct {
	state *OutlierRoomState
	root  string
}

type configOutlierRoomParam struct {
	BossLabel       string `json:"boss_label"`
	Visibility      string `json:"visibility"`
	RefillMode      string `json:"refill_mode"`
	PotionPref      string `json:"potion_pref"`
	TargetBP        string `json:"target_bp"`
	AutoRecreate    *bool  `json:"auto_recreate"`
	FreezeTimeoutMs *int   `json:"freeze_timeout_ms"`
	ResetCounter    bool   `json:"reset_counter"`
	ResumeTotal     int    `json:"resume_total"`
	SaveSnapshot    bool   `json:"save_snapshot"`
}

func readNodeNextList(ctx *maa.Context, nodeName string) []string {
	raw, err := ctx.GetNodeJSON(nodeName)
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil
	}
	var parsed struct {
		Next []json.RawMessage `json:"next"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed.Next) == 0 {
		return nil
	}
	out := make([]string, 0, len(parsed.Next))
	for _, item := range parsed.Next {
		var s string
		if err := json.Unmarshal(item, &s); err == nil && strings.TrimSpace(s) != "" {
			out = append(out, s)
			continue
		}
		var obj struct {
			Name     string `json:"name"`
			JumpBack bool   `json:"jump_back"`
			Anchor   bool   `json:"anchor"`
		}
		if err := json.Unmarshal(item, &obj); err == nil && strings.TrimSpace(obj.Name) != "" {
			prefix := ""
			if obj.JumpBack {
				prefix += "[JumpBack]"
			}
			if obj.Anchor {
				prefix += "[Anchor]"
			}
			out = append(out, prefix+obj.Name)
		}
	}
	return out
}

func saveOutlierResumeSnapshot(ctx *maa.Context, root string, state *OutlierRoomState) {
	if root == "" || state == nil {
		return
	}
	bossLabel, visibility, refillMode, potionPref, targetBP, autoRecreate, freezeTimeoutMs, total, _ := state.snapshot()

	override := map[string]any{
		"Battle_Outlier_Start": map[string]any{
			"action": map[string]any{
				"type": "Custom",
				"param": map[string]any{
					"custom_action": "ConfigOutlierRoom",
					"custom_action_param": map[string]any{
						"reset_counter": true,
						"resume_total":  total,
					},
				},
			},
		},
		"Battle_Outlier_CfgBoss": map[string]any{
			"action": map[string]any{
				"type": "Custom",
				"param": map[string]any{
					"custom_action":       "ConfigOutlierRoom",
					"custom_action_param": map[string]any{"boss_label": bossLabel},
				},
			},
		},
		"Battle_Outlier_CfgVisibility": map[string]any{
			"action": map[string]any{
				"type": "Custom",
				"param": map[string]any{
					"custom_action":       "ConfigOutlierRoom",
					"custom_action_param": map[string]any{"visibility": visibility},
				},
			},
		},
		"Battle_Outlier_CfgRefillMode": map[string]any{
			"action": map[string]any{
				"type": "Custom",
				"param": map[string]any{
					"custom_action":       "ConfigOutlierRoom",
					"custom_action_param": map[string]any{"refill_mode": refillMode},
				},
			},
		},
		"Battle_Outlier_CfgBPPotionPref": map[string]any{
			"action": map[string]any{
				"type": "Custom",
				"param": map[string]any{
					"custom_action":       "ConfigOutlierRoom",
					"custom_action_param": map[string]any{"potion_pref": potionPref},
				},
			},
		},
		"Battle_Outlier_CfgBPTarget": map[string]any{
			"action": map[string]any{
				"type": "Custom",
				"param": map[string]any{
					"custom_action":       "ConfigOutlierRoom",
					"custom_action_param": map[string]any{"target_bp": strconv.Itoa(targetBP)},
				},
			},
		},
		"Battle_Outlier_CfgAutoRecreate": map[string]any{
			"action": map[string]any{
				"type": "Custom",
				"param": map[string]any{
					"custom_action":       "ConfigOutlierRoom",
					"custom_action_param": map[string]any{"auto_recreate": autoRecreate},
				},
			},
		},
		"Battle_Outlier_CfgFreezeTimeout": map[string]any{
			"action": map[string]any{
				"type": "Custom",
				"param": map[string]any{
					"custom_action": "ConfigOutlierRoom",
					"custom_action_param": map[string]any{
						"freeze_timeout_ms": freezeTimeoutMs,
						"save_snapshot":     true,
					},
				},
			},
		},
	}

	dispatchNodes := []string{
		"Battle_Outlier_SelectBoss",
		"Battle_Outlier_VisibilityDispatch",
		"Battle_Core_Assist4_TeamElement",
		"Battle_Core_Assist4_TeamSlot",
		"Battle_Core_Assist4_SupportDispatch",
	}
	for _, n := range dispatchNodes {
		if nextList := readNodeNextList(ctx, n); len(nextList) > 0 {
			override[n] = map[string]any{"next": nextList}
		}
	}

	data, err := json.Marshal(override)
	if err != nil {
		return
	}
	dir := filepath.Join(root, "debug")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "outlier_resume.json"), data, 0o644)
}

func saveOutlierFreezeShot(root string, img image.Image, tag string) {
	if root == "" || img == nil {
		return
	}
	dir := filepath.Join(root, "debug", "coop_freeze")
	_ = os.MkdirAll(dir, 0o755)
	name := fmt.Sprintf("%s_%s.png", time.Now().Format("2006-01-02_15-04-05"), tag)
	if f, err := os.Create(filepath.Join(dir, name)); err == nil {
		_ = png.Encode(f, img)
		_ = f.Close()
	}
}

func (a *ConfigOutlierRoomAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	if strings.TrimSpace(arg.CustomActionParam) == "" {
		return true
	}
	var p configOutlierRoomParam
	if err := json.Unmarshal([]byte(arg.CustomActionParam), &p); err != nil {
		return true
	}
	a.state.mu.Lock()
	if strings.TrimSpace(p.BossLabel) != "" {
		a.state.bossLabel = strings.TrimSpace(p.BossLabel)
	}
	if strings.TrimSpace(p.Visibility) != "" {
		a.state.visibility = strings.TrimSpace(p.Visibility)
	}
	if strings.TrimSpace(p.RefillMode) != "" {
		a.state.refillMode = strings.TrimSpace(p.RefillMode)
	}
	if strings.TrimSpace(p.PotionPref) != "" {
		a.state.potionPref = strings.TrimSpace(p.PotionPref)
	}
	if strings.TrimSpace(p.TargetBP) != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(p.TargetBP)); err == nil {
			if n < 3 {
				n = 3
			}
			if n > 900 {
				n = 900
			}
			a.state.targetBP = n
		}
	}
	if p.AutoRecreate != nil {
		a.state.autoRecreate = *p.AutoRecreate
	}
	if p.FreezeTimeoutMs != nil {
		if *p.FreezeTimeoutMs < 0 {
			a.state.freezeTimeoutMs = 0
		} else {
			a.state.freezeTimeoutMs = *p.FreezeTimeoutMs
		}
	}
	if p.ResetCounter {
		a.state.sessionTotal = p.ResumeTotal
		a.state.roomIndex = 0
	}
	a.state.mu.Unlock()

	if p.SaveSnapshot {
		saveOutlierResumeSnapshot(ctx, a.root, a.state)
	}
	return true
}

type ConfirmCreateOutlierRoomAction struct {
	state *OutlierRoomState
	root  string
}

// ConfirmCreateOutlierRoomAction clicks "确定" on the Create Room modal up to 6 times per room creation.
// Using a per-invocation retry counter (instead of pipeline max_hit) avoids false triggers across multi-hour
// room recreations while reliably catching a frozen Create Room modal within ~10 seconds.
func (a *ConfirmCreateOutlierRoomAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	bossLabel, _, _, _, _, _, freezeTimeoutMs, total, _ := a.state.snapshot()
	tasker := ctx.GetTasker()
	ctrl := tasker.GetController()
	if ctrl == nil {
		return false
	}

	const maxAttempts = 6
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if tasker.Stopping() {
			return true
		}
		img := captureFrame(ctrl)
		if img != nil {
			if rec, err := ctx.RunRecognition("Battle_Outlier_InRoomLobby", img); err == nil && rec != nil && rec.Hit {
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Battle_Outlier_InRoomLobby"}})
				return true
			}
			if rec, err := ctx.RunRecognition("Battle_Outlier_NetworkDisconnect", img); err == nil && rec != nil && rec.Hit {
				saveOutlierFreezeShot(a.root, img, "outlier_create_disconnect")
				saveOutlierResumeSnapshot(ctx, a.root, a.state)
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：创建房间时检测到网络断开/跨日提示（累计已完成 %d 场），正在尝试重连续刷…", bossLabel, total))
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Battle_Outlier_NetworkDisconnect"}})
				return true
			}
			if rec, err := ctx.RunRecognition("Battle_Outlier_ConfirmCreateBtn", img); err == nil && rec != nil && rec.Hit {
				_, _ = ctx.RunTask("Battle_Outlier_ConfirmCreateBtn")
			}
		}
		if !sleepInterruptible(tasker, 1500*time.Millisecond) {
			return true
		}
		if imgAfter := captureFrame(ctrl); imgAfter != nil {
			if rec, err := ctx.RunRecognition("Battle_Outlier_InRoomLobby", imgAfter); err == nil && rec != nil && rec.Hit {
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Battle_Outlier_InRoomLobby"}})
				return true
			}
		}
	}

	// Still stuck on Create Room modal after maxAttempts clicks.
	if imgStuck := captureFrame(ctrl); imgStuck != nil {
		saveOutlierFreezeShot(a.root, imgStuck, "outlier_create_stuck")
	}
	saveOutlierResumeSnapshot(ctx, a.root, a.state)
	if freezeTimeoutMs > 0 {
		notifyMXU(ctx, fmt.Sprintf("⚠️ %s：创建房间点击「确定」连续 %d 次未进入房间（疑似界面卡死/跨日异常），触发自动强杀重启续刷（累计已完成 %d 场）", bossLabel, maxAttempts, total))
		_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Battle_Outlier_FreezeRecover"}})
	} else {
		notifyMXU(ctx, fmt.Sprintf("⚠️ %s：创建房间连续 %d 次未进入房间（已关闭自动重启），尝试返回主页重试", bossLabel, maxAttempts))
		_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
	}
	return true
}

type RunOutlierRoomSessionAction struct {
	state   *OutlierRoomState
	root    string
	tracker *DropTracker
}

type ocrBoxDetailJSON struct {
	All []struct {
		Text  string  `json:"text"`
		Score float64 `json:"score"`
		Box   [4]int  `json:"box"`
	} `json:"all"`
}

type bpBottleSlot struct {
	centerX int32
	iconY   int32
	minusX  int32
	minusY  int32
	stock   int
	stepBP  int
	kind    string
}

// hasBPMinusBadge detects the gold "-" badge at top-right of a selected BP bottle ([cx+22..cx+46, 238..262] at 720p).
// Calibrated on real dual-bottle screenshot: unselected = 0 gold pixels, selected = 28 gold pixels.
func hasBPMinusBadge(img image.Image, cx int32) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w <= 0 || h <= 0 {
		return false
	}
	x0 := b.Min.X + int(cx+22)*w/1280
	y0 := b.Min.Y + 238*h/720
	x1 := b.Min.X + int(cx+46)*w/1280
	y1 := b.Min.Y + 262*h/720
	gold := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			r8 := r >> 8
			g8 := g >> 8
			b8 := bl >> 8
			if r8 >= 190 && g8 >= 150 && b8 <= 110 {
				gold++
			}
		}
	}
	return gold >= 12
}

func potionPrefDisplayName(pref string) string {
	switch pref {
	case "SmallFirst":
		return "优先小瓶"
	case "BigFirst":
		return "优先大瓶"
	case "BigOnly":
		return "仅大瓶"
	case "SmallOnly":
		return "仅小瓶"
	default:
		return "优先小瓶"
	}
}

func captureFrame(ctrl *maa.Controller) image.Image {
	if job, err := ctrl.PostScreencap(); err == nil && job != nil {
		job.Wait()
	}
	img, err := ctrl.CacheImage()
	if err != nil {
		return nil
	}
	return img
}

func clickXY(ctrl *maa.Controller, x, y int32) {
	if job, err := ctrl.PostClick(x, y); err == nil && job != nil {
		job.Wait()
	}
}

func longPressXY(tasker *maa.Tasker, ctrl *maa.Controller, x, y int32, d time.Duration) {
	if job, err := ctrl.PostTouchDown(0, x, y, 1); err == nil && job != nil {
		job.Wait()
	}
	_ = sleepInterruptible(tasker, d)
	if job, err := ctrl.PostTouchUp(0); err == nil && job != nil {
		job.Wait()
	}
}

// isAutoSortieChecked inspects the inner area of the "返回房间自动出击" checkbox ([809, 659, 22, 24] at 1280x720).
// Calibrated unchecked max RGB = (85, 83, 85), so any bright/gold checkmark yields >= 25 bright pixels.
func isAutoSortieChecked(img image.Image) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w <= 0 || h <= 0 {
		return false
	}
	x0 := b.Min.X + 809*w/1280
	y0 := b.Min.Y + 659*h/720
	x1 := b.Min.X + 831*w/1280
	y1 := b.Min.Y + 683*h/720
	bright := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, _, _ := img.At(x, y).RGBA()
			r8 := r >> 8
			g8 := g >> 8
			if r8 >= 145 && g8 >= 115 {
				bright++
			}
		}
	}
	return bright >= 25
}

func readRoomCurrentBP(ctx *maa.Context, img image.Image) int {
	if img == nil {
		return -1
	}
	rec, err := ctx.RunRecognition("Battle_Outlier_RoomBP", img)
	if err != nil || rec == nil {
		return -1
	}
	raw := strings.TrimSpace(joinOCRText(rec.DetailJson, 0.35))
	if raw == "" {
		return -1
	}
	if idx := strings.Index(raw, "/"); idx > 0 {
		raw = raw[:idx]
	}
	digits := extractDigits(raw)
	if digits == "" {
		return -1
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return -1
	}
	return n
}

func readBPModalValues(ctx *maa.Context, img image.Image) (beforeBP, afterBP int) {
	beforeBP, afterBP = -1, -1
	if img == nil {
		return
	}
	if rec, err := ctx.RunRecognition("Battle_Outlier_BP_Before", img); err == nil && rec != nil {
		if d := extractDigits(joinOCRText(rec.DetailJson, 0.35)); d != "" {
			if n, convErr := strconv.Atoi(d); convErr == nil {
				beforeBP = n
			}
		}
	}
	if rec, err := ctx.RunRecognition("Battle_Outlier_BP_After", img); err == nil && rec != nil {
		if d := extractDigits(joinOCRText(rec.DetailJson, 0.35)); d != "" {
			if n, convErr := strconv.Atoi(d); convErr == nil {
				afterBP = n
			}
		}
	}
	return
}

func detectBPBottleSlots(ctx *maa.Context, img image.Image) (slots []bpBottleSlot, sawZeroOnly bool) {
	if img == nil {
		return nil, false
	}
	rec, err := ctx.RunRecognition("Battle_Outlier_BP_Stocks", img)
	if err != nil || rec == nil || strings.TrimSpace(rec.DetailJson) == "" {
		return nil, false
	}
	var detail ocrBoxDetailJSON
	if err := json.Unmarshal([]byte(rec.DetailJson), &detail); err != nil {
		return nil, false
	}
	zeroCount := 0
	for _, item := range detail.All {
		if item.Score < 0.35 {
			continue
		}
		d := extractDigits(item.Text)
		if d == "" {
			continue
		}
		n, convErr := strconv.Atoi(d)
		if convErr != nil {
			continue
		}
		if n == 0 {
			zeroCount++
			continue
		}
		cx := int32(item.Box[0] + item.Box[2]/2)
		if cx < 420 || cx > 860 {
			continue
		}
		slots = append(slots, bpBottleSlot{
			centerX: cx,
			iconY:   282,
			minusX:  cx + 36,
			minusY:  250,
			stock:   n,
			stepBP:  6,
			kind:    "大瓶",
		})
	}
	sort.Slice(slots, func(i, j int) bool {
		return slots[i].centerX < slots[j].centerX
	})
	if len(slots) == 0 && zeroCount > 0 {
		return nil, true
	}
	return slots, false
}

func closeBPRefillModal(tasker *maa.Tasker, ctrl *maa.Controller) {
	clickXY(ctrl, 1195, 98)
	_ = sleepInterruptible(tasker, 450*time.Millisecond)
}

func (a *RunOutlierRoomSessionAction) refillBPModal(ctx *maa.Context, tasker *maa.Tasker, ctrl *maa.Controller, targetBP int, potionPref, bossLabel string) bool {
	// Up to 2 passes: the game's "回复BP" modal only allows selecting ONE bottle type per "使用".
	// When the first preferred bottle runs out of stock before reaching targetBP (e.g. SmallFirst uses
	// all small bottles 1 -> 457), pass 1 commits them via "使用", reopens "+" and pass 2 tops up with big bottles (457 -> 601).
	committedAny := false
	for pass := 1; pass <= 2; pass++ {
		if tasker.Stopping() {
			return false
		}
		if pass == 2 {
			// If modal closed after pass 1 "使用", click top-right "+" in Room Lobby to reopen it for the backup bottle.
			imgCheck := captureFrame(ctrl)
			modalStillOpen := false
			if imgCheck != nil {
				if rec, err := ctx.RunRecognition("Battle_Outlier_BPRefillPopup", imgCheck); err == nil && rec != nil && rec.Hit {
					modalStillOpen = true
				}
			}
			if !modalStillOpen {
				if imgCheck != nil {
					if rec, err := ctx.RunRecognition("Battle_Outlier_InRoomLobby", imgCheck); err == nil && rec != nil && rec.Hit {
						clickXY(ctrl, 1246, 42)
						if !sleepInterruptible(tasker, 600*time.Millisecond) {
							return false
						}
					} else {
						// Already left room lobby (e.g. auto-sortie already launched battle with pass 1's BP).
						return committedAny
					}
				} else {
					return committedAny
				}
			}
		}

		needNextPass, ok := a.refillBPModalSinglePass(ctx, tasker, ctrl, targetBP, potionPref, bossLabel, pass)
		if !ok {
			if committedAny {
				return true
			}
			return false
		}
		committedAny = true
		if !needNextPass {
			return true
		}
	}
	return committedAny
}

func (a *RunOutlierRoomSessionAction) refillBPModalSinglePass(ctx *maa.Context, tasker *maa.Tasker, ctrl *maa.Controller, targetBP int, potionPref, bossLabel string, pass int) (needNextPass bool, ok bool) {
	if targetBP < 3 {
		targetBP = 3
	}
	if targetBP > 900 {
		targetBP = 900
	}
	if potionPref == "" {
		potionPref = "SmallFirst"
	}

	// Wait up to 4s for "回复BP" modal to appear.
	var img image.Image
	modalReady := false
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if tasker.Stopping() {
			return false, false
		}
		img = captureFrame(ctrl)
		if img != nil {
			if rec, err := ctx.RunRecognition("Battle_Outlier_BPRefillPopup", img); err == nil && rec != nil && rec.Hit {
				modalReady = true
				break
			}
		}
		if !sleepInterruptible(tasker, 350*time.Millisecond) {
			return false, false
		}
	}
	if !modalReady || img == nil {
		return false, false
	}

	beforeBP, afterBP := readBPModalValues(ctx, img)
	if beforeBP >= targetBP && beforeBP >= 3 {
		closeBPRefillModal(tasker, ctrl)
		return false, true
	}

	rawSlots, sawZeroOnly := detectBPBottleSlots(ctx, img)
	if sawZeroOnly {
		notifyMXU(ctx, fmt.Sprintf("⚠️ %s：BP 药库存为 0，无法继续补充", bossLabel))
		closeBPRefillModal(tasker, ctrl)
		return false, false
	}
	if len(rawSlots) == 0 {
		step := 6
		kind := "大瓶"
		if beforeBP >= 0 && afterBP > beforeBP && (afterBP-beforeBP) <= 4 {
			step = 3
			kind = "小瓶"
		}
		rawSlots = []bpBottleSlot{{
			centerX: 640,
			iconY:   282,
			minusX:  676,
			minusY:  250,
			stock:   999,
			stepBP:  step,
			kind:    kind,
		}}
	} else if len(rawSlots) == 2 {
		// Calibrated layout: left = Big (+6 BP), right = Small (+3 BP).
		rawSlots[0].stepBP = 6
		rawSlots[0].kind = "大瓶"
		rawSlots[1].stepBP = 3
		rawSlots[1].kind = "小瓶"
	} else if len(rawSlots) == 1 {
		// Single centered bottle: infer Big (+6 BP) vs Small (+3 BP) from pre-selected delta.
		if beforeBP >= 0 && afterBP > beforeBP && (afterBP-beforeBP) <= 4 {
			rawSlots[0].stepBP = 3
			rawSlots[0].kind = "小瓶"
		} else {
			rawSlots[0].stepBP = 6
			rawSlots[0].kind = "大瓶"
		}
	}

	// Build ordered active slots according to potionPref, and deselect any pre-selected unwanted slot.
	var bigSlot, smallSlot *bpBottleSlot
	for i := range rawSlots {
		if rawSlots[i].kind == "小瓶" {
			smallSlot = &rawSlots[i]
		} else {
			bigSlot = &rawSlots[i]
		}
	}

	var slots []bpBottleSlot
	var deselectSlot *bpBottleSlot
	switch potionPref {
	case "SmallOnly":
		if smallSlot == nil {
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：未检测到小瓶 BP 药（+3 BP），且策略为「仅小瓶」，停止补充", bossLabel))
			closeBPRefillModal(tasker, ctrl)
			return false, false
		}
		slots = []bpBottleSlot{*smallSlot}
		if bigSlot != nil {
			deselectSlot = bigSlot
		}
	case "BigOnly":
		if bigSlot == nil {
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：未检测到大瓶 BP 药（+6 BP），且策略为「仅大瓶」，停止补充", bossLabel))
			closeBPRefillModal(tasker, ctrl)
			return false, false
		}
		slots = []bpBottleSlot{*bigSlot}
		if smallSlot != nil {
			deselectSlot = smallSlot
		}
	case "BigFirst":
		if bigSlot != nil {
			slots = append(slots, *bigSlot)
		}
		if smallSlot != nil {
			slots = append(slots, *smallSlot)
		}
		if bigSlot != nil && smallSlot != nil {
			deselectSlot = smallSlot
		}
	default: // "SmallFirst"
		if smallSlot != nil {
			slots = append(slots, *smallSlot)
		}
		if bigSlot != nil {
			slots = append(slots, *bigSlot)
		}
		if smallSlot != nil && bigSlot != nil {
			deselectSlot = bigSlot
		}
	}

	if deselectSlot != nil && hasBPMinusBadge(img, deselectSlot.centerX) {
		clickXY(ctrl, deselectSlot.minusX, deselectSlot.minusY)
		if !sleepInterruptible(tasker, 300*time.Millisecond) {
			return false, false
		}
		if beforeBP >= 0 {
			afterBP = beforeBP
		}
		// Immediately select 1 bottle of the preferred slot so afterBP always renders cleanly.
		clickXY(ctrl, slots[0].centerX, slots[0].iconY)
		if !sleepInterruptible(tasker, 300*time.Millisecond) {
			return false, false
		}
		if imgDeselect := captureFrame(ctrl); imgDeselect != nil {
			img = imgDeselect
			nb, na := readBPModalValues(ctx, imgDeselect)
			if nb >= 0 {
				beforeBP = nb
			}
			if na >= 0 {
				afterBP = na
			}
		}
	}

	slot := slots[0]
	hasBackupSlot := len(slots) > 1
	stagnant := 0
	longPresses := 0
	exhaustedFirstSlot := false
	if afterBP < beforeBP && beforeBP >= 0 {
		afterBP = beforeBP
	}

	for iter := 0; iter < 180; iter++ {
		if tasker.Stopping() {
			return false, false
		}
		if afterBP >= targetBP || afterBP >= 900 {
			break
		}

		stepBP := slot.stepBP
		if stepBP <= 0 {
			stepBP = 6
		}
		deficit := targetBP - afterBP
		if afterBP < 0 {
			deficit = stepBP
		}
		bottlesNeeded := (deficit + stepBP - 1) / stepBP

		if bottlesNeeded >= 12 && longPresses < 30 {
			var pressDur time.Duration
			switch {
			case bottlesNeeded >= 50:
				pressDur = 750 * time.Millisecond
			case bottlesNeeded >= 25:
				pressDur = 550 * time.Millisecond
			default:
				pressDur = 380 * time.Millisecond
			}
			longPressXY(tasker, ctrl, slot.centerX, slot.iconY, pressDur)
			longPresses++
			if !sleepInterruptible(tasker, 250*time.Millisecond) {
				return false, false
			}
		} else if bottlesNeeded >= 4 {
			for k := 0; k < 3; k++ {
				if tasker.Stopping() {
					return false, false
				}
				clickXY(ctrl, slot.centerX, slot.iconY)
				if !sleepInterruptible(tasker, 65*time.Millisecond) {
					return false, false
				}
			}
			if !sleepInterruptible(tasker, 180*time.Millisecond) {
				return false, false
			}
		} else {
			clickXY(ctrl, slot.centerX, slot.iconY)
			if !sleepInterruptible(tasker, 180*time.Millisecond) {
				return false, false
			}
		}

		img2 := captureFrame(ctrl)
		if img2 == nil {
			continue
		}
		newBefore, newAfter := readBPModalValues(ctx, img2)
		if newBefore >= 0 {
			beforeBP = newBefore
		}
		if newAfter > afterBP {
			afterBP = newAfter
			stagnant = 0

			// If long-press overshot the 900 cap, trim back down with the "-" badge.
			if afterBP > 900 {
				for trim := 0; trim < 35 && afterBP > 900; trim++ {
					if tasker.Stopping() {
						return false, false
					}
					clickXY(ctrl, slot.minusX, slot.minusY)
					if !sleepInterruptible(tasker, 120*time.Millisecond) {
						return false, false
					}
					if imgTrim := captureFrame(ctrl); imgTrim != nil {
						if _, trimmed := readBPModalValues(ctx, imgTrim); trimmed >= 0 {
							afterBP = trimmed
						}
					}
				}
				break
			}
		} else {
			stagnant++
			if stagnant >= 2 {
				if hasBackupSlot && pass == 1 && afterBP < targetBP && afterBP < 900 {
					exhaustedFirstSlot = true
				}
				break
			}
		}
	}

	// Final verification before clicking "使用".
	if imgFinal := captureFrame(ctrl); imgFinal != nil {
		if fb, fa := readBPModalValues(ctx, imgFinal); fb >= 0 || fa >= 0 {
			if fb >= 0 {
				beforeBP = fb
			}
			if fa >= 0 {
				afterBP = fa
			}
		}
	}

	if beforeBP >= 0 && afterBP <= beforeBP {
		closeBPRefillModal(tasker, ctrl)
		if beforeBP >= 3 {
			return false, true
		}
		notifyMXU(ctx, fmt.Sprintf("⚠️ %s：BP 无法继续增加（当前 %d，策略：%s），停止任务", bossLabel, beforeBP, potionPrefDisplayName(potionPref)))
		return false, false
	}

	if beforeBP >= 0 && afterBP > beforeBP {
		if exhaustedFirstSlot {
			notifyMXU(ctx, fmt.Sprintf("🔋 自动补 BP（%s）：BP %d -> %d（目标 %d，%s已用完，切备用药水继续补足）", bossLabel, beforeBP, afterBP, targetBP, slot.kind))
		} else {
			notifyMXU(ctx, fmt.Sprintf("🔋 自动补 BP（%s）：BP %d -> %d（目标 %d，%s）", bossLabel, beforeBP, afterBP, targetBP, potionPrefDisplayName(potionPref)))
		}
	} else {
		notifyMXU(ctx, fmt.Sprintf("🔋 自动补 BP（%s）：已按目标 %d 执行补充（%s）", bossLabel, targetBP, potionPrefDisplayName(potionPref)))
	}

	// Click "使用" button ([751, 398, 102, 49]).
	_, _ = ctx.RunTask("Battle_Outlier_BPRefillConfirm")
	if !sleepInterruptible(tasker, 900*time.Millisecond) {
		return false, false
	}

	// Dismiss any reward/blank-close overlay or lingering "回复BP" modal.
	for i := 0; i < 4; i++ {
		if tasker.Stopping() {
			return false, false
		}
		imgPost := captureFrame(ctrl)
		if imgPost == nil {
			break
		}
		if rec, err := ctx.RunRecognition("Common_ClickBlankClose", imgPost); err == nil && rec != nil && rec.Hit {
			_, _ = ctx.RunTask("Common_ClickBlankClose")
			if !sleepInterruptible(tasker, 450*time.Millisecond) {
				return false, false
			}
			continue
		}
		if !exhaustedFirstSlot {
			if rec, err := ctx.RunRecognition("Battle_Outlier_BPRefillPopup", imgPost); err == nil && rec != nil && rec.Hit {
				closeBPRefillModal(tasker, ctrl)
				continue
			}
		}
		break
	}
	return exhaustedFirstSlot, true
}

func (a *RunOutlierRoomSessionAction) ensureAutoSortieChecked(tasker *maa.Tasker, ctrl *maa.Controller) {
	for attempt := 0; attempt < 3; attempt++ {
		if tasker.Stopping() {
			return
		}
		img := captureFrame(ctrl)
		if img == nil || isAutoSortieChecked(img) {
			return
		}
		clickXY(ctrl, 820, 671)
		if !sleepInterruptible(tasker, 450*time.Millisecond) {
			return
		}
	}
}

// clickSortieUntilLeftRoom ensures "返回房间自动出击" is checked and clicks "出击" up to 3 times
// whenever the room lobby is still visible (e.g. right after BP refill while a toast is fading).
func (a *RunOutlierRoomSessionAction) clickSortieUntilLeftRoom(ctx *maa.Context, tasker *maa.Tasker, ctrl *maa.Controller) {
	for attempt := 0; attempt < 3; attempt++ {
		if tasker.Stopping() {
			return
		}
		img := captureFrame(ctrl)
		if img == nil {
			return
		}
		rec, err := ctx.RunRecognition("Battle_Outlier_InRoomLobby", img)
		if err != nil || rec == nil || !rec.Hit {
			return
		}
		a.ensureAutoSortieChecked(tasker, ctrl)
		_, _ = ctx.RunTask("Battle_Outlier_RoomClickSortie")
		if !sleepInterruptible(tasker, 1500*time.Millisecond) {
			return
		}
	}
}

func (a *RunOutlierRoomSessionAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	bossLabel, visibility, refillMode, potionPref, targetBP, autoRecreate, freezeTimeoutMs, _, _ := a.state.snapshot()
	roomIdx := a.state.nextRoomIndex()
	saveOutlierResumeSnapshot(ctx, a.root, a.state)

	tasker := ctx.GetTasker()
	ctrl := tasker.GetController()
	if ctrl == nil {
		return false
	}

	// Phase A: Pre-sortie BP check in Room Lobby.
	if img := captureFrame(ctrl); img != nil {
		curBP := readRoomCurrentBP(ctx, img)
		needRefill := false
		switch refillMode {
		case "BeforeSortie":
			if curBP >= 0 && curBP < targetBP {
				needRefill = true
			}
		case "OnInsufficient":
			if curBP >= 0 && curBP < 3 {
				needRefill = true
			}
		case "Disabled":
			if curBP >= 0 && curBP < 3 {
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：当前 BP 不足（%d < 3）且未开启自动补充，任务结束（累计已完成 %d 场）", bossLabel, curBP, a.state.total()))
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
				return true
			}
		}
		if needRefill {
			// Click top-right BP "+" button ([1222, 17, 51, 50]).
			clickXY(ctrl, 1246, 42)
			if !sleepInterruptible(tasker, 600*time.Millisecond) {
				return true
			}
			if !a.refillBPModal(ctx, tasker, ctrl, targetBP, potionPref, bossLabel) {
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
				return true
			}
		}
	}

	// Phase B: Ensure "返回房间自动出击" is checked, then click "出击".
	a.ensureAutoSortieChecked(tasker, ctrl)
	_, _ = ctx.RunTask("Battle_Outlier_RoomClickSortie")
	if !sleepInterruptible(tasker, 1200*time.Millisecond) {
		return true
	}

	// If clicking "出击" immediately triggered "回复BP" modal, handle it and re-sortie.
	if img := captureFrame(ctrl); img != nil {
		if rec, err := ctx.RunRecognition("Battle_Outlier_BPRefillPopup", img); err == nil && rec != nil && rec.Hit {
			if refillMode == "Disabled" {
				closeBPRefillModal(tasker, ctrl)
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：BP 不足且未开启自动补充，任务结束（累计已完成 %d 场）", bossLabel, a.state.total()))
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
				return true
			}
			if !a.refillBPModal(ctx, tasker, ctrl, targetBP, potionPref, bossLabel) {
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
				return true
			}
			a.ensureAutoSortieChecked(tasker, ctrl)
			_, _ = ctx.RunTask("Battle_Outlier_RoomClickSortie")
			if !sleepInterruptible(tasker, 1200*time.Millisecond) {
				return true
			}
		}
	}

	recreateLabel := "关闭"
	if autoRecreate {
		recreateLabel = "开启"
	}
	notifyMXU(ctx, fmt.Sprintf("⚔️ %s：第 %d 房已出击，开始连刷看护（实时统计场次 + 1 小时到期自动重建：%s）", bossLabel, roomIdx, recreateLabel))

	// Phase C: Continuous monitoring loop (with soft-freeze watchdog & PC auto-restart).
	inSettlement := false
	roomCount := 0
	roomIdleStreak := 0
	roomSortieRetryCount := 0
	createRoomStreak := 0
	lastHudText := ""
	lastProgressTime := time.Now()
	freezeTimeout := time.Duration(freezeTimeoutMs) * time.Millisecond
	var wipedSince time.Time
	wipedWait := 15 * time.Second
	if visibility == "Public" {
		wipedWait = 3 * time.Minute
	}

	for {
		if tasker.Stopping() {
			notifyMXU(ctx, fmt.Sprintf("⏹️ %s：收到停止指令，退出看护（累计已完成 %d 场）", bossLabel, a.state.total()))
			return true
		}

		img := captureFrame(ctrl)
		if img == nil {
			if !sleepInterruptible(tasker, 2*time.Second) {
				return true
			}
			continue
		}

		// 1. Check returned to "创建房间" page (1-hour room expired).
		if rec, err := ctx.RunRecognition("Battle_Outlier_ClickCreateRoom", img); err == nil && rec != nil && rec.Hit {
			createRoomStreak++
			if createRoomStreak >= 2 {
				total := a.state.total()
				saveOutlierResumeSnapshot(ctx, a.root, a.state)
				if autoRecreate {
					notifyMXU(ctx, fmt.Sprintf("🔄 %s：第 %d 房已到期（本房 %d 场，累计 %d 场），自动重建房间续刷…", bossLabel, roomIdx, roomCount, total))
					_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Battle_Outlier_ClickCreateRoom"}})
				} else {
					notifyMXU(ctx, fmt.Sprintf("✅ %s：第 %d 房已结束（本房 %d 场，累计 %d 场），返回主页", bossLabel, roomIdx, roomCount, total))
					_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
				}
				return true
			}
		} else {
			createRoomStreak = 0
		}

		// 2. Check room-expired / disbanded modal with "确定".
		if rec, err := ctx.RunRecognition("Battle_Outlier_RoomExpiredDialog", img); err == nil && rec != nil && rec.Hit {
			_, _ = ctx.RunTask("Common_ClickConfirm")
			if !sleepInterruptible(tasker, 1*time.Second) {
				return true
			}
			continue
		}

		// 3. Check network disconnect / cross-day dialog -> hand off to Outlier-specific relogin flow.
		if rec, err := ctx.RunRecognition("Battle_Outlier_NetworkDisconnect", img); err == nil && rec != nil && rec.Hit {
			saveOutlierFreezeShot(a.root, img, "outlier_disconnect")
			saveOutlierResumeSnapshot(ctx, a.root, a.state)
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：检测到网络断开/跨日提示（累计已完成 %d 场），尝试自动重连续刷…", bossLabel, a.state.total()))
			_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Battle_Outlier_NetworkDisconnect"}})
			return true
		}

		// 4. Check "回复BP" popup (mid-session BP exhausted).
		if rec, err := ctx.RunRecognition("Battle_Outlier_BPRefillPopup", img); err == nil && rec != nil && rec.Hit {
			if refillMode == "Disabled" {
				closeBPRefillModal(tasker, ctrl)
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：BP 不足且未开启自动补充，任务结束（累计已完成 %d 场）", bossLabel, a.state.total()))
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
				return true
			}
			if !a.refillBPModal(ctx, tasker, ctrl, targetBP, potionPref, bossLabel) {
				_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
				return true
			}
			roomIdleStreak = 0
			roomSortieRetryCount = 0
			lastProgressTime = time.Now()
			if !sleepInterruptible(tasker, 800*time.Millisecond) {
				return true
			}
			// Right after BP refill, immediately click "出击" (retrying up to 3 times if still in room lobby).
			a.clickSortieUntilLeftRoom(ctx, tasker, ctrl)
			continue
		}

		// 5. Check "全员重伤" (never spend revive items; wait then retreat).
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_AllWiped", img); err == nil && rec != nil && rec.Hit {
			lastProgressTime = time.Now()
			if wipedSince.IsZero() {
				wipedSince = time.Now()
				notifyMXU(ctx, fmt.Sprintf("⚠️ %s：检测到「全员重伤」，将在 %.0f 秒后自动全员撤退（累计已完成 %d 场）", bossLabel, wipedWait.Seconds(), a.state.total()))
			}
			if time.Since(wipedSince) >= wipedWait {
				_, _ = ctx.RunTask("Battle_Coop_Auto_AllWiped")
				wipedSince = time.Time{}
				if !sleepInterruptible(tasker, 2500*time.Millisecond) {
					return true
				}
				continue
			}
		} else if !wipedSince.IsZero() {
			wipedSince = time.Time{}
		}

		// 6. Rising-edge "战斗结算" battle counter.
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_Settlement", img); err == nil && rec != nil && rec.Hit {
			roomIdleStreak = 0
			roomSortieRetryCount = 0
			if !inSettlement {
				inSettlement = true
				roomCount++
				total := a.state.incTotal()
				lastProgressTime = time.Now()
				stage := ""
				if stageRec, sErr := ctx.RunRecognition("Battle_Coop_Auto_StageName", img); sErr == nil && stageRec != nil {
					stage = normalizeStageKey(joinOCRText(stageRec.DetailJson, 0.5))
				}
				if stage == "" {
					stage = bossLabel
				}
				msg := fmt.Sprintf("⚔️ 特异点讨伐战：已完成第 %d 场（%s，第 %d 房第 %d 场）", total, stage, roomIdx, roomCount)
				if dropSummary := a.tracker.RecordSettlementWithRetry(ctx, tasker, ctrl, img, "特异点讨伐战", stage); dropSummary != "" {
					msg += " | " + dropSummary
				}
				notifyMXU(ctx, msg)
			}
			// Auto-click "继续" button with configurable delay & vanish-verification retry.
			checkImg := img
			if fresh, fErr := ctrl.CacheImage(); fErr == nil && fresh != nil {
				checkImg = fresh
			}
			if cRec, cErr := ctx.RunRecognition("Battle_Coop_Auto_ClickContinue", checkImg); cErr == nil && cRec != nil && cRec.Hit {
				clickContinueWithRetry(ctx, tasker, ctrl, nil)
			}
			if !sleepInterruptible(tasker, 2*time.Second) {
				return true
			}
			continue
		} else {
			inSettlement = false
		}

		// 7. Room Lobby check (between battles or stalled after BP exhaustion / wipe).
		if rec, err := ctx.RunRecognition("Battle_Outlier_InRoomLobby", img); err == nil && rec != nil && rec.Hit {
			curBP := readRoomCurrentBP(ctx, img)
			if curBP >= 0 && curBP < 3 {
				if refillMode == "Disabled" {
					notifyMXU(ctx, fmt.Sprintf("⚠️ %s：当前 BP 不足（%d < 3）且未开启自动补充，任务结束（累计已完成 %d 场）", bossLabel, curBP, a.state.total()))
					_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
					return true
				}
				clickXY(ctrl, 1246, 42)
				if !sleepInterruptible(tasker, 600*time.Millisecond) {
					return true
				}
				if !a.refillBPModal(ctx, tasker, ctrl, targetBP, potionPref, bossLabel) {
					_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Common_BackHome"}})
					return true
				}
				a.clickSortieUntilLeftRoom(ctx, tasker, ctrl)
				roomIdleStreak = 0
				roomSortieRetryCount = 0
				lastProgressTime = time.Now()
				continue
			}

			roomIdleStreak++
			if roomIdleStreak >= 3 {
				roomSortieRetryCount++
				if roomSortieRetryCount >= 4 && freezeTimeout > 0 {
					saveOutlierFreezeShot(a.root, img, "outlier_room_sortie_stuck")
					saveOutlierResumeSnapshot(ctx, a.root, a.state)
					notifyMXU(ctx, fmt.Sprintf("⚠️ %s：房间内连续多次点击「出击」均未进入战斗（疑似卡死），触发自动强杀重启续刷（累计已完成 %d 场）", bossLabel, a.state.total()))
					_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Battle_Outlier_FreezeRecover"}})
					return true
				}
				a.ensureAutoSortieChecked(tasker, ctrl)
				_, _ = ctx.RunTask("Battle_Outlier_RoomClickSortie")
				roomIdleStreak = 0
				if !sleepInterruptible(tasker, 1500*time.Millisecond) {
					return true
				}
				continue
			}

			if !sleepInterruptible(tasker, 2*time.Second) {
				return true
			}
			continue
		} else {
			roomIdleStreak = 0
			roomSortieRetryCount = 0
		}

		// 8. In-battle HUD check: advance progress timer ONLY when HUD text actually changes (prevents silent soft-lock).
		hudText := ""
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_BattleHud", img); err == nil && rec != nil {
			rawHud := joinOCRText(rec.DetailJson, 0.4)
			if isBattleHudText(rawHud) {
				hudText = rawHud
			}
		}
		if hudText != "" {
			if hudText != lastHudText {
				lastHudText = hudText
				lastProgressTime = time.Now()
			}
			if rec, err := ctx.RunRecognition("Battle_Core_EnableAuto", img); err == nil && rec != nil && rec.Hit {
				_, _ = ctx.RunTask("Battle_Core_EnableAuto")
			}
		} else if time.Since(lastProgressTime) >= 10*time.Second {
			// Dismiss occasional non-battle blank-close popups without interfering with normal settlement.
			if rec, err := ctx.RunRecognition("Common_ClickBlankClose", img); err == nil && rec != nil && rec.Hit {
				_, _ = ctx.RunTask("Common_ClickBlankClose")
			}
		}

		// 9. Soft-freeze watchdog: if no real progress for freezeTimeout, save screenshot and restart client.
		if freezeTimeout > 0 && time.Since(lastProgressTime) >= freezeTimeout {
			saveOutlierFreezeShot(a.root, img, "outlier_freeze")
			saveOutlierResumeSnapshot(ctx, a.root, a.state)
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：连续 %.0f 分钟无进度推进（疑似画面卡死/加载卡住），触发自动强杀重启续刷（累计已完成 %d 场）", bossLabel, freezeTimeout.Minutes(), a.state.total()))
			_ = ctx.OverrideNext(arg.CurrentTaskName, []maa.NextItem{{Name: "Battle_Outlier_FreezeRecover"}})
			return true
		}

		if !sleepInterruptible(tasker, 2*time.Second) {
			return true
		}
	}
}
