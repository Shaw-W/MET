//go:build windows

package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
)

//go:embed drop_report_template.html
var dropReportHTMLTemplate string

type htmlReportPayload struct {
	GeneratedAt string             `json:"generated_at"`
	Today       string             `json:"today"`
	Reports     []*DailyDropReport `json:"reports"`
	Icons       map[string]string  `json:"icons"` // item_id -> data:image/png;base64,...
}

// GenerateHTMLReport builds data/drops/report.html with all historical daily JSON files
// and inline base64 PNG icons (100% offline, single-file shareable, MAA-style daily report).
func (dt *DropTracker) GenerateHTMLReport() (string, error) {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	return dt.generateHTMLReportLocked()
}

func (dt *DropTracker) generateHTMLReportLocked() (string, error) {
	reports := dt.listDailyReportsLocked()
	icons := make(map[string]string)

	for _, rep := range reports {
		for _, st := range rep.Stages {
			for id, it := range st.Items {
				if _, seen := icons[id]; seen {
					continue
				}
				iconRel := it.Icon
				if iconRel == "" {
					iconRel = "icons/" + id + ".png"
				}
				absIcon := filepath.Join(dt.dropDir(), filepath.FromSlash(iconRel))
				if raw, err := os.ReadFile(absIcon); err == nil && len(raw) > 0 {
					icons[id] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
				}
			}
		}
	}

	payload := htmlReportPayload{
		GeneratedAt: time.Now().Format("2006-01-02 15:04:05"),
		Today:       time.Now().Format("2006-01-02"),
		Reports:     reports,
		Icons:       icons,
	}
	if payload.Reports == nil {
		payload.Reports = []*DailyDropReport{}
	}

	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	// Safely escape </script> inside inline JSON script block.
	safeJSON := strings.ReplaceAll(string(jsonBytes), "</", `<\/`)

	html := strings.Replace(dropReportHTMLTemplate, "__MET_DROP_DATA__", safeJSON, 1)
	outPath := filepath.Join(dt.dropDir(), "report.html")
	if err := atomicWriteFile(outPath, []byte(html)); err != nil {
		return "", err
	}
	return outPath, nil
}

// TodaySummaryText returns a concise human-readable summary of today's drops for MXU logs.
func (dt *DropTracker) TodaySummaryText() string {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	today := time.Now().Format("2006-01-02")
	rep := dt.loadDailyReportLocked(today)
	if rep.TotalBattles == 0 || len(rep.Stages) == 0 {
		return fmt.Sprintf("📊 今日（%s）暂无战斗掉落记录", today)
	}

	totals := make(map[string]*ItemDropStat)
	for _, st := range rep.Stages {
		for id, it := range st.Items {
			cur, ok := totals[id]
			if !ok {
				cp := *it
				totals[id] = &cp
			} else {
				cur.Count += it.Count
				cur.DropBattles += it.DropBattles
			}
		}
	}
	list := make([]*ItemDropStat, 0, len(totals))
	for _, it := range totals {
		list = append(list, it)
	}
	sort.Slice(list, func(i, j int) bool {
		ri, rj := rarityRank(list[i].Rarity), rarityRank(list[j].Rarity)
		if ri != rj {
			return ri > rj
		}
		if list[i].Count != list[j].Count {
			return list[i].Count > list[j].Count
		}
		return list[i].ItemID < list[j].ItemID
	})

	maxShow := 8
	if len(list) < maxShow {
		maxShow = len(list)
	}
	parts := make([]string, 0, maxShow)
	for i := 0; i < maxShow; i++ {
		parts = append(parts, fmt.Sprintf("%s×%d", list[i].Name, list[i].Count))
	}
	suffix := ""
	if len(list) > maxShow {
		suffix = fmt.Sprintf(" 等 %d 种", len(list))
	}
	return fmt.Sprintf("📊 今日掉落日报（%s｜共 %d 场 / %d 个关卡）：%s%s",
		today, rep.TotalBattles, len(rep.Stages), strings.Join(parts, "、"), suffix)
}

func rarityRank(rar string) int {
	switch strings.ToUpper(strings.TrimSpace(rar)) {
	case "SP":
		return 5
	case "SSR":
		return 4
	case "SR":
		return 3
	case "R":
		return 2
	case "N":
		return 1
	default:
		return 0
	}
}

func openFileInBrowser(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	cmd := exec.Command("cmd", "/c", "start", "", abs)
	return cmd.Start()
}

type OpenDropReportAction struct {
	tracker *DropTracker
}

type openDropReportParam struct {
	OpenBrowser *bool `json:"open_browser"`
}

func (a *OpenDropReportAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	if a.tracker == nil {
		return true
	}
	openBrowser := true
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		var p openDropReportParam
		if err := json.Unmarshal([]byte(arg.CustomActionParam), &p); err == nil && p.OpenBrowser != nil {
			openBrowser = *p.OpenBrowser
		}
	}

	reportPath, err := a.tracker.GenerateHTMLReport()
	if err != nil {
		notifyMXU(ctx, fmt.Sprintf("⚠️ 生成掉落日报失败：%v", err))
		return true
	}
	notifyMXU(ctx, a.tracker.TodaySummaryText())
	if openBrowser {
		if err := openFileInBrowser(reportPath); err != nil {
			notifyMXU(ctx, fmt.Sprintf("📄 掉落日报已生成：%s（自动打开浏览器失败：%v）", reportPath, err))
		} else {
			notifyMXU(ctx, fmt.Sprintf("🌐 已在浏览器中打开掉落日报：%s", reportPath))
		}
	} else {
		notifyMXU(ctx, fmt.Sprintf("📄 掉落日报已更新：%s", reportPath))
	}
	return true
}
