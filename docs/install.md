# 安装与使用（安装 / 使用 / 升级 / 卸载清理）

面向第一次使用 conch 的用户：按本文一步一步做，把 `conch` 放进 PATH，之后在终端里直接敲 `conch` 就能用；文末也说明了怎么升级、怎么卸载干净。

> 支持平台：macOS（arm64 / amd64）、Windows（amd64）。项目只发布这两个平台的安装包；TUI 需要在交互式终端中运行（macOS 用 Terminal / iTerm2，Windows 推荐 Windows Terminal）。

## 一、选择安装方式

| 方式 | 适合谁 | 说明 |
| --- | --- | --- |
| 下载 Release 安装包 | 日常使用（推荐） | 下载即用，不需要装 Go 工具链 |
| 从源码构建 | 开发者 / 想从源码装 | 需要 Go 1.27+，`CGO_ENABLED=0` |

下文以当前版本 `v0.1.5` 为例；以后新版本把命令里的 `v0.1.5` 换成最新版本号即可。所有 Release 和安装包在：
<https://github.com/pengsy94/conch/releases>

每个版本附带 4 个附件：

- `conch_vX.Y.Z_darwin_amd64.tar.gz`（Intel Mac）
- `conch_vX.Y.Z_darwin_arm64.tar.gz`（Apple Silicon Mac）
- `conch_vX.Y.Z_windows_amd64.zip`（Windows）
- `SHA256SUMS`（三个安装包的 SHA-256 校验值）

---

## 二、macOS 安装

### 1. 确认 CPU 架构

```bash
uname -m
```

- 输出 `x86_64` → 选 `darwin_amd64`
- 输出 `arm64` → 选 `darwin_arm64`

下文用 `ARCH` 变量承接：

```bash
VER=v0.1.5
ARCH=amd64        # Apple Silicon 机器改成 arm64
```

### 2. 下载安装包并用 SHA256SUMS 校验

```bash
BASE="https://github.com/pengsy94/conch/releases/download/${VER}"
curl -fL -o "conch_${VER}_darwin_${ARCH}.tar.gz" "${BASE}/conch_${VER}_darwin_${ARCH}.tar.gz"
curl -fL -o SHA256SUMS "${BASE}/SHA256SUMS"

grep "darwin_${ARCH}" SHA256SUMS | shasum -a 256 -c -
```

校验通过会输出 `conch_v0.1.5_darwin_xxx.tar.gz: OK`；不是 `OK` 就重新下载，不要安装。

### 3. 解压并放进 PATH

解压后目录里包含 `conch`、`LICENSE`、`README.md`。推荐装到 `~/.local/bin`——不需要 `sudo`，而且之后 `conch update` 可以直接替换自身：

```bash
tar -xzf "conch_${VER}_darwin_${ARCH}.tar.gz"
mkdir -p "$HOME/.local/bin"
install -m 0755 "conch_${VER}_darwin_${ARCH}/conch" "$HOME/.local/bin/conch"
```

确认 `~/.local/bin` 已在 PATH 中：

```bash
echo "$PATH" | tr ':' '\n' | grep -qx "$HOME/.local/bin" && echo "已在 PATH" || echo "需要加入 PATH"
```

如果提示“需要加入 PATH”，把它写进 `~/.zshrc`（macOS 默认 shell 是 zsh；bash 用户写进 `~/.bash_profile`），然后重新加载：

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
```

也可以装到系统目录 `/usr/local/bin`（大多数 macOS 默认就在 PATH 里）：

```bash
sudo install -m 0755 "conch_${VER}_darwin_${ARCH}/conch" /usr/local/bin/conch
```

注意：`/usr/local/bin` 普通用户不可写，后续 `conch update` 自动替换二进制会因无写权限失败，需要 `sudo conch update` 或手动覆盖。除非有统一管理需要，建议用 `~/.local/bin`。

> macOS 提示“无法验证开发者”或“已损坏，无法打开”时，通常是浏览器下载附带的隔离属性导致，清除即可：
>
> ```bash
> xattr -d com.apple.quarantine "$HOME/.local/bin/conch"
> ```
>
> 用上面 `curl` 下载的一般不会带隔离属性。

### 4. 验证安装

```bash
which conch        # 应输出 ~/.local/bin/conch 或 /usr/local/bin/conch
conch version      # 应输出 conch v0.1.5 (构建时间)
conch help         # 应输出用法与按键说明
```

---

## 三、Windows 安装

### 1. 下载并用 SHA256SUMS 校验

在 PowerShell 中执行（当前为用户目录，可在任意目录执行）：

```powershell
$VER = "v0.1.5"
$BASE = "https://github.com/pengsy94/conch/releases/download/$VER"
Invoke-WebRequest -Uri "$BASE/conch_${VER}_windows_amd64.zip" -OutFile "conch_${VER}_windows_amd64.zip"
Invoke-WebRequest -Uri "$BASE/SHA256SUMS" -OutFile "SHA256SUMS"

