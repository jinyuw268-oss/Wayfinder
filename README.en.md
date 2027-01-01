# Wayfinder (寻路)

[简体中文](README.md) · **English**　|　[Downloads](https://github.com/jinyuw268-oss/Wayfinder/releases) · [Strict proxy setup guide (Chinese)](docs/strict-proxy.md)

Wayfinder is an open-source proxy management panel for **x86-64 OpenWrt**. See which node each route uses, compare latency and active connections, and assign a fixed exit to an individual device.

![An illustrated dashboard with three outbounds, latency, active connections, a two-minute traffic chart and connectivity checks.](docs/images/overview-en.svg)

*Translated illustration with sample data. The current interface is in Chinese. A fresh installation contains no personal subscriptions or working proxy credentials.*

## What you can do

- **Manage routes.** Import subscriptions, select nodes manually, use automatic latency testing or failover, and combine nodes into ordered proxy chains.
- **Choose an exit per device.** Set policies by device or destination. Opt individual devices into strict mode when losing a route should cut off their Internet access.
- **Diagnose connection problems.** Inspect live traffic, connections, logs, DNS settings and routing decisions to see where a request went.

## Strict mode for selected devices

**What happens if the second hop fails while the first still works?** With a fixed two-hop chain and strict protection configured, Wayfinder blocks traffic from the protected device. It does not silently switch to the first hop alone or to a direct connection.

![The working path runs from a protected device through OpenWrt, hop A and hop B. If B goes offline, OpenWrt blocks the device's traffic.](docs/images/strict-en.svg)

> **Configure the main router first.** Strict mode is off by default and does not take over existing devices. Ordinary mode may fall back to direct access after certain startup failures or repeated core crashes. A secondary router cannot block traffic that bypasses it.

1. Bind the test device’s IPv4 address and MAC on the main router. Reserve a separate gateway address outside the DHCP pool. Block direct WAN access, alternate gateways, DNS through the main router and IPv6 bypass for that device.
2. Check the [prerequisites and startup instructions (Chinese)](docs/strict-proxy.md). Enable the independent guard before assigning the test device. Under Settings → Device routing → Strict proxy devices (`设置 → 终端分流 → 严格代理设备`), select a fixed node or a fixed chain.
3. Use a spare device first. Disconnect the final hop, stop the core, change the gateway and reboot. Check the actual egress path in each case before moving everyday devices over.

## Choose a build

| Goal | Where to start |
| --- | --- |
| Install a published build | Download a matching package, checksum and installer from [Releases](https://github.com/jinyuw268-oss/Wayfinder/releases). |
| Try strict mode | Build `main`. The `v0.1.0` release predates strict mode. The default package name alone does not identify the feature set. |
| Manage Wayfinder from Android | New router installations from `main` include local enrollment. Internet access requires the administrator’s approval. No official signed APK has been released. See [compatibility notes (Chinese)](docs/remote-compatibility.md). |

**Back up before upgrading.** The current main branch uses settings schema version 3. Older versions cannot read it directly. Keep a backup compatible with your previous version and save the independent guard configuration separately. Check protection before downgrading or uninstalling.

## Build from source

Use x86-64 Linux or the Linux filesystem inside WSL2. Install Bash, Git, GNU coreutils, tar, gzip, patch, Python 3.11+, Node.js 24.15 or later, npm and Go 1.27.3. Go must also be able to obtain the 1.26.8 toolchain. The first build downloads dependencies. Allow at least 4 GB of free temporary space.

Clone the repository or extract the source ZIP from GitHub. Run this command in the project root.

```sh
bash build.sh
```

Run the script as a regular user. It checks dependencies and API definitions, builds the frontend, Go services and core, then verifies the package. The default `out/package/` directory contains the x86-64 main package, installer, corresponding core source, standalone maintenance archive for the included phone component and checksums. Set `WAYFINDER_VERSION` to override the default `0.1.0`. Check the source and digest as well as the filename.

### Optional Android client

Use the complete repository. Install JDK 17, Gradle 8.13, Android SDK Platform 36.1, Build-Tools 36.1.0, NDK 23.1.7779620, Python 3.9 or later and Go 1.27.3. Set `ANDROID_HOME` to the SDK directory and `ANDROID_NDK_HOME` if the NDK is stored separately. From the repository root, run the following commands.

```sh
cd android-remote
gradle --no-daemon :app:assembleRelease
```

The output is `app/build/outputs/apk/release/app-release-unsigned.apk`. Sign it before installation. Keep signing keys private and preserve signing continuity for updates. The router build works independently of the Android toolchain.

## Install

Use an x86-64 router running OpenWrt 24.10 or later with TUN and nftables support. Copy the package, its `.sha256` file and `install.sh` from the same build into one empty directory on the router. The example uses the default filenames. Adjust them if needed. Only proceed if verification succeeds.

```sh
sha256sum -c wayfinder-0.1.0-linux-amd64.tar.gz.sha256 &&
  sh install.sh install --package wayfinder-0.1.0-linux-amd64.tar.gz
```

Open Wayfinder from the LuCI **Services** menu or visit port `2026` on the router from a trusted LAN. Set an administrator password, add your own nodes or subscriptions and configure device access. Keep the management port off the public Internet.

## Setup and remote management

The following guides are in Chinese.

- [Device setup and troubleshooting](docs/guide.md) covers DHCP, DNS and restoring a previous gateway. See the [installation guide](packaging/README.md) for upgrades and rollback.
- [Strict proxy](docs/strict-proxy.md) covers device protection and the Windows checks. The [operations guide](docs/strict-live-observers.md) lists the requirements for monitoring and failover. Atomic leases require a module matching the target kernel.
- For a new installation, open the panel on your home network and scan its administrator QR code with a signed app. Verify the router using the OpenWrt password inside the app. The first administrator authorizes Cloudflare and picks a free zone with an unused hostname. Confirm the phone and check access over cellular data. Proxy routing remains separate. See the [phone management guide](docs/remote-management.md) and [existing extension maintenance instructions](packaging/openwrt-remote-product/OWNER.md).

## Core and license

The Go service embeds the Vue interface. The bundled core, `1.14.1-wayfinder.11`, combines sing-box v1.14.1 with patches from this repository. Wayfinder is independent of the upstream project and has no upstream endorsement. See the [core notes (Chinese)](kernel/README.md) for rebuilding with the corresponding source archive.

Wayfinder is licensed under [GPL-3.0-or-later](LICENSE). Third-party components retain their own licenses. The package includes license notices.
