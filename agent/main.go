//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procFindWindowW              = user32.NewProc("FindWindowW")
	procIsIconic                 = user32.NewProc("IsIconic")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW          = kernel32.NewProc("Process32FirstW")
	procProcess32NextW           = kernel32.NewProc("Process32NextW")
	procOpenProcess              = kernel32.NewProc("OpenProcess")
	procTerminateProcess         = kernel32.NewProc("TerminateProcess")
	procWaitForSingleObject      = kernel32.NewProc("WaitForSingleObject")
	procCreateMutexW             = kernel32.NewProc("CreateMutexW")
)

const (
	th32csSnapProcess      = 0x00000002
	processTerminate       = 0x0001
	synchronizeAccess      = 0x00100000
	waitInfinite           = 0xFFFFFFFF
	swRestore              = 9
	errorAlreadyExists     = 183
	restartBreakerWindow   = 15 * time.Minute
	restartBreakerMaxCount = 3
)

type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

type pretaskOptions struct {
	PCGamePathMode string `json:"PCGamePathMode"`
	PCGameExePath  struct {
		GameExe string `json:"GameExe"`
	} `json:"PCGameExePath"`
}

type mxuConfig struct {
	LastActiveInstanceID string `json:"lastActiveInstanceId"`
	Settings             struct {
		WebServerEnabled *bool `json:"webServerEnabled"`
		WebServerPort    int   `json:"webServerPort"`
	} `json:"settings"`
	Instances []struct {
		ID          string `json:"id"`
		SavedDevice struct {
			ConnectedProgramPath string `json:"connectedProgramPath"`
		} `json:"savedDevice"`
	} `json:"instances"`
}

func findProcessPIDs(targetName string) []uint32 {
	snap, _, _ := procCreateToolhelp32Snapshot.Call(th32csSnapProcess, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return nil
	}
	defer syscall.CloseHandle(syscall.Handle(snap))

	var entry processEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	r, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	if r == 0 {
		return nil
	}

	var pids []uint32
	for {
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, targetName) {
			pids = append(pids, entry.ProcessID)
		}
		r, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&entry)))
		if r == 0 {
			break
		}
	}
	return pids
}

func killProcess(pid uint32) error {
	h, _, err := procOpenProcess.Call(processTerminate, 0, uintptr(pid))
	if h == 0 {
		return err
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	r, _, err := procTerminateProcess.Call(h, 1)
	if r == 0 {
		return err
	}
	return nil
}

// watchParentProcess exits immediately if the parent process (MXU / MET.exe) terminates,
// preventing orphaned met-service.exe instances from lingering in the background.
func watchParentProcess(onExit func()) {
	ppid := os.Getppid()
	if ppid <= 0 {
		return
	}
	h, _, _ := procOpenProcess.Call(synchronizeAccess, 0, uintptr(ppid))
	if h == 0 {
		// Parent already exited before we could open it.
		if onExit != nil {
			onExit()
		}
		os.Exit(0)
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	_, _, _ = procWaitForSingleObject.Call(h, waitInfinite)
	if onExit != nil {
		go onExit()
		time.Sleep(300 * time.Millisecond)
	}
	os.Exit(0)
}

func findGameWindow() uintptr {
	cls, _ := syscall.UTF16PtrFromString("UnityWndClass")
	for _, title := range []string{"eternaltree", "悠久之树"} {
		t, _ := syscall.UTF16PtrFromString(title)
		hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(t)))
		if hwnd != 0 {
			vis, _, _ := procIsWindowVisible.Call(hwnd)
			if vis != 0 {
				return hwnd
			}
		}
	}
	return 0
}

func restoreIfMinimized(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
		time.Sleep(300 * time.Millisecond)
	}
}

func rootDir() string {
	exe, err := os.Executable()
	if err != nil {
		cwd, _ := os.Getwd()
		return cwd
	}
	// agent/met-service.exe -> parent of agent/
	dir := filepath.Dir(exe)
	if strings.EqualFold(filepath.Base(dir), "agent") {
		return filepath.Dir(dir)
	}
	return dir
}

func loadMXUConfig(root string) *mxuConfig {
	data, err := os.ReadFile(filepath.Join(root, "config", "mxu-MET.json"))
	if err != nil {
		return nil
	}
	var cfg mxuConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil
	}
	return &cfg
}

