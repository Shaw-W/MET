//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"image"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
)

type OutlierRoomState struct {
	mu           sync.Mutex
	bossLabel    string
	visibility   string
	refillMode   string
	potionPref   string
	targetBP     int
	autoRecreate bool
	sessionTotal int
	roomIndex    int
}

func (s *OutlierRoomState) snapshot() (bossLabel, visibility, refillMode, potionPref string, targetBP int, autoRecreate bool, total, roomIdx int) {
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
}

type configOutlierRoomParam struct {
	BossLabel    string `json:"boss_label"`
	Visibility   string `json:"visibility"`
	RefillMode   string `json:"refill_mode"`
	PotionPref   string `json:"potion_pref"`
	TargetBP     string `json:"target_bp"`
	AutoRecreate *bool  `json:"auto_recreate"`
	ResetCounter bool   `json:"reset_counter"`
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
	defer a.state.mu.Unlock()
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
	if p.ResetCounter {
		a.state.sessionTotal = 0
		a.state.roomIndex = 0
	}
	return true
}

type RunOutlierRoomSessionAction struct {
	state *OutlierRoomState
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
			return false
		}
		img = captureFrame(ctrl)
		if img != nil {
			if rec, err := ctx.RunRecognition("Battle_Outlier_BPRefillPopup", img); err == nil && rec != nil && rec.Hit {
				modalReady = true
				break
			}
		}
		if !sleepInterruptible(tasker, 350*time.Millisecond) {
			return false
		}
	}
	if !modalReady || img == nil {
		return false
	}

	beforeBP, afterBP := readBPModalValues(ctx, img)
	if beforeBP >= targetBP && beforeBP >= 3 {
		closeBPRefillModal(tasker, ctrl)
		return true
	}

	rawSlots, sawZeroOnly := detectBPBottleSlots(ctx, img)
	if sawZeroOnly {
		notifyMXU(ctx, fmt.Sprintf("⚠️ %s：BP 药库存为 0，无法继续补充", bossLabel))
		closeBPRefillModal(tasker, ctrl)
		return false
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
			return false
		}
		slots = []bpBottleSlot{*smallSlot}
		if bigSlot != nil {
			deselectSlot = bigSlot
		}
	case "BigOnly":
		if bigSlot == nil {
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：未检测到大瓶 BP 药（+6 BP），且策略为「仅大瓶」，停止补充", bossLabel))
			closeBPRefillModal(tasker, ctrl)
			return false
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
			return false
		}
		if beforeBP >= 0 {
			afterBP = beforeBP
		}
		// Immediately select 1 bottle of the preferred slot so afterBP always renders cleanly.
		clickXY(ctrl, slots[0].centerX, slots[0].iconY)
		if !sleepInterruptible(tasker, 300*time.Millisecond) {
			return false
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

	slotIdx := 0
	stagnant := 0
	longPresses := 0
	if afterBP < beforeBP && beforeBP >= 0 {
		afterBP = beforeBP
	}

	for iter := 0; iter < 180; iter++ {
		if tasker.Stopping() {
			return false
		}
		if afterBP >= targetBP || afterBP >= 900 {
			break
		}

		slot := slots[slotIdx]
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
				return false
			}
		} else if bottlesNeeded >= 4 {
			for k := 0; k < 3; k++ {
				if tasker.Stopping() {
					return false
				}
				clickXY(ctrl, slot.centerX, slot.iconY)
				if !sleepInterruptible(tasker, 65*time.Millisecond) {
					return false
				}
			}
			if !sleepInterruptible(tasker, 180*time.Millisecond) {
				return false
			}
		} else {
			clickXY(ctrl, slot.centerX, slot.iconY)
			if !sleepInterruptible(tasker, 180*time.Millisecond) {
				return false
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
						return false
					}
					clickXY(ctrl, slot.minusX, slot.minusY)
					if !sleepInterruptible(tasker, 120*time.Millisecond) {
						return false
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
				if slotIdx+1 < len(slots) {
					slotIdx++
					stagnant = 0
					clickXY(ctrl, slots[slotIdx].centerX, slots[slotIdx].iconY)
					if !sleepInterruptible(tasker, 250*time.Millisecond) {
						return false
					}
					if imgSw := captureFrame(ctrl); imgSw != nil {
						if _, swAfter := readBPModalValues(ctx, imgSw); swAfter > afterBP {
							afterBP = swAfter
						}
					}
				} else {
					break
				}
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
			return true
		}
		notifyMXU(ctx, fmt.Sprintf("⚠️ %s：BP 无法继续增加（当前 %d，策略：%s），停止任务", bossLabel, beforeBP, potionPrefDisplayName(potionPref)))
		return false
	}

	if beforeBP >= 0 && afterBP > beforeBP {
		notifyMXU(ctx, fmt.Sprintf("🔋 自动补 BP（%s）：BP %d -> %d（目标 %d，%s）", bossLabel, beforeBP, afterBP, targetBP, potionPrefDisplayName(potionPref)))
	} else {
		notifyMXU(ctx, fmt.Sprintf("🔋 自动补 BP（%s）：已按目标 %d 执行补充（%s）", bossLabel, targetBP, potionPrefDisplayName(potionPref)))
	}

	// Click "使用" button ([751, 398, 102, 49]).
	_, _ = ctx.RunTask("Battle_Outlier_BPRefillConfirm")
	if !sleepInterruptible(tasker, 900*time.Millisecond) {
		return false
	}

	// Dismiss any reward/blank-close overlay or lingering "回复BP" modal.
	for i := 0; i < 4; i++ {
		if tasker.Stopping() {
			return false
		}
		imgPost := captureFrame(ctrl)
		if imgPost == nil {
			break
		}
		if rec, err := ctx.RunRecognition("Common_ClickBlankClose", imgPost); err == nil && rec != nil && rec.Hit {
			_, _ = ctx.RunTask("Common_ClickBlankClose")
			if !sleepInterruptible(tasker, 450*time.Millisecond) {
				return false
			}
			continue
		}
		if rec, err := ctx.RunRecognition("Battle_Outlier_BPRefillPopup", imgPost); err == nil && rec != nil && rec.Hit {
			closeBPRefillModal(tasker, ctrl)
			continue
		}
		break
	}
	return true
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

func (a *RunOutlierRoomSessionAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	bossLabel, visibility, refillMode, potionPref, targetBP, autoRecreate, _, _ := a.state.snapshot()
	roomIdx := a.state.nextRoomIndex()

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

	// Phase C: Continuous monitoring loop.
	inSettlement := false
	roomCount := 0
	roomIdleStreak := 0
	createRoomStreak := 0
	lastProgressTime := time.Now()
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

		// 3. Check network disconnect.
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_NetworkDisconnect", img); err == nil && rec != nil && rec.Hit {
			notifyMXU(ctx, fmt.Sprintf("⚠️ %s：检测到网络断开（累计已完成 %d 场），尝试自动重连…", bossLabel, a.state.total()))
			_, _ = ctx.RunTask("Battle_Coop_Auto_NetworkDisconnect")
			if !sleepInterruptible(tasker, 2*time.Second) {
				return true
			}
			continue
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
			lastProgressTime = time.Now()
			if !sleepInterruptible(tasker, 800*time.Millisecond) {
				return true
			}
			// If back in Room Lobby right after BP refill, resume auto-sortie immediately instead of waiting for idle fallback.
			if imgPost := captureFrame(ctrl); imgPost != nil {
				if lobRec, lobErr := ctx.RunRecognition("Battle_Outlier_InRoomLobby", imgPost); lobErr == nil && lobRec != nil && lobRec.Hit {
					a.ensureAutoSortieChecked(tasker, ctrl)
					_, _ = ctx.RunTask("Battle_Outlier_RoomClickSortie")
					if !sleepInterruptible(tasker, 1500*time.Millisecond) {
						return true
					}
				}
			}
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
				notifyMXU(ctx, fmt.Sprintf("⚔️ 特异点讨伐战：已完成第 %d 场（%s，第 %d 房第 %d 场）", total, stage, roomIdx, roomCount))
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
			lastProgressTime = time.Now()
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
				a.ensureAutoSortieChecked(tasker, ctrl)
				_, _ = ctx.RunTask("Battle_Outlier_RoomClickSortie")
				roomIdleStreak = 0
				if !sleepInterruptible(tasker, 1500*time.Millisecond) {
					return true
				}
				continue
			}

			roomIdleStreak++
			if roomIdleStreak >= 6 {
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
		}

		// 8. In-battle HUD check + keep auto-battle ON if "手动" appears.
		hudVisible := false
		if rec, err := ctx.RunRecognition("Battle_Coop_Auto_BattleHud", img); err == nil && rec != nil {
			if isBattleHudText(joinOCRText(rec.DetailJson, 0.4)) {
				hudVisible = true
				lastProgressTime = time.Now()
			}
		}
		if hudVisible {
			if rec, err := ctx.RunRecognition("Battle_Core_EnableAuto", img); err == nil && rec != nil && rec.Hit {
				_, _ = ctx.RunTask("Battle_Core_EnableAuto")
			}
		} else if time.Since(lastProgressTime) >= 10*time.Second {
			// Dismiss occasional non-battle blank-close popups without interfering with normal settlement.
			if rec, err := ctx.RunRecognition("Common_ClickBlankClose", img); err == nil && rec != nil && rec.Hit {
				_, _ = ctx.RunTask("Common_ClickBlankClose")
			}
		}

		if !sleepInterruptible(tasker, 2*time.Second) {
			return true
		}
	}
}
