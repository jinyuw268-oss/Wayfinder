# 内核

面板驱动的内核 `wayfinder-kernel` 由上游 [sing-box](https://github.com/SagerNet/sing-box) v1.14.1 加本仓库的补丁构建：
上游源码原样取用，其上叠加本目录里本仓库自写的补丁与新增文件，构建成 linux/amd64 纯 Go 静态二进制，按 GPL-3.0-or-later
发布。它与 sing-box 上游项目没有隶属或背书关系。面板经内核管理接口（Clash API）驱动它，并生成它加载的 `config.json`。

## 来源

**直接使用的上游**（按各自许可原样使用，不重写，也不收录进本仓库；构建时从 Go 模块缓存取得，逐字核对 h1 校验值）：

| 模块 | 版本 | 许可 | 校验值来源 |
| --- | --- | --- | --- |
| github.com/sagernet/sing-box | v1.14.1 | GPL-3.0-or-later，附加条款：衍生作品不得使用其名称或暗示关联 | 面板 `go.sum` |
| github.com/sagernet/sing-tun | v0.9.3 | GPL-3.0-or-later | 上游 `go.sum` |
| github.com/sagernet/sing | v0.9.4 | GPL-3.0-or-later | 面板 `go.sum` / 上游 `go.sum` |
| github.com/sagernet/nftables | v0.3.0-mod.4 | Apache-2.0 | 上游 `go.sum` |

其余依赖按上游 `go.mod` / `go.sum` 原样使用。下列行为直接用上游原生实现，除下表列出的增强与修复外本仓库不改：tun 与
auto_redirect 透明代理本体（sing-tun 的 nftables 规则、首包预匹配、策略路由）、DNS 与 FakeIP、urltest / selector 组、
Clash API 的其余接口、规则集。

## 构建

在项目根目录执行 bash build.sh 即可生成安装包和内核对应源码。仅编译内核可使用 bash kernel/build.sh --skip-tests。发布包附带的 KERNEL-SOURCE.md 说明如何离线重建。

## 许可与标注

sing-box 以 GPL-3.0-or-later 发布，另附加条款：衍生作品不得使用其名称或暗示与其关联。sing-tun 与 sing 为
GPL-3.0-or-later，nftables 为 Apache-2.0。发布内核二进制时：

- 一并提供对应的完整源码：上游模块与版本（及 h1 校验值）、本目录的补丁与新增文件、构建脚本与参数（`BUILD-INFO.txt`）；
- 保留上游的许可声明；
- 修改声明（GPL-3.0 第 5 条 a 款；nftables 按 Apache-2.0 第 4 条 b 款）：构建脚本打完补丁后，在每个被补丁改过的上游文件
  开头加一行「本文件经 Wayfinder 修改（<年月>）：<补丁名>」，并在每个模块根目录写 `WAYFINDER-MODIFICATIONS.md`，列出各补丁
  的说明、改动的文件与新增的文件。年月取 `versions.conf` 的 `KERNEL_MODIFIED`，也写进 `BUILD-INFO.txt` 的 `modified=`；
  对应源码包从打完补丁的源码树做，就带着这些声明；
- 本项目、内核二进制与安装包都不以 sing-box 命名，也不暗示与上游存在关联，只在说明里注明「基于 sing-box」；内核运行时
  对外自称 `wayfinder-kernel`（补丁 `0230-kernel-name`）。上游的版权与许可声明、Go 模块与包路径照上游。