func findGameExeAuto(root string) string {
	// 1. Check savedDevice.connectedProgramPath in config/mxu-MET.json
	if cfg := loadMXUConfig(root); cfg != nil {
		for _, inst := range cfg.Instances {
			p := strings.TrimSpace(inst.SavedDevice.ConnectedProgramPath)
			if p != "" {
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}
	}
	// 2. Check common TapTap install locations
	for _, drive := range []string{"C", "D", "E", "F"} {
		pattern := fmt.Sprintf(`%s:\TapTap\PC Games\176733\*\eternaltree.exe`, drive)
		matches, _ := filepath.Glob(pattern)
		if len(matches) > 0 {
			return matches[0]
		}
	}
	return ""
}

func launchExe(exePath string) error {
	cmd := exec.Command(exePath)
	cmd.Dir = filepath.Dir(exePath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: 0x00000200, // CREATE_NEW_PROCESS_GROUP
	}
	return cmd.Start()
}

func waitForStableGameWindow(timeout time.Duration) uintptr {
	var stableHwnd uintptr
	var stableSince time.Time
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		hwnd := findGameWindow()
		if hwnd != 0 {
			if hwnd != stableHwnd {
				stableHwnd = hwnd
				stableSince = time.Now()
			} else if time.Since(stableSince) >= 3*time.Second {
				restoreIfMinimized(hwnd)
				return hwnd
			}
		} else {
			stableHwnd = 0
		}
		time.Sleep(500 * time.Millisecond)
	}
	return 0
}

func connectMXUWin32(root string, hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	cfg := loadMXUConfig(root)
	if cfg == nil {
		return
	}
	port := 12701
	if cfg.Settings.WebServerPort > 0 {
		port = cfg.Settings.WebServerPort
	}
	if cfg.Settings.WebServerEnabled != nil && !*cfg.Settings.WebServerEnabled {
		return
	}
	instanceID := cfg.LastActiveInstanceID
	if instanceID == "" && len(cfg.Instances) > 0 {
		instanceID = cfg.Instances[0].ID
	}
	if instanceID == "" {
		return
	}
	client := &http.Client{Timeout: 5 * time.Second}
	connectPayload, _ := json.Marshal(map[string]any{
		"type":               "Win32",
		"handle":             uint64(hwnd),
		"screencap_method":   2, // FramePool
		"mouse_method":       1, // Seize
		"keyboard_method":    1, // Seize
		"display_short_side": 720,
	})
	resp, err := client.Post(
		fmt.Sprintf("http://127.0.0.1:%d/api/maa/instances/%s/connect", port, instanceID),
		"application/json",
		bytes.NewReader(connectPayload),
	)
	if err == nil {
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		time.Sleep(1500 * time.Millisecond)
	}
}

func runPretaskLaunchPC(optJSON string) int {
	root := rootDir()

	// 1. If eternaltree.exe is already running, restore if minimized, ensure MXU Win32 is connected, and exit 0.
	if pids := findProcessPIDs("eternaltree.exe"); len(pids) > 0 {
		hwnd := findGameWindow()
		restoreIfMinimized(hwnd)
		connectMXUWin32(root, hwnd)
		fmt.Printf("[MET] 检测到 eternaltree.exe 已在运行 (PID=%d)，跳过启动。\n", pids[0])
		return 0
	}

	// 2. Parse optional pretask JSON from MXU.
	pathMode := "Auto"
	exePath := ""
	if strings.TrimSpace(optJSON) != "" {
		var opts pretaskOptions
		if err := json.Unmarshal([]byte(optJSON), &opts); err == nil {
			if opts.PCGamePathMode != "" {
				pathMode = opts.PCGamePathMode
			}
			exePath = strings.Trim(strings.TrimSpace(opts.PCGameExePath.GameExe), `"`)
		}
	}

	// 3. Auto-detect when mode is Auto or path empty.
	if pathMode == "Auto" || exePath == "" {
		if detected := findGameExeAuto(root); detected != "" {
			exePath = detected
			fmt.Printf("[MET] 自动探测到游戏路径: %s\n", exePath)
		}
	}

	if exePath == "" {
		fmt.Fprintln(os.Stderr, "[MET] 未检测到运行中的 eternaltree.exe，请在「启动 eternaltree.exe」中配置路径或先手动启动游戏。")
		return 1
	}
	if _, err := os.Stat(exePath); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] 游戏路径不存在: %s\n", exePath)
		return 1
	}

	fmt.Printf("[MET] 正在启动游戏: %s\n", exePath)
	if err := launchExe(exePath); err != nil {
		fmt.Fprintf(os.Stderr, "[MET] 启动失败: %v\n", err)
		return 1
	}

	hwnd := waitForStableGameWindow(60 * time.Second)
	if hwnd != 0 {
		connectMXUWin32(root, hwnd)
		fmt.Printf("[MET] 游戏窗口已稳定就绪并连接 (hwnd=%d)。\n", hwnd)
		return 0
	}

	fmt.Fprintln(os.Stderr, "[MET] 启动游戏超时（60秒内未检测到稳定的 eternaltree 可见主窗口）。")
	return 1
}

