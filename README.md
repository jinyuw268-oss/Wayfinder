# Wayfinder（寻路）

**简体中文** · [English](README.en.md)　|　[下载安装包](https://github.com/jinyuw268-oss/Wayfinder/releases) · [严格代理接入指南](docs/strict-proxy.md)

寻路是一个运行在 **x86-64 OpenWrt** 上的开源代理管理面板。可以在同一个页面查看各条线路正在用哪个节点、延迟有多高、承载了多少连接，也可以为指定设备固定出口。

![寻路概览示意。上方显示三条线路的节点、延迟和连接数，下方显示近 120 秒流量及网络检测结果。](docs/images/overview-zh.svg)

*面板功能示意，使用虚构的线路和数据。全新安装不含可用节点或私人订阅。*

## 你可以用寻路做什么

- **管理线路**　导入和刷新订阅，手动选择节点或使用自动测速、故障转移，按顺序组合多跳代理。
- **按设备分配出口**　设置终端策略和目标分流。需要故障断网的设备可以单独启用严格代理。
- **排查网络问题**　对照实时流量、连接、日志、DNS 和分流结果，检查一条请求走了哪条线路。

## 严格代理设备

**如果指定的第二跳离线，第一跳还能联网，该怎么办？** 选择固定两跳链并配置严格保护后，寻路会阻断受保护设备的业务流量，不会擅自改成单跳或直连。

![严格代理路径示意。正常时经入口 A、出口 B 到达目标。B 离线时，OpenWrt 阻断受保护设备的流量。](docs/images/strict-zh.svg)

> **先完成主路由配置。** 严格代理默认关闭，不会自动接管已有设备。普通模式在部分内核启动失败或反复崩溃时可能回退直连。旁路由无法拦截绕过它的请求。

1. 在主路由绑定设备的 IPv4 和 MAC，给独立网关预留地址，排除 DHCP 地址冲突。封锁该设备直接访问公网、备用网关、主路由 DNS 和 IPv6 旁路。
2. 按[接入与验收说明](docs/strict-proxy.md)检查依赖并启用独立阻断，再到「设置 → 终端分流 → 严格代理设备」选择固定节点或固定链。
3. 先用备用设备验证断开末跳、停止内核、改网关和重启时的行为，再迁移日常设备。

## 选择版本

| 需要 | 获取方式 |
| --- | --- |
| 已发布的基础版 | 从 [Releases](https://github.com/jinyuw268-oss/Wayfinder/releases) 下载同一版本的安装包、校验文件和安装脚本 |
| 严格代理设备 | 从 `main` 构建。`v0.1.0` 发布包早于该功能，不能仅凭文件名判断是否包含它 |
| Android 远程管理 | `main` 提供手机端源码。全新安装的主插件内置接入组件，授权前只在家庭网络验证管理员。尚未发布正式签名的 APK。请先阅读[兼容性说明](docs/remote-compatibility.md) |

**升级前先备份。** 当前主分支使用设置结构版本 3，旧版不能直接读取。请单独保留旧版本可用的配置和独立保护设置，降级或卸载前先确认设备保护不会中断。

## 从源码构建

使用 Linux x86-64，或在 WSL2 的 Linux 文件系统内构建。准备 Bash、Git、GNU coreutils、tar、gzip、patch、Python 3.11+、Node.js 24.15+、npm 和 Go 1.27.3。Go 需要能取得 1.26.8 工具链。首次构建需要联网下载依赖，建议给临时目录留出至少 4 GB 空间。

克隆仓库或解压 GitHub 源码 ZIP，在项目根目录运行以下命令。

```sh
bash build.sh
```

请以普通用户运行。脚本检查依赖和接口，编译前端、Go 服务及内核，并验证安装包。默认输出在 `out/package/`，包含 x86-64 主包、安装脚本、内核对应源码、手机管理组件的独立维护包和校验文件。自定义版本号可用 `WAYFINDER_VERSION`。默认文件名沿用 `0.1.0`，核对版本时请同时检查来源和摘要。

### 可选的 Android 客户端

请从完整仓库构建。准备 JDK 17、Gradle 8.13、Android SDK Platform 36.1、Build-Tools 36.1.0、NDK 23.1.7779620、Python 3.9 或更高版本以及 Go 1.27.3。`ANDROID_HOME` 指向本机 SDK，NDK 在其他位置时用 `ANDROID_NDK_HOME` 指向该版本。进入仓库根目录后运行以下命令。

```sh
cd android-remote
gradle --no-daemon :app:assembleRelease
```

输出 `app/build/outputs/apk/release/app-release-unsigned.apk`。安装前必须签名。密钥由构建者单独保管，后续升级需保持签名连续性。仅构建主插件不需要 Android 工具链。

## 安装

目标设备为 OpenWrt 24.10 及以上的 x86-64 路由器，需要 TUN 和 nftables 支持。把同一构建的安装包、对应的 `.sha256` 和 `install.sh` 复制到路由器上的同一空目录。以下以默认文件名为例，文件名不同时请替换。校验失败时停止安装。

```sh
sha256sum -c wayfinder-0.1.0-linux-amd64.tar.gz.sha256 &&
  sh install.sh install --package wayfinder-0.1.0-linux-amd64.tar.gz
```

在 LuCI 的「服务」菜单打开寻路，或在可信局域网访问路由器的 `2026` 端口。首次使用请设置管理密码，自行添加订阅或节点，配置终端接入。不要把管理端口直接暴露到公网。

## 接入与手机管理

- [接入终端与排查问题](docs/guide.md)介绍手动设置、DHCP、DNS 与恢复原网关。升级和回退见[安装说明](packaging/README.md)。
- [严格代理](docs/strict-proxy.md)介绍设备保护与 Windows 检查脚本。[统一检测和主备维护](docs/strict-live-observers.md)列出运行条件，启用原子租约所需的系统模块须与目标内核匹配。
- 全新安装后，在家打开寻路面板，点「绑定管理手机」。用签名 App 扫码验证旁路由管理员，首次使用时授权 Cloudflare 并选空闲域名。确认绑定后，再用移动数据检查能否访问。手机管理权限和代理分流独立设置。参见[手机管理与恢复](docs/remote-management.md)及[旧版维护说明](packaging/openwrt-remote-product/OWNER.md)。

## 内核与许可

Go 服务内嵌 Vue 界面。配套内核以 sing-box v1.14.1 和本仓库补丁构建，版本为 `1.14.1-wayfinder.11`。寻路与上游项目没有隶属或背书关系。使用对应内核源码包重建时，参见[内核说明](kernel/README.md)。

寻路采用 [GPL-3.0-or-later](LICENSE)。第三方组件按各自许可分发，安装包附许可清单。
