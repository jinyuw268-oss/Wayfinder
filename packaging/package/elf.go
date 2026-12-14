package main

import (
	"debug/buildinfo"
	"debug/elf"
	"errors"
	"flag"
	"fmt"
	"strings"
)

// shippedSettings 发货的二进制必须带的 Go 构建设置(go version -m 里的 build 行)。
var shippedSettings = [][2]string{
	{"CGO_ENABLED", "0"},
	{"GOOS", "linux"},
	{"GOARCH", "amd64"},
	{"GOAMD64", "v1"},
	{"-trimpath", "true"},
}

// runElf 核对每个给出的文件:是 linux/amd64 的静态可执行文件(64 位小端 x86-64、ET_EXEC、没有 PT_INTERP 与
// PT_DYNAMIC,即不依赖动态链接器与共享库),内嵌的 Go 构建设置与发货要求一致(见 shippedSettings),
// 没有非缺省的 GOEXPERIMENT 与 GOFIPS140;给了 -go 时还核对工具链版本。
// 构建环境里残留的这类设置会让同一份源码构建出不同的二进制,在这里拦下。
func runElf(fs *flag.FlagSet, args []string) error {
	goVersion := fs.String("go", "", "期望的 Go 工具链版本（可选）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("给出要核对的文件")
	}
	var problems []string
	for _, p := range fs.Args() {
		problems = append(problems, checkBinary(p, *goVersion)...)
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "；"))
	}
	return nil
}

func checkBinary(p, goVersion string) []string {
	var problems []string
	f, err := elf.Open(p)
	if err != nil {
		return []string{fmt.Sprintf("%s：不是 ELF 文件（%v）", p, err)}
	}
	if f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB || f.Machine != elf.EM_X86_64 {
		problems = append(problems, p+"：不是 64 位小端 x86-64")
	}
	if f.Type != elf.ET_EXEC {
		problems = append(problems, fmt.Sprintf("%s：类型是 %v，不是 ET_EXEC", p, f.Type))
	}
	for _, prog := range f.Progs {
		if prog.Type == elf.PT_INTERP || prog.Type == elf.PT_DYNAMIC {
			problems = append(problems, p+"：含 PT_INTERP / PT_DYNAMIC，不是静态链接")
			break
		}
	}
	f.Close()

	bi, err := buildinfo.ReadFile(p)
	if err != nil {
		return append(problems, fmt.Sprintf("%s：读不出 Go 构建信息（%v）", p, err))
	}
	if goVersion != "" && bi.GoVersion != goVersion {
		problems = append(problems, fmt.Sprintf("%s：由 %s 构建，应为 %s", p, bi.GoVersion, goVersion))
	}
	set := map[string]string{}
	for _, s := range bi.Settings {
		set[s.Key] = s.Value
	}
	for _, kv := range shippedSettings {
		if got := set[kv[0]]; got != kv[1] {
			problems = append(problems, fmt.Sprintf("%s：构建设置 %s=%q，应为 %q", p, kv[0], got, kv[1]))
		}
	}
	if v := set["GOEXPERIMENT"]; v != "" {
		problems = append(problems, fmt.Sprintf("%s：带非缺省的 GOEXPERIMENT=%s", p, v))
	}
	if v := set["GOFIPS140"]; v != "" && v != "off" {
		problems = append(problems, fmt.Sprintf("%s：带非缺省的 GOFIPS140=%s", p, v))
	}
	return problems
}