func acquireRestartMutex() (syscall.Handle, bool) {
	namePtr, err := syscall.UTF16PtrFromString("Local\\MET_RestartPC_Lock")
	if err != nil {
		return 0, true
	}
	h, _, callErr := procCreateMutexW.Call(0, 1, uintptr(unsafe.Pointer(namePtr)))
	if h == 0 {
		return 0, true
	}
	if errno, ok := callErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		_ = syscall.CloseHandle(syscall.Handle(h))
		return 0, false
	}
	return syscall.Handle(h), true
}

func pruneRestartHistory(timestamps []int64, now time.Time, window time.Duration) []int64 {
	if len(timestamps) == 0 {
		return nil
	}
	cutoff := now.Add(-window).Unix()
	maxFuture := now.Unix() + 60
	out := make([]int64, 0, len(timestamps))
	for _, ts := range timestamps {
		if ts >= cutoff && ts <= maxFuture {
			out = append(out, ts)
		}
	}
	return out
}

func loadRestartHistory(historyPath string, now time.Time, window time.Duration) []int64 {
	data, err := os.ReadFile(historyPath)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	var raw []int64
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	return pruneRestartHistory(raw, now, window)
}

func checkRestartCircuitBreaker(historyPath string, now time.Time, window time.Duration, maxCount int) (bool, int) {
	recent := loadRestartHistory(historyPath, now, window)
	if maxCount > 0 && len(recent) >= maxCount {
		return false, len(recent)
	}
	return true, len(recent)
}

func recordRestartAttempt(historyPath string, now time.Time, window time.Duration) (int, error) {
	recent := loadRestartHistory(historyPath, now, window)
	recent = append(recent, now.Unix())
	payload, err := json.Marshal(recent)
	if err != nil {
		return len(recent), err
	}
	return len(recent), os.WriteFile(historyPath, payload, 0o644)
}

