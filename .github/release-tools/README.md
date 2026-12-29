# 二开发版

在 `zhiylee/sub2api` 的 `release/X.Y.Z` 分支操作。需要 Git、Python 3.9+、可推送分支和标签且已登录的 GitHub CLI、
Go 和与 CI 同版的 golangci-lint。脚本优先使用 `~/.cache/golangci-lint-tools/` 下的对应版本，也可从 PATH 查找。
首次迁移需有本地官方 `vX.Y.Z` 标签，VERSION 保持官方版本。后续修订从 origin 同基线的最大数字修订号递增。

1. 把未发布的修复合并到对应特性提交，确认工作区干净。将面向用户的主要变化和迁移注意事项写入仓库外的 Markdown 文件，例如 `/tmp/changes.md`。脚本会补上标题、官方基线、安装包和镜像信息。
2. 在仓库根目录运行预览，核对版本、待发布提交和说明。仅加上 `--publish` 才会提交和推送。

   ```sh
   python3 .github/release-tools/ship.py --notes /tmp/changes.md
   python3 .github/release-tools/ship.py --notes /tmp/changes.md --publish
   ```

3. 脚本更新 VERSION、DOWNSTREAM.md 和发布说明，按 CI 版本在本地跑 Go lint，创建发版提交并推送分支。CI 和 Security Scan 通过后，脚本复核远端分支指向，推送保留 Markdown 正文的注解标签。
4. 查看脚本打印的 Release 链接。发布后会核对 Latest、两个 Linux 安装包与构建产物、SHA-256、GHCR 双架构版本及提交、镜像 latest 摘要。核验失败时产物可能已经公开，先检查失败步骤和已上传内容，避免重复发版。

## 中断和失败

- 本地 lint 报错时脚本恢复原 VERSION。修复并合入对应特性提交，再用原命令发版。
- 分支检查失败时不会推送标签。修复后将改动整理进尚未发布的对应提交，保持 `chore(release): prepare vX.Y.Z-zy.N` 在 HEAD。若整理改变了已推送的历史，核对远端没有其他人的新提交后按项目约定同步分支。脚本不会自动强推或覆盖标签。
- 已有发版提交时运行 `python3 .github/release-tools/ship.py --resume --publish`。已推送的标签只查询对应的 Release 运行。遇到 runner 或网络故障，先在 Actions 重试失败任务再恢复等待。

## 构建和发布

`release/*` 分支推送后，单测与服务端构建、集成测试、前端和其他检查并行运行。仅当 VERSION 是与分支匹配的 `X.Y.Z-zy.N` 时，CI 才上传前端文件并用它构建 Linux amd64 和 arm64 安装包。Go 测试按套件缓存编译结果，每次仍执行全部测试。Apple 部署脚本及相关输入有改动或无法比较基准时才使用 macOS。

正式 zy 标签跳过重复的 CI 与 Security Scan。Release 要求 `release/X.Y.Z` 上相同 SHA 的两项 push 检查成功，推送标签时还会检查分支指向。安装包保留一天。过期或缺失时从该 SHA 重建，清单、版本或校验和不符则终止。手动重发 zy 标签同样要求可查到成功的分支检查。`dry_run=true` 可以在没有通过分支检查时独立构建验证。

以下演练在分支检查成功后复用候选包。将分支改为当前集成分支，确认 Release 中两个构建任务已跳过、发布任务成功，并下载 `release-dry-run-report` 查看校验和。演练不会推送镜像或发布版本。

```sh
gh workflow run release.yml -R zhiylee/sub2api --ref release/0.2.29 \
  -f tag="$(git rev-parse HEAD)" -f dry_run=true -f simple_release=false
```

# Release matrix

The release workflow builds the frontend once, then runs each configured Go target on its own Linux runner. `CGO_ENABLED=0` permits cross-compilation. The target matrix is read from `.goreleaser.yaml`, including its exclusions; simple releases select Linux amd64 only.

Each build uses GoReleaser OSS in snapshot mode with the selected release version and one target. Archive naming, bundled files, Go flags and release templates remain in the existing GoReleaser configurations. Every archive is accompanied by its source commit, target, version and SHA256. The publishing job verifies the complete matrix before building images or publishing. It uses GoReleaser's `extra_files` support to publish existing archives and checksums, with builds disabled. No Pro license is needed.

Go caches are isolated by target and keyed by the Go module files. Branch builds share compiled packages across commits. Matrix jobs upload uniquely named artifacts. The publishing job extracts only the regular Linux binary from each verified archive and restores its executable permission before constructing Docker contexts. QEMU remains limited to runtime-image instructions. DockerHub images are omitted when its credentials are absent; GHCR is always retained. Simple mode still publishes only the amd64 GHCR image and the simple release description.

A tag push is rejected in `prepare`, before anything is built or published, unless `backend/cmd/server/VERSION` at the tagged commit already equals the tag version: commit the VERSION bump first, then tag that commit. Source builds of the tag (`go build`, GitHub source archives, Docker builds without `.git`) embed that file. To re-release an older tag created before this rule, run the workflow manually with `allow_version_mismatch=true`; it then emits a warning and builds with the tag version.

All build jobs use the commit resolved by `prepare`, including a manual release's selected tag. Helper scripts come from the workflow revision and are passed as a run-local artifact, so older application tags do not need to contain the new scripts. The workflow serializes release runs to prevent simultaneous updates to moving image tags.

## Validate without publication

From a branch containing this workflow:

```bash
gh workflow run release.yml --ref <branch> \
  -f tag=<branch> -f dry_run=true -f simple_release=false
```

A dry run reuses eligible downstream archives or builds them from source, builds the runtime images, verifies artifact provenance and produces the final checksum file. It exports images locally as OCI archives instead of pushing them. It skips registry logins, GitHub Release publication, DockerHub description updates, and Telegram notifications. Test the simple path separately with `simple_release=true`.

Dry-run artifacts are available in the Actions run, including `release-dry-run-report`. Compare job start/end times, GoReleaser's build duration and cache restore results. Do not present an initial cold-cache run as a warmed-cache benchmark; publishing network time is not measured by dry runs.

Helper checks:

```bash
python -m pip install -r .github/release-tools/requirements-release.txt
python -m unittest discover -s .github/release-tools -p 'test_*.py'
bash deploy/tests/verify-downstream-test.sh
bash -n .github/release-tools/release-images.sh
```
