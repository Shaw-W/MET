# MET（Maa Eternal Tree）开发进度计划

> 本文档跟踪 MET 各阶段已交付能力与下一步开发优先级。当前已发布至 **`v1.3.0`**（已接入 GitHub Release + Mirror酱双通道自动更新）。

---

## 阶段总览

| 阶段 | 名称 | 状态 | 核心交付物 |
| --- | --- | --- | --- |
| Phase 0 | 规范确认与项目初始化 | 已完成 | `README.md`、`docs/SPEC.md`、`docs/ROADMAP.md`、需求决策确认 |
| Phase 1 | 脚手架与自动打包流水线 | 已完成 | PI V2 骨架、`tools/configure.py`、`tools/install.py`、`tools/validate.py`、Windows `x86_64` 自动打包与 Mirror酱同步工作流 |
| Phase 2 | 基础框架与 4.0 每日日常 | 已完成 | 启动游戏（官服+B服 / PC 前置拉起）、体力补给（每日物资+在线奖励）、月卡扫荡、行会日常、领取奖励（邮件/任务/探求者之书/器灵讨伐书/探求者手记） |
| Phase 3 | 4.0 核心战斗与防卡死体系 | 已完成 | 联机自动战斗、涤魂之仪挑战、紫微星垣讨伐战、特异点讨伐战、Go `AgentServer` 实时场次统计、统一动态 AP/BP 补给、PC 强杀重启续刷 |
| Phase 4 | 多服适配与交互优化 | 已完成 | B服增量覆盖层、PI V2 选项细化、4.0 通用选队与按主虚数体智能支援、结算页自动点「继续」 |
| Phase 5 | 正式版发布与自动更新 | 已完成 | 发布 `v1.0.0` ~ `v1.2.2`，完善 `docs/CONNECT.md` / `docs/TASKS.md` / `docs/FAQ.md`，接入 Mirror酱与 GitHub Release 自动更新 |
| **Phase 6** | **下一步重点计划（`v1.3.x`）** | **进行中** | **神狱桃源乡、神眠之地、联机多轮续刷、战斗结算掉落识别与统计、MaaFramework v6 / MXU v2.13 升级** |

---

## 🎯 下一步重点计划（Phase 6 / `v1.3.x`）

1. **神狱桃源乡（4.0 适配）**
   - [x] 接入主页菜单快捷入口、6 属性（朱雀/玄武/白虎/青龙/勾陈/腾蛇）与 7 档等级（60/80/100~200 级）扫荡流水线，支持材料不足向下回刷门票、共享 SAP 活力补剂自动补充与 `TaskRepeat` 自定义/无限再次扫荡
   - [ ] 真机长跑回归微调（含不同难度/票耗边界实测）
2. **神眠之地（4.0 适配）**
   - [x] 接入主页菜单快捷入口、6 属性（熔岩/礼赞/巨灵/迷雾/浊光/歧路）与 9 档等级：90/100/120/150/160 级扫荡（支持材料不足回刷 90 级与共享 SAP 补剂、`TaskRepeat` 再次扫荡）；200/245/260/275 级复用 4.0 通用选队（扩展至 1~6 队）、智能支援与 `MonitorChainBattle` 连战看护（含实时场次与掉落统计）
   - [ ] 真机长跑回归微调
3. **联机续刷、结算优化与上游引擎同步**
   - [x] 新增通用 `TaskRepeat` Custom Action，支持「联机自动战斗」多轮续刷（1~99 轮或 0 无限，满轮大厅直接开下一轮，精力不足自动停止）
   - [x] 结算页「继续」按钮改用 720p `TemplateMatch`（`coop/continue_btn.png`）+ 可配点击延迟（`ContinueClickTiming`）+ 按钮消失校验重试；`Battle_Outlier_RoomClickSortie` 改为直接点击 OCR 识别框中心
   - [x] 同步上游运行库：`MaaFramework v6.0.0`、`MXU v2.13.0`（Go Agent 保持 `maa-framework-go v4.0.0` 以兼容正式版 `MaaFramework v6.0.0`）
4. **战斗结算掉落识别与掉落日报**（✅ 已完成基础版，待接入 MXU 原生页签 PR）
   - [x] 解包构建精简 48px 道具+回响图标图集（1,354 道具 + 275 回响 = 1,629 唯一模板，`assets/resource/base/drop/` 6.39 MB）
   - [x] 基于 Go `AgentServer`（`agent/drop_tracker.go`）在「战斗结算」界面逐行独立检测 80×80 掉落格（兼容 `y0=466/496` 及 `+ EXTRA +` 横幅行），采用 Alpha 遮罩 ZNCC + Lab 色彩融合 + 2D 偏移精搜匹配图标（自动规避左上角标与回响 `ECHO` 水印）并逐格 OCR 掉落数量，全量接入特异点讨伐战、联机自动战斗、涤魂之仪、紫微星垣与神眠之地
   - [x] 按通用 JSON 协议每日落盘至 `data/drops/YYYY-MM-DD.json`，提供本地零依赖 MAA 风格交互式掉落日报（`data/drops/report.html`，支持今日/昨日/近 7 天/全部切换、分关卡掉率、复制文本战报与导出 PNG 长图）及「查看掉落日报」任务入口
   - [ ] 后续向 `MaaXYZ/MXU` 提交通用日报协议 Feature Issue / PR，实现 MXU 侧边栏原生展示
