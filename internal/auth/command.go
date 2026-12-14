package auth

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

const (
	maxPasswordLine = 4096 // 标准输入一行的上限(字节)
	resetUsage      = "用法：wayfinder reset-password [--data DIR] [-]"
	resetPrompt     = "请输入新密码（输入内容会显示在屏幕上），回车结束"
	// settingsFile 设置存储在数据目录里的数据文件名(见 internal/settings 的文件存储)。
	settingsFile = "settings.json"
)

// runResetPassword 子命令 reset-password [--data DIR] [-]。不带位置参数时清除访问密码;位置参数 - 表示
// 从标准输入第一行读新密码并直接设置。用单独的 - 而不用旗标:main 先按自己的参数表处理全部参数,
// 不认识子命令自己的旗标,遇到单独的 - 则停下并把它原样交给子命令。
// 面板运行中也可以执行:设置存储会发现数据文件被改写并通知运行中的鉴权模块,模块据此刷新缓存,不用先停面板。
func runResetPassword(ctx context.Context, env *ports.Env, args []string) error {
	password, err := resetArgs(args, os.Stdin, os.Stderr)
	if err != nil {
		return err
	}
	if err := requireSettingsFile(env.Paths.DataDir); err != nil {
		return err
	}
	store, err := settings.Open(env.Paths.DataDir)
	if err != nil {
		return err
	}
	msg, err := resetPassword(ctx, store, env.Paths.DataDir, password, time.Now())
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, msg)
	return err
}

// resetArgs 读取位置参数:没有参数时返回 nil(清除密码);恰好一个 - 时从 stdin 读第一行作为新密码
// (去掉行尾换行;stdin 是终端时先往 prompt 写一行提示);其他一律是用法错误。
// 错误信息不复述参数,免得把误当参数输入的密码打到屏幕上。
func resetArgs(args []string, stdin io.Reader, prompt io.Writer) (*string, error) {
	switch {
	case len(args) == 0:
		return nil, nil
	case len(args) != 1 || args[0] != "-":
		return nil, errors.New("参数不对（" + resetUsage + "）")
	}
	if isTerminal(stdin) {
		_, _ = fmt.Fprintln(prompt, resetPrompt)
	}
	line, err := bufio.NewReaderSize(io.LimitReader(stdin, maxPasswordLine+1), maxPasswordLine+1).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("读取标准输入失败：%w", err)
	}
	if len(line) > maxPasswordLine {
		return nil, errors.New("标准输入第一行过长")
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if line == "" {
		return nil, errors.New("标准输入没有读到新密码")
	}
	return &line, nil
}

// requireSettingsFile 数据目录里须已有面板的设置文件。--data 写错或数据盘没挂上时报错退出,
// 不在错误的位置新建一份出厂设置、却报告访问密码已更新。
func requireSettingsFile(dataDir string) error {
	if dataDir == "" {
		return errors.New("数据目录为空，请用 --data 指向面板的数据目录")
	}
	_, err := os.Stat(filepath.Join(dataDir, settingsFile))
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("数据目录 %s 里没有面板的设置文件 %s，请用 --data 指向面板的数据目录", dataDir, settingsFile)
	default:
		return fmt.Errorf("读取数据目录 %s 失败：%w", dataDir, err)
	}
}

// isTerminal 报告 r 是否是终端(字符设备);管道与普通文件不是。
func isTerminal(r io.Reader) bool {
	f, ok := r.(interface{ Stat() (fs.FileInfo, error) })
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&fs.ModeCharDevice != 0
}

// resetPassword 清除访问密码(password 为 nil)或直接设为新密码;两种情况都轮换会话密钥、删除作废表,
// 原有的会话全部失效。返回给人看的提示。
func resetPassword(ctx context.Context, store settings.Store, dataDir string, password *string, now time.Time) (string, error) {
	next := settings.Auth{SessionKey: newSessionKey()}
	if password != nil {
		if err := checkPasswordRules(*password); err != nil {
			return "", err
		}
		hash, err := hashPassword(ctx, *password)
		if err != nil {
			return "", err
		}
		setAt := now.UTC()
		next.PasswordHash, next.PasswordSetAt = hash, &setAt
	}
	if _, err := store.Update(ctx, func(doc *settings.Document) error {
		doc.Auth = next
		return nil
	}); err != nil {
		return "", err
	}
	if err := os.Remove(filepath.Join(dataDir, revokedFileName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("访问密码已更新，但删除作废表失败：%w", err)
	}
	if password == nil {
		return "访问密码已清除，请尽快打开面板重新设置", nil
	}
	return "访问密码已重新设置，原有的登录会话已全部失效", nil
}
