package auth

import (
	"context"
	"errors"
	"net/http"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// handleState GET /auth/state(免鉴权):是否已设密码、是否已登录、本客户端或全局的锁定截止时间。
// 令牌剩余不足 6.5 天时续签同一会话;带着无效会话 Cookie 的顺带清除。
func (s *service) handleState(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	s.syncStore(ctx)
	v, err := s.view(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	st := model.AuthState{PasswordSet: v.hash != ""}
	sess, present, ok := s.sessionOf(r, v.key, now)
	switch {
	case st.PasswordSet && ok:
		st.Authenticated = true
		if next, renew := sess.renewed(now); renew {
			setSessionCookie(w, r, v.key, next, now)
		}
	case present:
		clearSessionCookie(w, r)
	}
	if until := s.throttle.lockedUntil(clientKey(r.RemoteAddr), now); !until.IsZero() {
		u := until.UTC()
		st.LockedUntil = &u
	}
	return apiregistry.OK(w, st)
}

// handleSetup POST /auth/setup(免鉴权):只在尚未设置密码时可用;成功即登录。
// 哈希在存储的锁外算好,在一次 Update 里检查并写入,两个并发的首设只有一个成功。
func (s *service) handleSetup(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	s.syncStore(ctx)
	v, err := s.view(ctx)
	if err != nil {
		return err
	}
	var req model.PasswordSetup
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	if v.hash != "" {
		return errAlreadySet
	}
	if err := checkPasswordRules(req.Password); err != nil {
		return err
	}
	hash, err := hashPassword(ctx, req.Password)
	if err != nil {
		return err
	}
	now := s.now()
	setAt := now.UTC()
	keyText := newSessionKey()
	forget := s.expectOwnHash(hash)
	if _, err := v.store.Update(ctx, func(doc *settings.Document) error {
		if doc.Auth.PasswordHash != "" {
			return errAlreadySet
		}
		doc.Auth = settings.Auth{PasswordHash: hash, PasswordSetAt: &setAt, SessionKey: keyText}
		return nil
	}); err != nil {
		forget()
		return s.storeError(err)
	}
	s.afterKeyRotation(ctx)
	setSessionCookie(w, r, decodeSessionKey(keyText), newSession(now), now)
	return apiregistry.NoContent(w)
}

// handleLogin POST /auth/login(免鉴权):锁定中回 429;密码错回 401 并计入节流;
// 成功清零本客户端计数并签发新会话(每次登录都换新会话 id)。
//
// 校验期间已存的密码哈希被改动了(另一次登录按新参数重算、改密、外部重置)时,用户输入的密码对当时的哈希是对的,
// 不能就此判为密码错:重新取缓存,按最新的哈希从头再校验一次,仍不对才按密码错处理并计数。只再试一次,
// 再试时哈希又变了就回 503(访问密码刚刚被修改,请重试),不计数;不回 409,409 在本接口表示尚未设置密码。
func (s *service) handleLogin(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	s.syncStore(ctx)
	v, err := s.view(ctx)
	if err != nil {
		return err
	}
	client := clientKey(r.RemoteAddr)
	if err := s.lockError(client, s.now()); err != nil {
		return err
	}
	var req model.LoginRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	key, err := s.checkLogin(ctx, v, client, req.Password)
	if errors.Is(err, errHashMoved) {
		s.markStale() // 改动的通知可能还没送到,不能沿用缓存
		if v, err = s.view(ctx); err != nil {
			return err
		}
		if key, err = s.checkLogin(ctx, v, client, req.Password); errors.Is(err, errHashMoved) {
			return errJustChanged
		}
	}
	if err != nil {
		return err
	}
	s.throttle.reset(client)
	now := s.now()
	setSessionCookie(w, r, key, newSession(now), now)
	return apiregistry.NoContent(w)
}

// checkLogin 按 v 里的哈希校验一次登录密码,通过时返回签发会话用的会话密钥。密码错时计入节流并返回 401;
// 校验期间已存的哈希变了时返回 errHashMoved。哈希参数已过时(按当前参数重算)或会话密钥缺失时,
// 与校验时的哈希比对后一并写入。
func (s *service) checkLogin(ctx context.Context, v authView, client, password string) ([]byte, error) {
	if v.hash == "" {
		return nil, errNotSet
	}
	ok, newHash, err := s.verifyPassword(ctx, client, password, v.hash, "")
	if err != nil {
		return nil, err
	}
	if !ok {
		s.throttle.fail(client, s.now())
		return nil, errWrongPassword
	}
	if newHash == "" && v.key != nil {
		cur, err := s.view(ctx)
		if err != nil {
			return nil, err
		}
		switch {
		case cur.hash == "":
			return nil, errNotSet
		case cur.hash != v.hash:
			return nil, errHashMoved
		}
		return cur.key, nil
	}
	var keyText string
	forget := s.expectOwnHash(newHash)
	if _, err := v.store.Update(ctx, func(doc *settings.Document) error {
		switch doc.Auth.PasswordHash {
		case "":
			return errNotSet
		case v.hash:
		default:
			return errHashMoved
		}
		if newHash != "" {
			doc.Auth.PasswordHash = newHash
		}
		if decodeSessionKey(doc.Auth.SessionKey) == nil {
			doc.Auth.SessionKey = newSessionKey()
		}
		keyText = doc.Auth.SessionKey
		return nil
	}); err != nil {
		forget()
		if errors.Is(err, errHashMoved) {
			return nil, errHashMoved
		}
		return nil, s.storeError(err)
	}
	s.invalidate(ctx)
	return decodeSessionKey(keyText), nil
}

// handleLogout POST /auth/logout(需登录):作废本会话并清除 Cookie。
func (s *service) handleLogout(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v, err := s.view(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	if sess, _, ok := s.sessionOf(r, v.key, now); ok {
		s.revoke(ctx, v.store, sess, now)
	}
	clearSessionCookie(w, r)
	return apiregistry.NoContent(w)
}

// handleChangePassword PUT /auth/password(需登录):当前密码错回 403(不回 401,免得前端把已登录的人
// 踢回登录页)并计入节流;写入新哈希并轮换会话密钥(其他会话全部失效),本端随即获得新会话。
func (s *service) handleChangePassword(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	v, err := s.view(ctx)
	if err != nil {
		return err
	}
	client := clientKey(r.RemoteAddr)
	if err := s.lockError(client, s.now()); err != nil {
		return err
	}
	var req model.PasswordChange
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	if v.hash == "" {
		return errNotSet
	}
	if err := checkPasswordRules(req.NewPassword); err != nil {
		return err
	}
	if req.NewPassword == req.CurrentPassword {
		return errSamePassword
	}
	ok, newHash, err := s.verifyPassword(ctx, client, req.CurrentPassword, v.hash, req.NewPassword)
	if err != nil {
		return err
	}
	if !ok {
		s.throttle.fail(client, s.now())
		return errWrongCurrent
	}
	now := s.now()
	setAt := now.UTC()
	keyText := newSessionKey()
	forget := s.expectOwnHash(newHash)
	if _, err := v.store.Update(ctx, func(doc *settings.Document) error {
		if doc.Auth.PasswordHash != v.hash {
			return errChanged
		}
		doc.Auth.PasswordHash = newHash
		doc.Auth.PasswordSetAt = &setAt
		doc.Auth.SessionKey = keyText
		return nil
	}); err != nil {
		forget()
		return s.storeError(err)
	}
	s.afterKeyRotation(ctx)
	setSessionCookie(w, r, decodeSessionKey(keyText), newSession(now), now)
	return apiregistry.NoContent(w)
}