func runRestartPC(mode string) int {
	root := rootDir()
	logDir := filepath.Join(root, "debug")
	_ = os.MkdirAll(logDir, 0o755)
	logPath := filepath.Join(logDir, "met_coop_watchdog.log")

	logf := func(format string, args ...any) {
		msg := fmt.Sprintf("[%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = f.WriteString(msg)
			_ = f.Close()
		}
	}

	// Prevent concurrent --restart-coop / --restart-outlier stampedes that kill each other's newly launched window.
	mtx, acquired := acquireRestartMutex()
	if !acquired {
		logf("已有重启续刷流程正在执行，跳过重复触发 (mode=%s)", mode)
		return 0
	}
	if mtx != 0 {
		defer syscall.CloseHandle(mtx)
	}
	stampPath := filepath.Join(logDir, "met_restart_last.ts")
	if st, err := os.Stat(stampPath); err == nil && time.Since(st.ModTime()) < 25*time.Second {
		logf("距上次重启完成不足 25 秒（%.0fs），跳过重复触发 (mode=%s)", time.Since(st.ModTime()).Seconds(), mode)
		return 0
	}

	cfg := loadMXUConfig(root)
	instanceID := ""
	port := 12701
	webEnabled := true
	if cfg != nil {
		instanceID = cfg.LastActiveInstanceID
		if cfg.Settings.WebServerPort > 0 {
			port = cfg.Settings.WebServerPort
		}
		if cfg.Settings.WebServerEnabled != nil {
			webEnabled = *cfg.Settings.WebServerEnabled
		}
		if instanceID == "" && len(cfg.Instances) > 0 {
			instanceID = cfg.Instances[0].ID
		}
	}

	client := &http.Client{Timeout: 30 * time.Second}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	// Circuit breaker: stop auto-restarting if triggered too frequently (e.g. during server maintenance).
	historyPath := filepath.Join(logDir, "met_restart_history.json")
	now := time.Now()
	allowed, recentCount := checkRestartCircuitBreaker(historyPath, now, restartBreakerWindow, restartBreakerMaxCount)
	if !allowed {
		logf("熔断触发: 最近 %d 分钟内已连续重启 %d 次（上限 %d 次），疑似停服维护或客户端持续异常，已自动停止续刷 (mode=%s)。",
			int(restartBreakerWindow.Minutes()), recentCount, restartBreakerMaxCount, mode)
		if webEnabled && instanceID != "" {
			if stopResp, sErr := client.Post(fmt.Sprintf("%s/api/maa/instances/%s/tasks/stop", baseURL, instanceID), "application/json", bytes.NewReader([]byte("{}"))); sErr == nil {
				_, _ = io.ReadAll(stopResp.Body)
				_ = stopResp.Body.Close()
			}
		}
		return 0
	}
	attemptCount, _ := recordRestartAttempt(historyPath, now, restartBreakerWindow)

	modeLabel := "联机自动战斗"
	if mode == "outlier" {
		modeLabel = "特异点讨伐战"
	} else if mode == "astral" {
		modeLabel = "星垣异闻"
	}
	logf("检测到%s画面/流程卡死，开始执行 PC 客户端强杀与重启续刷流程（近%d分钟第 %d/%d 次）...",
		modeLabel, int(restartBreakerWindow.Minutes()), attemptCount, restartBreakerMaxCount)

	// Stop any running MXU task queue BEFORE killing eternaltree.exe so the old task
	// cannot keep running against a dead white window or block /tasks/start.
	if webEnabled && instanceID != "" {
		if stopResp, sErr := client.Post(fmt.Sprintf("%s/api/maa/instances/%s/tasks/stop", baseURL, instanceID), "application/json", bytes.NewReader([]byte("{}"))); sErr == nil {
			sBody, _ := io.ReadAll(stopResp.Body)
			_ = stopResp.Body.Close()
			logf("前置停止旧任务队列响应 (%d): %s", stopResp.StatusCode, strings.TrimSpace(string(sBody)))
		}
	}
	time.Sleep(2 * time.Second)

	for _, pid := range findProcessPIDs("eternaltree.exe") {
		logf("强杀卡死进程 eternaltree.exe (PID=%d)", pid)
		_ = killProcess(pid)
	}
	time.Sleep(2 * time.Second)

	exePath := findGameExeAuto(root)
	if exePath == "" {
		logf("错误: 未找到 eternaltree.exe 路径，无法自动重启。")
		return 1
	}

	logf("正在重新启动游戏: %s", exePath)
	if err := launchExe(exePath); err != nil {
		logf("错误: 启动游戏失败: %v", err)
		return 1
	}

	// Wait for Unity's visible main window to stabilize (Unity often destroys an initial splash hwnd).
	var newHwnd uint64
	var stableSince time.Time
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		hwnd := findGameWindow()
		if hwnd != 0 {
			if uint64(hwnd) != newHwnd {
				newHwnd = uint64(hwnd)
				stableSince = time.Now()
			} else if time.Since(stableSince) >= 3*time.Second {
				restoreIfMinimized(hwnd)
				_, _, _ = procSetForegroundWindow.Call(hwnd)
				break
			}
		} else {
			newHwnd = 0
		}
		time.Sleep(500 * time.Millisecond)
	}
	if newHwnd == 0 {
		logf("错误: 60秒内未检测到稳定的 eternaltree 可见主窗口。")
		return 1
	}

	logf("检测到稳定游戏窗口 hwnd=%d，准备重连 MXU...", newHwnd)

	if !webEnabled || instanceID == "" {
		logf("提示: MXU 本地 Web 服务未启用或未找到实例 ID，已完成客户端重启。")
		_ = os.WriteFile(stampPath, []byte(time.Now().Format(time.RFC3339)), 0o644)
		return 0
	}

	connectPayload, _ := json.Marshal(map[string]any{
		"type":               "Win32",
		"handle":             newHwnd,
		"screencap_method":   2, // FramePool
		"mouse_method":       1, // Seize
		"keyboard_method":    1, // Seize
		"display_short_side": 720,
	})
	resp, err := client.Post(fmt.Sprintf("%s/api/maa/instances/%s/connect", baseURL, instanceID), "application/json", bytes.NewReader(connectPayload))
	if err != nil {
		logf("重连 MXU 失败: %v", err)
		return 1
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	logf("重连响应 (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	if resp.StatusCode >= 300 {
		return 1
	}

	time.Sleep(1 * time.Second)
	resPayload, _ := json.Marshal(map[string]any{
		"paths": []string{
			filepath.Join(root, "resource", "base"),
			filepath.Join(root, "resource", "win32"),
		},
	})
	if resResp, resErr := client.Post(fmt.Sprintf("%s/api/maa/instances/%s/resource/load", baseURL, instanceID), "application/json", bytes.NewReader(resPayload)); resErr == nil {
		resBody, _ := io.ReadAll(resResp.Body)
		_ = resResp.Body.Close()
		logf("重载资源响应 (%d): %s", resResp.StatusCode, strings.TrimSpace(string(resBody)))
	}
	// Wait for async controller connect & resource load to finish, with retries on "Tasker not properly initialized".
	time.Sleep(4 * time.Second)

	resumeEntry := "Battle_Coop_Auto_Start"
	resumeOverride := "{}"
	if mode == "outlier" {
		resumeEntry = "Battle_Outlier_Start"
		resumePath := filepath.Join(root, "debug", "outlier_resume.json")
		if raw, rErr := os.ReadFile(resumePath); rErr == nil && len(bytes.TrimSpace(raw)) > 0 {
			resumeOverride = string(bytes.TrimSpace(raw))
			logf("已加载特异点续刷配置快照 (%d bytes)", len(resumeOverride))
		} else {
			logf("提示: 未找到特异点续刷快照 (%v)，将使用默认配置续刷", rErr)
		}
	} else if mode == "astral" {
		resumeEntry = "Activity_Astral_Start"
		resumePath := filepath.Join(root, "debug", "astral_resume.json")
		if raw, rErr := os.ReadFile(resumePath); rErr == nil && len(bytes.TrimSpace(raw)) > 0 {
			resumeOverride = string(bytes.TrimSpace(raw))
			logf("已加载星垣异闻续刷配置快照 (%d bytes)", len(resumeOverride))
		} else {
			logf("提示: 未找到星垣异闻续刷快照 (%v)，将使用默认配置续刷", rErr)
		}
	}

	tasksPayload, _ := json.Marshal(map[string]any{
		"tasks": []map[string]string{
			{"entry": "Startup_Launch", "pipeline_override": "{}"},
			{"entry": resumeEntry, "pipeline_override": resumeOverride},
		},
		"agent_configs": []map[string]any{
			{
				"child_exec": "agent/met-service.exe",
				"child_args": []string{"--agent"},
			},
		},
	})
	for attempt := 1; attempt <= 6; attempt++ {
		resp2, err := client.Post(fmt.Sprintf("%s/api/maa/instances/%s/tasks/start", baseURL, instanceID), "application/json", bytes.NewReader(tasksPayload))
		if err != nil {
			logf("派发续刷任务失败 (尝试 %d/6): %v", attempt, err)
			time.Sleep(3 * time.Second)
			continue
		}
		body2, _ := io.ReadAll(resp2.Body)
		_ = resp2.Body.Close()
		msg2 := strings.TrimSpace(string(body2))
		logf("续刷响应 (尝试 %d/6, status=%d): %s", attempt, resp2.StatusCode, msg2)
		if resp2.StatusCode < 300 {
			_ = os.WriteFile(stampPath, []byte(time.Now().Format(time.RFC3339)), 0o644)
			return 0
		}
		if strings.Contains(msg2, "TASK_QUEUE_ALREADY_RUNNING") {
			if stopResp, sErr := client.Post(fmt.Sprintf("%s/api/maa/instances/%s/tasks/stop", baseURL, instanceID), "application/json", bytes.NewReader([]byte("{}"))); sErr == nil {
				_, _ = io.ReadAll(stopResp.Body)
				_ = stopResp.Body.Close()
				logf("检测到旧队列仍在运行，已补发 tasks/stop 等待退出后重试")
			}
		}
		time.Sleep(3 * time.Second)
	}
	return 1
}

func main() {
	args := os.Args[1:]
	if len(args) >= 2 && args[0] == "--pretask" {
		name := args[1]
		optJSON := ""
		if len(args) >= 3 {
			optJSON = args[len(args)-1]
		}
		if name == "LaunchGamePC" {
			os.Exit(runPretaskLaunchPC(optJSON))
		}
	}
	if len(args) >= 1 && args[0] == "--restart-coop" {
		os.Exit(runRestartPC("coop"))
	}
	if len(args) >= 1 && args[0] == "--restart-outlier" {
		os.Exit(runRestartPC("outlier"))
	}
	if len(args) >= 1 && args[0] == "--restart-astral" {
		os.Exit(runRestartPC("astral"))
	}
	if len(args) >= 2 && args[0] == "--agent" {
		os.Exit(runAgentServer(args[len(args)-1]))
	}
	if len(args) == 1 && !strings.HasPrefix(args[0], "-") {
		os.Exit(runAgentServer(args[0]))
	}
	fmt.Fprintln(os.Stderr, "Usage: met-service --pretask LaunchGamePC [optionsJSON] | --restart-coop | --restart-outlier | --restart-astral | --agent <identifier>")
	os.Exit(2)
}
