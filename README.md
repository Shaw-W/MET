<!-- markdownlint-disable MD033 MD041 -->

<div align="center">

<img alt="MET Logo" src="./assets/logo.png" width="180" height="180" />

# MET (Maa Eternal Tree)

<p>
  <img alt="Platform" src="https://img.shields.io/badge/platform-Windows%20x86__64-0078D6?logo=windows&logoColor=white" />
  <img alt="Engine" src="https://img.shields.io/badge/MaaFramework-%3E%3D%20v5.12.1-2ea44f" />
  <img alt="UI" src="https://img.shields.io/badge/GUI-MXU%20(PI%20V2)-blueviolet" />
  <img alt="Pipeline" src="https://img.shields.io/badge/Pipeline-JSON-454545" />
  <a href="./agent"><img alt="Go" src="https://img.shields.io/badge/Go-007d9c?logo=go&logoColor=white" /></a>
</p>
<p>
  <a href="https://github.com/Shaw-W/MET/actions/workflows/ci.yml"><img alt="CI Validation" src="https://github.com/Shaw-W/MET/actions/workflows/ci.yml/badge.svg" /></a>
  <a href="https://github.com/Shaw-W/MET/actions/workflows/release.yml"><img alt="Build & Release" src="https://github.com/Shaw-W/MET/actions/workflows/release.yml/badge.svg" /></a>
  <a href="./LICENSE"><img alt="License" src="https://img.shields.io/badge/license-AGPL--3.0-blue" /></a>
  <a href="https://github.com/Shaw-W/MET/stargazers"><img alt="Stars" src="https://img.shields.io/github/stars/Shaw-W/MET?style=social" /></a>
</p>

面向《悠久之树》的新一代轻量化自动化小助手

