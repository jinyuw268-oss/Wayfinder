package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"
)

// 会话令牌:无状态签名令牌,放在 Cookie wf_session 里。
//
//	明文 33 字节:版本(1)| 会话 id(16)| 登录时间(8,Unix 秒)| 过期时间(8,Unix 秒)
//	签名 32 字节:HMAC-SHA256(SessionKey, 用途标签 ‖ 明文)
//	令牌 = base64url(明文 ‖ 签名),无填充,固定 87 个字符
//
// 过期时间按空闲有效期(7 天)给出,续签只换过期时间、不换会话 id 与登录时间;
// 任何令牌都不能超过登录时间 + 绝对有效期(30 天)。
const (
	tokenVersion   = 1
	sessionIDLen   = 16
	sessionKeyLen  = 32
	payloadLen     = 1 + sessionIDLen + 8 + 8
	tokenLen       = payloadLen + sha256.Size
	maxTokenLen    = 128 // Cookie 值超过它直接拒绝,不做任何解码
	idleTTL        = 7 * 24 * time.Hour
	absoluteTTL    = 30 * 24 * time.Hour
	renewThreshold = 156 * time.Hour // 剩余不足 6.5 天时续签
)

var tokenLabel = []byte("wf_session\x00")

var tokenEncoding = base64.RawURLEncoding.Strict()

var (
	errTokenMalformed = errors.New("auth: malformed session token")
	errTokenSignature = errors.New("auth: bad session token signature")
	errTokenExpired   = errors.New("auth: session token expired")
)

// session 一次登录。
type session struct {
	id     [sessionIDLen]byte
	login  time.Time
	expiry time.Time
}

// newSession 签发一个新会话:新的随机会话 id,登录时间为 now(按秒取整)。
func newSession(now time.Time) session {
	var s session
	_, _ = rand.Read(s.id[:]) // crypto/rand.Read 不会失败(Go 1.24 起)
	s.login = time.Unix(now.Unix(), 0).UTC()
	s.expiry = s.login.Add(idleTTL)
	return s
}

// renewed 在剩余有效期不足 6.5 天时返回同一会话 id、同一登录时间、过期时间顺延的新会话;
// 顺延受绝对有效期封顶,无法再顺延时返回 false。
func (s session) renewed(now time.Time) (session, bool) {
	if s.expiry.Sub(now) >= renewThreshold {
		return s, false
	}
	exp := time.Unix(now.Unix(), 0).UTC().Add(idleTTL)
	if limit := s.login.Add(absoluteTTL); exp.After(limit) {
		exp = limit
	}
	if !exp.After(s.expiry) {
		return s, false
	}
	s.expiry = exp
	return s, true
}

// revokeUntil 作废条目需要保留到的时刻:此后该会话的任何令牌都已过期。
// 作废之后不会再续签,已签发的令牌过期时间都不晚于 now + 空闲有效期,也不晚于登录时间 + 绝对有效期。
func (s session) revokeUntil(now time.Time) time.Time {
	until := time.Unix(now.Unix(), 0).UTC().Add(idleTTL)
	if limit := s.login.Add(absoluteTTL); until.After(limit) {
		until = limit
	}
	return until
}

// maxAge Cookie 的 Max-Age(秒),与令牌过期时间一致。
func (s session) maxAge(now time.Time) int {
	return int(s.expiry.Unix() - now.Unix())
}

func tokenMAC(key, payload []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(tokenLabel)
	m.Write(payload)
	return m.Sum(nil)
}

// signToken 用会话密钥签发令牌。
func signToken(key []byte, s session) string {
	buf := make([]byte, payloadLen, tokenLen)
	buf[0] = tokenVersion
	copy(buf[1:], s.id[:])
	binary.BigEndian.PutUint64(buf[1+sessionIDLen:], uint64(s.login.Unix()))
	binary.BigEndian.PutUint64(buf[1+sessionIDLen+8:], uint64(s.expiry.Unix()))
	buf = append(buf, tokenMAC(key, buf)...)
	return tokenEncoding.EncodeToString(buf)
}

// openToken 校验令牌并取出会话:长度、编码、版本不对的尽早拒绝,签名用 hmac.Equal 比较,
// 最后检查空闲有效期与绝对有效期。
func openToken(key []byte, v string, now time.Time) (session, error) {
	var s session
	if len(v) == 0 || len(v) > maxTokenLen {
		return s, errTokenMalformed
	}
	raw, err := tokenEncoding.DecodeString(v)
	if err != nil || len(raw) != tokenLen || raw[0] != tokenVersion {
		return s, errTokenMalformed
	}
	if len(key) != sessionKeyLen || !hmac.Equal(raw[payloadLen:], tokenMAC(key, raw[:payloadLen])) {
		return s, errTokenSignature
	}
	copy(s.id[:], raw[1:1+sessionIDLen])
	login := int64(binary.BigEndian.Uint64(raw[1+sessionIDLen:]))
	expiry := int64(binary.BigEndian.Uint64(raw[1+sessionIDLen+8:]))
	if login <= 0 || expiry <= login || expiry-login > int64(absoluteTTL/time.Second) {
		return s, errTokenMalformed
	}
	s.login = time.Unix(login, 0).UTC()
	s.expiry = time.Unix(expiry, 0).UTC()
	if !now.Before(s.expiry) || !now.Before(s.login.Add(absoluteTTL)) {
		return s, errTokenExpired
	}
	return s, nil
}

// newSessionKey 生成新的会话签名密钥(32 字节随机数,base64 存储)。
func newSessionKey() string {
	k := make([]byte, sessionKeyLen)
	_, _ = rand.Read(k) // crypto/rand.Read 不会失败(Go 1.24 起)
	return base64.StdEncoding.EncodeToString(k)
}

// decodeSessionKey 取出会话密钥;缺失或长度不对时返回 nil(此时没有任何会话有效)。
func decodeSessionKey(s string) []byte {
	if s == "" {
		return nil
	}
	k, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(k) != sessionKeyLen {
		return nil
	}
	return k
}