(Get-FileHash "conch_${VER}_windows_amd64.zip" -Algorithm SHA256).Hash.ToLower()
Select-String -Path SHA256SUMS -Pattern "windows_amd64"
```

两行输出的哈希值必须一致；不一致就重新下载。

### 2. 解压并放进 PATH

```powershell
Expand-Archive -Path "conch_${VER}_windows_amd64.zip" -DestinationPath .

$dir = "$env:LOCALAPPDATA\Programs\conch"
New-Item -ItemType Directory -Force $dir | Out-Null
Copy-Item ".\conch_${VER}_windows_amd64\conch.exe" "$dir\conch.exe" -Force

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($userPath -notlike "*$dir*") {
    $newPath = if ($userPath) { "$userPath;$dir" } else { $dir }
    [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
}
```

关闭并重新打开 Windows Terminal（或新的 PowerShell 窗口）让 PATH 生效，然后验证：

```powershell
where.exe conch    # 应输出 ...\AppData\Local\Programs\conch\conch.exe
conch version      # 应输出 conch v0.1.5 (构建时间)
```

> 安装目录保持普通用户可写，`conch update` 才能原地替换 `conch.exe`。Windows 上替换时会把旧文件改名为 `conch.exe.old`，新版本下次启动时自动清理。

---

## 四、从源码构建安装

需要 Go 1.27+，全部纯 Go 依赖（不需要 C 工具链）：

```bash
git clone https://github.com/pengsy94/conch.git
cd conch
make build                 # 生成 ./conch，注入 git 版本号与构建时间
./conch version
install -m 0755 ./conch "$HOME/.local/bin/conch"   # 按需加入 PATH，步骤同 macOS 安装第 3 步
```

Windows 源码构建（PowerShell）：

```powershell
git clone https://github.com/pengsy94/conch.git
cd conch
$env:CGO_ENABLED = "0"
go build -o conch.exe ./cmd/conch
```

随后按“Windows 安装”第 2 步把 `conch.exe` 复制到 PATH 目录即可。

说明：直接 `go build` 得到的是 `dev` 版本，会跳过启动时的**自动**更新检查；`make build` 会注入形如 `v0.1.5` 的版本号，自动更新检查才会生效。但手动执行的 `conch update` 不受版本号限制，源码构建的 `conch` 同样可以直接在线升级（见「六、升级」）。

---

## 五、首次使用

### 1. 启动 TUI 列表

直接在终端里运行：

```bash
conch
```

首次启动会打开 TUI 服务器列表（当前空库会提示“暂无服务器，按 a 新增”）。常用按键：

| 按键 | 作用 |
| --- | --- |
| `↑↓` / `j k`、`PgUp` / `PgDn`、`Home` / `End` | 移动光标 / 翻页 |
| `Enter` | 组行折叠/展开；服务器行登录 |
| `Space`、`←`、`→` | 折叠/展开分组 |
| `/` | 实时搜索（`Enter` 确认，`Esc` 清空） |
| `a` / `e` / `d` | 新增服务器 / 编辑（组行上重命名分组）/ 删除（需确认） |
| `J` / `K` | 调整分组或组内服务器顺序 |
| `f` | 打开双栏文件管理器（SFTP） |
| `q` | 退出 |

> TUI 必须在交互式终端里运行；管道、重定向、CI 等非 TTY 环境下会提示“conch 的 TUI 需要在交互式终端中运行”。

### 2. 添加服务器 / 导入 ssh config

- 手动添加：在列表页按 `a`，按表单填写名称、分组、主机、端口、用户名、密码（或私钥路径）、备注。
- 从 `~/.ssh/config` 批量导入（按 Host 别名前缀自动分组）：

```bash
conch import-ssh-config            # 默认读取 ~/.ssh/config
conch import-ssh-config /path/to/ssh_config
```

### 3. 登录与安全

- 选中服务器按 `Enter` 直接进入远程 shell，支持 `vim` / `htop` / `tmux` 等全屏程序、中文输入与窗口缩放。
- 首次连接未知主机时会展示主机密钥指纹并询问是否信任（`y/N`）；确认后写入本地 known_hosts。之后主机密钥变更会拒绝连接并提示新旧指纹，需连续两次确认才会更新本地记录并重连（服务器重装、迁移等合法换钥后使用）。
- 保存密码时使用 AES-256-GCM 加密写入本地数据库；主密钥保存在系统 keyring（macOS Keychain / Windows 凭据管理器），首次使用时系统可能弹出授权提示。

### 4. 其它命令

```bash
conch                            # 打开 TUI 服务器列表
conch import-ssh-config [path]   # 从 ssh config 导入服务器
conch update [-y]                # 检查并在线升级到最新 Release
conch version                    # 显示版本与构建时间
conch help                       # 显示帮助
```

### 5. 数据存放位置

| 平台 | 数据目录 | 内容 |
| --- | --- | --- |
| macOS | `~/Library/Application Support/conch/` | `conch.db`（服务器记录、known_hosts、设置）；异常崩溃时生成 `conch.log` |
| Windows | `%AppData%\conch\`（即 `C:\Users\<用户名>\AppData\Roaming\conch\`） | 同上 |

密码不以明文入库，主密钥不在数据目录里，而在系统 keyring 中。

---

## 六、升级

### 自动检查

- 启动 `conch`（进入 TUI 前）时，如果距上次检查超过 24 小时，会静默请求 GitHub Release；请求超时约 2 秒，失败不打扰。
- 仅在当前版本是语义化版本（`vX.Y.Z`，不带 `-dirty`）时生效；`dev` / 提交号构建会跳过。
- 发现新版本会提示：`发现新版本 vX（当前 vY），是否在线升级？[y/N]`
  - 输入 `y`：下载、SHA-256 校验、替换可执行文件，完成后提示手动重启；
  - 其它：跳过该版本，同版本不再提示，新版本发布会再次提示。
- 彻底关闭自动检查：`CONCH_NO_UPDATE_CHECK=1 conch`。

### 手动升级

```bash
conch update        # 交互式确认
conch update -y     # 非交互直接升级
```

交互式执行时，发现新版本会用 `←/→` 或 `↑/↓` 在 `y` / `n` 之间切换（默认选中 `y`），按 `Enter` 确认，按 `Esc` 或 `Ctrl+C` 取消；不需要手动输入字母。

升级流程：下载当前平台安装包与 `SHA256SUMS` → 强制校验 SHA-256 → 校验通过才替换当前可执行文件；任何一步失败都不会动旧版本。升级需要：

- 当前二进制所在目录可写。装在 `~/.local/bin`（macOS）或 `%LOCALAPPDATA%\Programs\conch`（Windows）一般没问题；若装在 `/usr/local/bin`，请用 `sudo conch update` 或重新手动下载覆盖；
- 能访问 `api.github.com` 与 `github.com`；尊重 `HTTPS_PROXY` / `HTTP_PROXY` 环境变量。

升级完成后重新运行 `conch version` 确认新版本号。Windows 的旧文件 `conch.exe.old` 会在下次启动时自动清理。

源码构建的用户有两条升级路径：

1. **直接在线升级**：只要 `conch` 在 PATH 中且所在目录可写，运行 `conch update` 即可。`dev` 或非语义化版本号会被视为需要升级，下载官方 Release 二进制、校验 SHA-256 后替换当前可执行文件（替换后即为官方发布版，之后的自动更新检查也会生效）。只有启动时的自动检查会跳过 `dev` / `-dirty` 构建，手动 `conch update` 不受此限制。
2. **重新编译**：想继续使用自己从源码构建的版本时：

```bash
cd conch
git pull
make build
install -m 0755 ./conch "$HOME/.local/bin/conch"
```

---

## 七、卸载与清理

> 以下命令会实际删除文件、数据库和系统凭据，执行前请确认不再需要这些数据。按需逐条执行即可，不要求一次全做。

### 1. 删除可执行文件

macOS：

```bash
rm -f "$HOME/.local/bin/conch"
# 如果当初装到了系统目录：
# sudo rm -f /usr/local/bin/conch
```

Windows（PowerShell）：

```powershell
Remove-Item -Force "$env:LOCALAPPDATA\Programs\conch\conch.exe"
Remove-Item -Force "$env:LOCALAPPDATA\Programs\conch\conch.exe.old" -ErrorAction SilentlyContinue
Remove-Item -Force "$env:LOCALAPPDATA\Programs\conch\README.md" -ErrorAction SilentlyContinue
Remove-Item -Force "$env:LOCALAPPDATA\Programs\conch\LICENSE" -ErrorAction SilentlyContinue
Remove-Item -Force "$env:LOCALAPPDATA\Programs\conch" -ErrorAction SilentlyContinue   # 目录已空时才会删掉
```

### 2. 清理 PATH 配置

macOS：编辑 `~/.zshrc`（或 `~/.bash_profile`），删除当初为 conch 加入的那一行 `export PATH="$HOME/.local/bin:$PATH"`（如果该行还给其它工具提供 PATH，可保留），然后：

```bash
source ~/.zshrc
```

Windows（PowerShell）从用户 PATH 中移除安装目录：

```powershell
$dir = "$env:LOCALAPPDATA\Programs\conch"
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
$newPath = (($userPath -split ';') | Where-Object { $_ -and $_ -ne $dir }) -join ';'
[Environment]::SetEnvironmentVariable("Path", $newPath, "User")
```

重新打开终端后生效。

### 3. 删除本地数据（服务器记录、known_hosts、设置、日志）

删除后无法恢复，服务器记录和已保存的主机指纹都会丢失。

macOS：

```bash
rm -rf "$HOME/Library/Application Support/conch"
```

Windows（PowerShell）：

```powershell
Remove-Item -Recurse -Force "$env:AppData\conch"
```

### 4. 删除系统 keyring 中的主密钥

主密钥以 service `conch`、账号 `master-key` 保存在系统凭据存储中。只删数据库不删主密钥会留下一条无用密钥；只删主密钥不删数据库，则库中已加密的密码将无法解密（报密文损坏/被篡改）。彻底清理时两样一起删。

macOS：

```bash
security delete-generic-password -s conch -a master-key
```

Windows（凭据管理器 → Windows 凭据 → 通用凭据 → 找到目标名 `conch:master-key` 删除），或用命令行：

```powershell
cmdkey /delete:conch:master-key
```

### 5. 清理更新残留与临时文件

- 在线更新在系统临时目录创建的 `conch-update-*` 文件会随升级流程自动删除；若进程异常中断留下残留，可手动清理：
  - macOS：`rm -f "${TMPDIR:-/tmp}"/conch-update-*`
  - Windows：`Remove-Item "$env:TEMP\conch-update-*" -ErrorAction SilentlyContinue`
- Windows 旧版本文件 `conch.exe.old` 已在上文第 1 步中一并处理。

### 6. 验证卸载

新开一个终端窗口：

```bash
which conch     # macOS：应无输出（或提示 not found）
conch version   # 应提示 command not found
```

Windows 用 `where.exe conch` 应提示找不到文件。

---

## 八、常见问题

| 现象 | 原因与处理 |
| --- | --- |
| `zsh: command not found: conch` | PATH 未生效：确认 `~/.local/bin` 在 `PATH` 中，执行 `source ~/.zshrc` 或重开终端；`which conch` 检查实际路径 |
| `conch 的 TUI 需要在交互式终端中运行` | 在管道、脚本、CI、非 TTY 环境中启动了 `conch`；请在 Terminal / iTerm2 / Windows Terminal 里直接运行 |
| `conch update` 提示无权限或写入失败 | 安装目录当前用户不可写（常见于 `/usr/local/bin`）；改装到 `~/.local/bin`，或用 `sudo conch update` / 手动下载覆盖 |
| macOS 提示无法验证开发者 / 已损坏 | 浏览器下载带了隔离属性：`xattr -d com.apple.quarantine ~/.local/bin/conch` |
| 换机器/重置系统后已保存密码解不开 | 主密钥在系统 keyring 里，不随数据库文件迁移；需要重新输入密码保存，或重新生成主密钥后逐条重填密码 |
| Windows 提示 `conch.exe` 被占用 | 先退出正在运行的 conch（包括其它终端里的 TUI），再执行升级或删除 |
