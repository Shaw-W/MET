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

type taskRepeatParam struct {
	Key        string   `json:"key"`
	Reset      bool     `json:"reset"`
	Max        string   `json:"max"`
	Label      string   `json:"label"`
	RepeatNext []string `json:"repeat_next"`
	ExitNext   []string `json:"exit_next"`
}

type TaskRepeatAction struct {
	mu     sync.Mutex
	counts map[string]int
}

func parseTaskRepeatMax(raw string) int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 1
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 1
	}
	if n < 0 {
		return 1
	}
	return n
}

func parseNextItems(names []string) []maa.NextItem {
	out := make([]maa.NextItem, 0, len(names))
	for _, raw := range names {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		item := maa.NextItem{}
		for strings.HasPrefix(s, "[") {
			end := strings.Index(s, "]")
			if end < 0 {
				break
			}
			tag := strings.ToLower(strings.TrimSpace(s[1:end]))
			s = strings.TrimSpace(s[end+1:])
			switch tag {
			case "jumpback":
				item.JumpBack = true
			case "anchor":
				item.Anchor = true
			}
		}
		if s == "" {
			continue
		}
		item.Name = s
		out = append(out, item)
	}
	return out
}

func (a *TaskRepeatAction) Run(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	var p taskRepeatParam
	if strings.TrimSpace(arg.CustomActionParam) != "" {
		_ = json.Unmarshal([]byte(arg.CustomActionParam), &p)
	}
	key := strings.TrimSpace(p.Key)
	if key == "" {
		key = "default"
	}
	label := strings.TrimSpace(p.Label)
	if label == "" {
		label = key
	}

	a.mu.Lock()
	if a.counts == nil {
		a.counts = make(map[string]int)
	}
	if p.Reset {
		a.counts[key] = 0
		a.mu.Unlock()
		return true
	}

	maxRounds := parseTaskRepeatMax(p.Max)
	a.counts[key]++
	cur := a.counts[key]

	shouldRepeat := maxRounds == 0 || cur < maxRounds
	if !shouldRepeat {
		a.counts[key] = 0
	}
	a.mu.Unlock()

	if shouldRepeat {
		if maxRounds == 0 {
			notifyMXU(ctx, fmt.Sprintf("🔁 %s：已完成第 %d 轮，继续下一轮（无限续刷）", label, cur))
		} else {
			notifyMXU(ctx, fmt.Sprintf("🔁 %s：已完成第 %d/%d 轮，继续下一轮", label, cur, maxRounds))
		}
		if items := parseNextItems(p.RepeatNext); len(items) > 0 {
			_ = ctx.OverrideNext(arg.CurrentTaskName, items)
		}
	} else {
		if maxRounds > 1 {
			notifyMXU(ctx, fmt.Sprintf("✅ %s：已完成全部 %d 轮", label, maxRounds))
		}
		if items := parseNextItems(p.ExitNext); len(items) > 0 {
			_ = ctx.OverrideNext(arg.CurrentTaskName, items)
		}
	}
	return true
}
