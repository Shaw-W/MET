---
name: met-release
description: >-
  Use this skill when the user asks to release a new version of MET, create a version tag,
  verify GitHub Actions Windows x86_64 MXU packaging, or publish a GitHub Release.
---

# MET 发布（Release）标准流程

MET 仅打包 Windows `x86_64`（MaaFramework + MXU + OCR），通过 GitHub Actions 自动发布至 GitHub Releases，发布完成后触发独立工作流将产物与更新日志同步至 MirrorChyan。

## 1. 发布前检查

1. 确认所有待发布改动已保存，且运行静态校验通过：
   ```bash
   uv run --python 3.12 python tools/validate.py
   ```
2. 检查 `assets/interface.json`：
   - `"interface_version": 2`
   - `"github": "https://github.com/Shaw-W/MET"`
   - `mirrorchyan_rid` 与分发工作流的 RID 一致，`mirrorchyan_multiplatform` 为 `true`；不含 `custom_title` 字段。
   - 发布仓库已配置 Actions Secret `MirrorChyanUploadToken`，不得读取或输出令牌明文。
3. 按需更新 `docs/ROADMAP.md` 中的进度勾选状态。

## 2. 版本号规则

> **MXU 自动更新约束**（`src/services/updateService.ts`）：MXU 会将 `< 1.0.0`（含 `v0.x.y` 和 `v1.0.0-beta.x`）以及 `-alpha` / `-dev` / `-ci` 均判定为调试版本并禁用自动更新。因此所有可自动更新的发版均须满足 **`>= 1.0.0`**。

- **正式版（Stable）**：标准三段语义化版本（`>= v1.0.0`，如 `v1.0.0`、`v1.0.1`、`v1.1.0`）。CI 自动设为 Latest Release 并推送到 Stable 通道（全量用户可更新）。
- **公测版（Beta / Pre-release）**：带 `-beta.N` 或 `-rc.N` 且严格 `>= 1.0.0`（如 `v1.0.1-beta.1`、`v1.1.0-beta.1`）。CI 自动标为 Pre-release 并推送到 Beta 公测通道（仅开启公测通道的用户可更新）。
- **发版节奏**：新功能先发公测版（`v1.x.y-beta.1`）实机验证，稳定后再发对应正式版（`v1.x.y`）。

## 3. 合并到 `main` 并打标签推送

> 注意：`main` 分支已开启保护，禁止直接推送。请先将发布准备改动通过分支提交 PR 并合并至 `main`，再基于最新 `main` 打标签推送：

```bash
git checkout main
git pull origin main
git tag <tag>
git push origin <tag>
```

## 4. 验收发布结果

1. 检查 GitHub Actions 中 `CI Validation` 与 `Build & Release (Windows x86_64)` 均变为绿色（`success`）。
2. 打开 `https://github.com/Shaw-W/MET/releases/tag/<tag>`，确认：
   - 产物 `MET-win-x86_64-<tag>.zip` 已自动上传；
   - Pre-release 标记与自动生成的 Release Notes 正确；
   - 解压后目录包含 `mxu.exe`、`maafw/`、`interface.json`（版本号已注入）与 `resource/`。