5. **后续备选扩展**
   - [ ] 「出击 → 多人」其余副本按需适配（虚数体/幻象一键扫荡、英杰击退战、机偶试炼战、器灵镇魂战、灵宿蚀契试炼战）
   - [ ] ADB 安卓模拟器端全任务端到端回归校准
   - [ ] 紧那罗击退战（按需求暂缓实现）

---

## 已确认的核心决策

- **打包平台**：仅 Windows (`x86_64`)
- **服区与控制器**：官服 + B服；ADB + Win32
- **逻辑架构**：Pipeline JSON 为主 + 轻量静态编译 Go 单文件服务（`agent/met-service.exe`，零外部运行时依赖，不引入 Python，不实现已移除的自动炼金）
- **合规边界**：严格非侵入式图像识别 + 模拟输入；绝不自动消耗绚晶石或复活道具
- **分发与更新**：GitHub Releases + MirrorChyan 双通道自动更新（正式版与 Beta 公测版均 `>= v1.0.0`）
- **GitHub 仓库**：[Shaw-W/MET](https://github.com/Shaw-W/MET)

---

## 已完成里程碑归档（Phase 0 ~ Phase 5）

### Phase 0 ~ Phase 1：架构规范与自动化流水线
- [x] 输出架构规范（[docs/SPEC.md](SPEC.md)）、用户文档（[CONNECT.md](CONNECT.md)、[TASKS.md](TASKS.md)、[FAQ.md](FAQ.md)）与进度计划（[docs/ROADMAP.md](ROADMAP.md)）
- [x] 完成 PI V2 `assets/interface.json`、模块化 Pipeline、B服/Win32 增量覆盖层与静态校验脚本 `tools/validate.py`
- [x] 建立 GitHub Actions CI 校验、Windows `x86_64` MXU 自动打包发布与 MirrorChyan 自动同步工作流

### Phase 2：4.0 基础框架与每日日常
- [x] 通用基础节点（`common.json`）：主页判定、返回主页、弹窗关闭、掉线重连、卡死重启、跨夜检测
- [x] 启动游戏（`Startup_Launch` + `agent/met-service.exe --pretask LaunchGamePC`）：官服/B服 ADB 启动、Win32 PC 自动拉起、公告/礼包/签到弹窗清理
- [x] 体力补给（`Daily_StaminaSupply`）：每日物资（12点/18点）与在线奖励同页连续领取（亮金色 + 丝带校验）
- [x] 月卡扫荡（`Daily_MonthlyCardSweep`）：「月卡 → 特许关卡」一键扫荡与奖励截图自动留档
- [x] 行会日常（`Daily_GuildSignIn`）：签到/捐赠独立开关、每日捐赠上限 1~3 次、已完成自动跳过
- [x] 领取奖励（`Daily_ClaimRewards`）：一键领邮件 + 任务（日常/主线/成就）+ 探求者之书/器灵讨伐书 + 探求者手记

### Phase 3 ~ Phase 5：4.0 核心战斗、稳定性加固与正式发布（`v1.0.0` ~ `v1.2.2`）
- [x] **联机自动战斗**（`Battle_Coop_Auto_Start` + `--restart-coop`）：4.0 战斗设置同步、按「战斗结算」实时计数、结算页自动点「继续」、全员重伤等待队友后安全撤退、5 分钟无进度自动强杀重启续刷
- [x] **涤魂之仪挑战**（`Battle_SoulPurify_Start`）：三段独立子任务开关（单人 MANIAC → 单人 VERYHARD 系统连战 → 多人 EXTREME 开房）、6 属性多选、新手兼容、4.0 选队与按主虚数体智能匹配支援、分难度实时场次播报
- [x] **紫微星垣讨伐战**（`Battle_Ziwei_Start`）：6 星垣直达 + 未解锁自动跳过 + 智能分流（I/II/III/V/VI 无限自定义分批扫荡，VII/VIII 系统连战 1~300 场）
- [x] **特异点讨伐战**（`Battle_Outlier_Start` + `--restart-outlier`）：6 属性 Boss（暗·玉藻前兼容「神使」，其余 5 属性兼容「真源」）、滑块校准公开/非公开、进房「更换阵容」复用 4.0 选队与智能支援、自动勾选「返回房间自动出击」、两段式双 BP 药水补充（大瓶 `+6` / 小瓶 `+3` 偏好 + 上限 900 + 长按加速 + 日志）、结算秒点「继续」、实时场次统计、1 小时房间到期自动重建及建房/战斗卡死自动强杀重启续刷（保留配置与累计场次）
- [x] **统一动态补体（`RefillAPOnce`）**：所有 AP 补体入口自动兼容双瓶并排与单瓶居中，按 `+50 / +100 AP` 增量判定大小瓶并严格遵守药水策略
- [x] **Agent 干净退出**：父进程生命周期监听 + 退出 3 秒看门狗，消除停止任务后残留 `met-service.exe`
- [x] **正式发布**：完成 `v1.0.0` 首个正式版及 `v1.1.0` ~ `v1.2.2` 连续迭代，全面接入 Mirror酱高速下载与客户端自动更新
