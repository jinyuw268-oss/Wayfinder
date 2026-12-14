# Wayfinder（寻路）

Wayfinder 是用于 x86-64 OpenWrt 的代理管理面板。Go 服务内嵌 Vue 界面，管理订阅、节点组、链式代理、终端策略、DNS 和透明代理。配套内核由 sing-box v1.14.1 加上本仓库的补丁构建，版本为 `1.14.1-wayfinder.5`。项目与上游没有隶属或背书关系。

## 从源码构建

在 Linux x86-64 或 WSL2 的 Linux 文件系统中操作。准备 Bash、Git、GNU coreutils、tar、gzip、patch、Node.js 24.15+、npm 和 Go 1.27.3。Go 需要能取得 1.26.8 工具链。首次构建需要联网下载依赖，建议给临时目录留出至少 4 GB。克隆仓库或下载并解压 GitHub 提供的源码 ZIP，然后在项目根目录运行以下命令。

```sh
bash build.sh
```

构建脚本会校验依赖与接口，编译前端、面板和内核，并验证 Linux amd64 安装包。产物位于 `out/package/`，包括安装包、内核对应源码包、安装脚本和校验文件。

## 安装

适用于 OpenWrt 24.10 及以上 x86-64 设备。需要 TUN 和 nftables 支持。先备份现有配置。把同一版本的安装包、对应的 .sha256 和 install.sh 复制到路由器的同一空目录，核对校验值后执行以下命令。

```sh
sha256sum -c wayfinder-0.1.0-linux-amd64.tar.gz.sha256
sh install.sh install --package wayfinder-0.1.0-linux-amd64.tar.gz
```

通过 LuCI 服务菜单进入寻路，或在可信局域网访问路由器的 2026 端口。请保护管理密码，勿将面板暴露到公网。需要自行配置订阅、节点和终端接入方式。

**故障行为**　此版本在部分内核启动失败或反复崩溃时会回退直连。需要强制断网的环境应先建立独立的出口限制并验证失效场景。

## 许可

GPL-3.0-or-later，详见 [LICENSE](LICENSE)。第三方组件按各自许可分发。安装包内含许可清单。重建内核时可使用对应版本的内核源码包，详见 [内核说明](kernel/README.md)。