基于 **[MaaFramework](https://github.com/MaaXYZ/MaaFramework)** Pipeline JSON + 轻量 **Go** 服务与 **[MXU](https://github.com/MaaXYZ/MXU)** 前端构建，零外部运行时依赖，解压即用，解放双手！

[连接教程](docs/CONNECT.md) · [任务说明](docs/TASKS.md) · [常见问题](docs/FAQ.md) · [开发进度](docs/ROADMAP.md) · [GitHub Releases](https://github.com/Shaw-W/MET/releases) · [Mirror酱 高速下载](https://mirrorchyan.com/zh/projects?rid=MET)

</div>

---

## 快速开始

本仓库仅保留**配置、Pipeline 源码、Go 辅助服务源码与模板素材**，运行时二进制（`MET.exe`、`agent/met-service.exe`、`maafw/` 与 OCR 模型）均由 GitHub Actions 自动编译拉取并打包。

- **普通用户**：前往 [GitHub Releases](https://github.com/Shaw-W/MET/releases) 或 [Mirror酱 高速下载](https://mirrorchyan.com/zh/projects?rid=MET) 获取最新 `MET-win-x86_64-*.zip`，解压后直接双击 `MET.exe` 即可运行，无需安装 Python 或其他运行环境。客户端已接入 **Mirror酱 / GitHub 双通道自动更新**（正式版与公测版）。首次使用请参考 **[连接配置教程](docs/CONNECT.md)**、**[功能与任务说明](docs/TASKS.md)** 与 **[常见问题](docs/FAQ.md)**。
- **支持环境**：Windows (`x86_64`)，支持 **官服 + B服**，支持 **ADB（安卓模拟器，推荐 `1280×720`）** 与 **Win32（PC 桌面端）**。

---

## ✨ 功能一览

- 🚀 **启动游戏**：PC 端自动检测并拉起 `eternaltree.exe`（已在运行则秒过），支持 ADB 官服 / B服自动启动，定时轮询并自动清理登录与礼包弹窗，稳稳进主界面！
- 🔋 **体力补给**：前置进入「活动 → 福利放送」同页连续领取每日物资（12点/18点）与每日奖励（累积在线时长 / 累积多人作战），支持独立开关，无奖自动提前结束。
- 💎 **月卡扫荡**：自动进入主页「月卡 → 特许关卡」一键扫荡全部剩余特许关卡，无剩余次数自动跳过，扫荡产物截图自动留档至 `debug/rewards/`。
- 🏰 **行会日常**：自动从菜单抽屉进入行会完成每日签到与物资捐赠，支持分别开关、每日捐赠上限（1～3 次）及已完成自动跳过。
- ⚔️ **联机自动战斗**：一键进入「联机 → 自动战斗」，支持自动同步 6 项战斗开关与精力药水勾选、**多轮大厅续刷（1~99 轮或无限续刷）**、结算页「继续」模板识别重试（可配延迟/关闭）、实时统计连战场次，内置防卡死守护（画面静止超时自动强杀重启 PC 客户端并重连续刷，全员重伤等待队友后安全撤退，绝不消耗复活道具）。
- 🔥 **涤魂之仪挑战**：三段独立子任务开关（**单人 MANIAC 每日 1 次 → 单人 VERYHARD 系统连战清体力 → 多人 EXTREME 开房**），支持 6 属性多选、新手兼容、4.0 选队（1~6 队）与按主虚数体智能匹配老王/方阵支援、大小活力补剂自动补体（带原 AP → 现 AP 消耗日志，绝不使用绚晶石）与分难度实时场次播报。
- 🌟 **紫微星垣讨伐战**：支持火·贪狼 / 水·文曲 / 土·巨门 / 风·禄存 / 光·武曲 / 暗·廉贞 6 星垣直达，未解锁关卡自动跳过，智能分流：
  - **I / II / III / V / VI（扫荡）**：支持「清空当前体力」或「无上限自定义总次数」（超过游戏单次 60 次上限自动分批循环操作），支持联动活力补剂自动补体与扫荡进度播报；
  - **VII / VIII（系统连战）**：支持 `1 ~ 300` 自定义连战次数、战败再战、复用 4.0 选队/智能支援与全流程连战看护统计。
- 🛡️ **特异点讨伐战（多人建房连刷）**：自动进入「出击 → 多人 → 特异点讨伐战」支持 6 属性 Boss（暗·玉藻前为神使，其余 5 属性为真源），按滑块位置精准设置公开/非公开，进房自动「更换阵容」复用 4.0 选队与智能支援，自动勾选「返回房间自动出击」，支持 BP 自动补充（出发前或不足时补至 3~900 上限，长按加速 + 原 BP → 现 BP 日志）、实时场次统计及 **1 小时房间到期自动重建续刷**。
- 🍑 **神狱桃源乡**：主页菜单直达，支持 6 属性（朱雀/玄武/白虎/青龙/勾陈/腾蛇）与 7 档等级（60/80/100~200 级）扫荡，材料不足自动向下回刷门票并自动补充 SAP 活力补剂，支持自定义/无限再次扫荡。
- 🌙 **神眠之地**：主页菜单直达，支持 6 属性（熔岩/礼赞/巨灵/迷雾/浊光/歧路）与 9 档等级——90/100/120/150/160 级走扫荡（材料不足自动回刷 90 级并补 SAP，支持自定义/无限再次扫荡）；200/245/260/275 级复用 4.0 通用选队（1~6 队）、智能支援与系统连战看护统计。
- 🌌 **星垣异闻（限时活动）**：自动进入「出击 → 限时 → 星垣异闻」，支持 **战前 / 每轮之间 / 最终战后** 遍历「任务 / 成就 / 积分」三页签自动领取亮金色可领奖励；像素大厅方向键寻路（ADB / Win32 通用）直达单人「讨伐」（猎血之恶狼 / 幽暗之冥灯 / 暗紫之机械）与「高难度」（HELL / HELL+）；支持 **最高 3000 场自动按每轮 300 场分批连战**、4.0 选队与智能支援、AP 自动补给、实时场次统计、**断线即时重登及卡死强杀重启续刷**（自动保留配置与剩余场次）。
- 🎁 **领取奖励**：收尾统一清红点——一键领取邮箱附件、任务（日常含活跃宝箱 / 主线 / 成就三分类）、探求者之书 & 器灵讨伐书（先领任务经验再领等级奖励）以及探求者手记，全部支持逐项开关 ✅
- 🛡️ **稳定守护与停服保护**：PC 端强杀重启内置命名互斥锁、25 秒冷却与 **15 分钟 3 次连续重启熔断**，配合停服维护弹窗自动识别与重登防死循环保护，无人值守过夜/遇维护均安全收尾。
- 🔄 **自动更新与多端适配**：内置 **Mirror酱 + GitHub Release** 自动更新（支持正式版/公测版切换），同步支持 **MaaFramework v6** 与 **MXU v2.13+**；支持 **Win32 PC 端**（原生兼容 1080p / 2K 16:9 缩放）与 **ADB 安卓模拟器**，支持 **官服 + B服**，内置「核心日常（推荐）」一键预设。
- 🚧 **后续计划**：多人其余副本按需适配、ADB 模拟器端回归校准等，详见 [开发进度计划](docs/ROADMAP.md)。

---

## 本地开发与校验

```bash
# 1. 静态校验 PI V2 配置与 Pipeline 节点引用
uv run --python 3.12 python tools/validate.py

# 2. 本地拉取 OCR 模型及 Windows 版 MaaFramework / MXU
uv run --python 3.12 python tools/configure.py --download-runtime

# 3. 组装本地可运行目录（输出至 install/）
uv run --python 3.12 python tools/install.py v0.0.0-dev
```

---

## 参与开发与生态工具链

### 核心关联项目

- 自动化引擎：[MaaFramework](https://github.com/MaaXYZ/MaaFramework)
- 图形界面前端：[MXU (MaaFramework Next UI)](https://github.com/MaaXYZ/MXU)
- 公共 OCR 模型与资源：[MaaCommonAssets](https://github.com/MaaXYZ/MaaCommonAssets)
- 实时设备/窗口 MCP 调试：[MaaMCP](https://github.com/MaaXYZ/MaaMCP)

### 推荐开发工具链

- [MaaPipelineEditor](https://github.com/kqcoxn/MaaPipelineEditor)：可视化构建、审阅、编辑与调试 MaaFramework Pipeline
- [Everything-Maa](https://github.com/KhazixW2/Everything-Maa)：面向 MaaFramework 的技能、MCP 集成与 AI 辅助开发工具集
- [maa-tools](https://www.npmjs.com/package/@nekosu/maa-tools)：`pnpm check` / `pnpm format` 背后的格式化与 Schema 校验工具

### 贡献指引

- 所有架构约束与红线详见 [docs/SPEC.md](docs/SPEC.md) 与 [AGENTS.md](AGENTS.md)。
- Pipeline 节点按模块存放于 `assets/resource/base/pipeline/`，B服差异仅增量放置于 `assets/resource/bilibili/`。
- 提交 PR 前请确保 `tools/validate.py` 校验通过，并同步更新 [docs/ROADMAP.md](docs/ROADMAP.md)。

---

## 鸣谢

- 核心引擎与生态：[MaaFramework](https://github.com/MaaXYZ/MaaFramework)、[MXU](https://github.com/MaaXYZ/MXU)、[MaaCommonAssets](https://github.com/MaaXYZ/MaaCommonAssets)
- OCR 识别模型：[PaddleOCR](https://github.com/PaddlePaddle/PaddleOCR)
- 功能流程参考：[MAATree](https://github.com/caicai00001/MAATree)

感谢每一位参与测试、反馈与贡献代码的朋友！

---

## 声明

- 本项目基于 [GNU AGPL-3.0](LICENSE) 协议免费开源，仅供学习与技术交流使用。
- 本软件与游戏官方无关，仅通过图像识别与模拟输入与游戏用户界面交互，不读取或修改任何游戏内存、文件与网络协议；请自行评估使用风险。
- 严禁将本项目用于商业代练或闭源收费分发；任何基于本项目的二次开发或网络/云端部署均须严格遵守 AGPL-3.0 协议并开源对应源码，由此产生的任何问题及后果均与本项目及开发者无关。
- 本项目不拥有原游戏美术资源版权，相关素材版权归原游戏厂商所有。

---

<div align="center">

如果 MET 对你有帮助，欢迎点一颗右上角的 **Star** 支持一下！

</div>
