package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// runTar 把 <dir>/<top> 打成 tar.gz,结果只取决于文件名与内容:每个目录里按名字排序、属主 0:0(不写用户名)、
// mtime 固定、gzip 头不写文件名与时间;目录 0755,文件 0644,匹配 -exec 模式或以 #! 开头(-shebang)的文件 0755。
// 权限不取自文件系统,在不保留权限位的检出(如 Windows 盘)上打包结果也相同。
func runTar(flags *flag.FlagSet, args []string) error {
	dir := flags.String("dir", "", "顶层目录所在的目录")
	top := flags.String("top", "", "顶层目录名（包里唯一的顶层目录）")
	mtime := flags.Int64("mtime", -1, "全部条目的修改时间（Unix 秒）")
	out := flags.String("out", "", "输出的 .tar.gz")
	execPats := flags.String("exec", "", "逗号分隔、相对顶层目录的 path.Match 模式，匹配的文件设为 0755")
	shebang := flags.Bool("shebang", false, "以 #! 开头的文件设为 0755")
	ustar := flags.Bool("ustar", false, "只用 USTAR 格式写条目（不用 PAX / GNU 扩展，便于 busybox tar 解开）；写不下的条目即报错")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := required("dir", *dir, "top", *top, "out", *out); err != nil {
		return err
	}
	if *mtime < 0 {
		return errors.New("缺少参数 -mtime")
	}
	if strings.ContainsAny(*top, "/\\") || *top == "." || *top == ".." {
		return fmt.Errorf("顶层目录名 %q 不合法", *top)
	}
	var pats []string
	for _, p := range strings.Split(*execPats, ",") {
		if p = strings.TrimSpace(p); p != "" {
			if _, err := path.Match(p, ""); err != nil {
				return fmt.Errorf("模式 %q:%w", p, err)
			}
			pats = append(pats, p)
		}
	}

	f, err := os.Create(*out)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 1<<20)
	gz, err := gzip.NewWriterLevel(bw, gzip.BestCompression)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	when := time.Unix(*mtime, 0)
	root := filepath.Join(*dir, *top)
	n := 0
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		name := *top
		if rel != "." {
			name += "/" + rel
		}
		hdr := &tar.Header{Name: name, ModTime: when}
		if *ustar {
			hdr.Format = tar.FormatUSTAR
		}
		switch {
		case d.IsDir():
			hdr.Typeflag, hdr.Name, hdr.Mode = tar.TypeDir, name+"/", 0o755
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			exec, err := isExec(p, rel, pats, *shebang)
			if err != nil {
				return err
			}
			hdr.Typeflag, hdr.Size, hdr.Mode = tar.TypeReg, info.Size(), 0o644
			if exec {
				hdr.Mode = 0o755
			}
		default:
			return fmt.Errorf("%s：只支持普通文件与目录", rel)
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		n++
		if hdr.Typeflag != tar.TypeReg {
			return nil
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		if _, err := io.Copy(tw, src); err != nil {
			return fmt.Errorf("%s:%w", rel, err)
		}
		return nil
	})
	err = errors.Join(walkErr, tw.Close(), gz.Close(), bw.Flush(), f.Close())
	if err != nil {
		os.Remove(*out)
		return err
	}
	fmt.Printf("%s:%d 个条目\n", filepath.Base(*out), n)
	return nil
}

func isExec(p, rel string, pats []string, shebang bool) (bool, error) {
	for _, pat := range pats {
		if ok, _ := path.Match(pat, rel); ok {
			return true, nil
		}
	}
	if !shebang {
		return false, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}
	defer f.Close()
	head := make([]byte, 2)
	k, _ := io.ReadFull(f, head)
	return k == 2 && string(head) == "#!", nil
}
