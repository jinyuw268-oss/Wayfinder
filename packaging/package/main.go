// Command package 是打包脚本用的辅助工具(只用标准库):写包描述与文件清单、确定性 tar.gz、
// 核对内核构建输入、裁剪内核源码包里的 Go 模块缓存、核对源码包里的修改声明、内核信息与许可说明。由 packaging/build.sh 与
// packaging/kernel/build.sh 调用,不随安装包分发。
//
// 用法:go run ./packaging/package <子命令> [参数];各子命令的参数用 -h 查看。
package main

import (
	"flag"
	"fmt"
	"os"
)

type subcommand struct {
	name    string
	summary string
	run     func(fs *flag.FlagSet, args []string) error
}

var subcommands = []subcommand{
	{"meta", "写包描述 manifest.json 与文件清单 SHA256SUMS", runMeta},
	{"check", "重新读出 manifest.json，核对字段、规范格式与包内容", runCheck},
	{"tar", "把一个目录确定性地打成 tar.gz", runTar},
	{"elf", "核对文件是按发货要求构建的 linux/amd64 静态可执行文件", runElf},
	{"modinfo", "读模块版本的 .info 文件，打印版本时间与上游提交", runModinfo},
	{"prune-modcache", "Go 模块缓存只保留构建用到的包", runPruneModcache},
	{"kernel-inputs", "核对仓库里的内核构建输入（kernel/versions.conf、补丁与新增文件）", runKernelInputs},
	{"kernel-notices", "写内核链接的 Go 模块许可说明", runKernelNotices},
	{"kernel-modified", "核对解开的内核源码包里的修改声明", runKernelModified},
	{"kernel-info", "写内核输出目录的 kernel-info.json", runKernelInfo},
	{"kernel-check", "核对内核输出目录的完整性及与当前输入的一致性", runKernelCheck},
}

func main() {
	if len(os.Args) >= 2 {
		for _, c := range subcommands {
			if c.name != os.Args[1] {
				continue
			}
			fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
			if err := c.run(fs, os.Args[2:]); err != nil {
				fmt.Fprintf(os.Stderr, "package %s: %v\n", c.name, err)
				os.Exit(1)
			}
			return
		}
	}
	fmt.Fprintln(os.Stderr, "用法：go run ./packaging/package <子命令> [参数]")
	for _, c := range subcommands {
		fmt.Fprintf(os.Stderr, "  %-15s %s\n", c.name, c.summary)
	}
	os.Exit(2)
}
