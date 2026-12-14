package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/sync/semaphore"

	"wayfinder/internal/model"
)

// 访问密码的 argon2id 参数。调整后,旧参数的哈希在下一次登录成功时按新参数重算并保存。
const (
	argonMemory  = 19456 // KiB
	argonTime    = 2
	argonThreads = 1
	argonSaltLen = 16
	argonKeyLen  = 32

	passwordMinRunes = 8
	passwordMaxRunes = 128
)

// 读取已存哈希时接受的参数范围;超出范围的视为无法识别(防止被改坏的数据文件耗尽路由器内存)。
const (
	maxArgonMemory  = 64 * 1024
	maxArgonTime    = 16
	maxArgonThreads = 16
)

// hashSlots 同时进行的哈希计算最多 2 个(每个约占 19 MiB 内存),等待随请求 ctx 取消。
var hashSlots = semaphore.NewWeighted(2)

var b64 = base64.RawStdEncoding.Strict()

// argonHash 一个 argon2id 哈希及其参数。
type argonHash struct {
	memory  uint32
	time    uint32
	threads uint8
	salt    []byte
	sum     []byte
}

// current 报告参数是否与当前要求一致。
func (h argonHash) current() bool {
	return h.memory == argonMemory && h.time == argonTime && h.threads == argonThreads &&
		len(h.salt) == argonSaltLen && len(h.sum) == argonKeyLen
}

// String 输出带参数的 PHC 字符串:$argon2id$v=19$m=…,t=…,p=…$盐$哈希。
func (h argonHash) String() string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.memory, h.time, h.threads, b64.EncodeToString(h.salt), b64.EncodeToString(h.sum))
}

// checkPasswordRules 密码规则:8–128 个字符(按 rune 计),不能全是空白,不要求字符种类。
func checkPasswordRules(p string) error {
	if !utf8.ValidString(p) {
		return model.NewError(model.CodeBadRequest, "密码须为有效的 UTF-8 文本")
	}
	if n := utf8.RuneCountInString(p); n < passwordMinRunes || n > passwordMaxRunes {
		return model.Errorf(model.CodeBadRequest, "密码长度须为 %d–%d 个字符", passwordMinRunes, passwordMaxRunes)
	}
	if strings.TrimSpace(p) == "" {
		return model.NewError(model.CodeBadRequest, "密码不能全是空白")
	}
	return nil
}

// acquireHashSlot 取一个哈希计算名额;ctx 取消时放弃等待。
func acquireHashSlot(ctx context.Context) (release func(), err error) {
	if err := hashSlots.Acquire(ctx, 1); err != nil {
		return nil, model.NewError(model.CodeUnavailable, "服务繁忙，请稍后再试")
	}
	return func() { hashSlots.Release(1) }, nil
}

// hashPassword 按当前参数计算密码哈希(占用一个计算名额)。
func hashPassword(ctx context.Context, password string) (string, error) {
	release, err := acquireHashSlot(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	return deriveHash(password, argonMemory, argonTime, argonThreads).String(), nil
}

// deriveHash 用随机盐按给定参数计算哈希。调用方负责计算名额。
func deriveHash(password string, memory, time uint32, threads uint8) argonHash {
	salt := make([]byte, argonSaltLen)
	_, _ = rand.Read(salt) // crypto/rand.Read 不会失败(Go 1.24 起)
	return argonHash{
		memory: memory, time: time, threads: threads, salt: salt,
		sum: argon2.IDKey([]byte(password), salt, time, memory, threads, argonKeyLen),
	}
}

// matchPassword 用已存哈希的参数重算并以常量时间比较。stale 为 true 表示参数已过时,应按当前参数重算。
// 已存哈希无法识别时返回 unavailable(不是密码错,不计入节流)。调用方负责计算名额。
func matchPassword(password, encoded string) (ok, stale bool, err error) {
	h, err := decodeHash(encoded)
	if err != nil {
		return false, false, model.NewError(model.CodeUnavailable,
			"访问密码数据无法识别，请在命令行执行 wayfinder reset-password 重置")
	}
	sum := argon2.IDKey([]byte(password), h.salt, h.time, h.memory, h.threads, uint32(len(h.sum)))
	ok = subtle.ConstantTimeCompare(sum, h.sum) == 1
	return ok, ok && !h.current(), nil
}

// decodeHash 读取 PHC 字符串;只接受 argon2id、版本 19 与合理范围内的参数。
func decodeHash(s string) (argonHash, error) {
	var h argonHash
	bad := fmt.Errorf("auth: unrecognised password hash")
	parts := strings.Split(s, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return h, bad
	}
	seen := map[string]bool{}
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, found := strings.Cut(kv, "=")
		n, err := strconv.Atoi(v)
		if !found || err != nil || n <= 0 || seen[k] || v != strconv.Itoa(n) {
			return h, bad
		}
		seen[k] = true
		switch k {
		case "m":
			if n < 8 || n > maxArgonMemory {
				return h, bad
			}
			h.memory = uint32(n)
		case "t":
			if n > maxArgonTime {
				return h, bad
			}
			h.time = uint32(n)
		case "p":
			if n > maxArgonThreads {
				return h, bad
			}
			h.threads = uint8(n)
		default:
			return h, bad
		}
	}
	if len(seen) != 3 {
		return h, bad
	}
	var err error
	if h.salt, err = b64.DecodeString(parts[4]); err != nil || len(h.salt) < 8 || len(h.salt) > 64 {
		return h, bad
	}
	if h.sum, err = b64.DecodeString(parts[5]); err != nil || len(h.sum) < 16 || len(h.sum) > 64 {
		return h, bad
	}
	return h, nil
}
