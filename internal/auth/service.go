package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

const (
	sweepInterval     = time.Minute // 定时清理过期的作废条目与节流条目
	maxSessionCookies = 4           // 同名 Cookie 最多看几个
)

var (
	errNotReady       = model.NewError(model.CodeUnavailable, "鉴权模块未就绪")
	errStoreMissing   = model.NewError(model.CodeUnavailable, "设置存储未就绪")
	errLoadFailed     = model.NewError(model.CodeUnavailable, "鉴权数据读取失败，请稍后再试")
	errSaveFailed     = model.NewError(model.CodeUnavailable, "鉴权数据保存失败，请稍后再试")
	errJustChanged    = model.NewError(model.CodeUnavailable, "访问密码刚刚被修改，请重试")
	errNotLoggedIn    = model.NewError(model.CodeUnauthorized, "未登录")
	errSessionInvalid = model.NewError(model.CodeUnauthorized, "登录已失效，请重新登录")
	errNoPassword     = model.NewError(model.CodeUnauthorized, "尚未设置访问密码")
	errWrongPassword  = model.NewError(model.CodeUnauthorized, "密码不正确")
	errWrongCurrent   = model.NewError(model.CodeForbidden, "当前密码不正确")
	errNotSet         = model.NewError(model.CodeConflict, "尚未设置访问密码")
	errAlreadySet     = model.NewError(model.CodeConflict, "访问密码已设置")
	errChanged        = model.NewError(model.CodeConflict, "访问密码已被修改，请刷新后重试")
	errSamePassword   = model.NewError(model.CodeBadRequest, "新密码不能与当前密码相同")
)

// errHashMoved 登录校验期间已存的密码哈希变了;只在本包内传递(handleLogin 据此重试),不会成为接口响应。
var errHashMoved = errors.New("auth: password hash changed during login")

// service 鉴权模块的运行状态。
//
// 鉴权数据(密码哈希、会话密钥)缓存在内存里,不在每个请求上 Load 整个设置文档:设置存储通知 auth 部分
// 有变化(含其他进程改写数据文件,如 reset-password)时只把缓存标记为过期,下一次用到时在 syncMu 下重新载入;
// 本模块自己写入后同样标记过期并立即重新载入。载入失败时一律回 unavailable,不放行。
// 免鉴权的 state / setup / login 另先经 syncStore 让存储检查外部改写(见 syncStore)。
type service struct {
	hub     *ports.Hub
	dataDir string
	log     *slog.Logger
	now     func() time.Time

	throttle *throttle

	syncMu    sync.Mutex   // 串行化初始化与重新载入
	persistMu sync.Mutex   // 串行化作废表落盘
	wantGen   atomic.Int64 // 每收到一次 auth 变化通知(或自己写入后)加一

	mu        sync.RWMutex
	store     settings.Store // 初始化完成前为 nil
	cancelSub func()
	loaded    bool
	haveGen   int64
	hash      string
	keyText   string
	key       []byte // 会话密钥;缺失或无法识别时为 nil(此时没有任何会话有效)
	revoked   revokedList
	ownHashes map[string]struct{} // 本模块写入(含正在写入)的密码哈希,见 applyLocked
	closed    bool

	stop chan struct{}
	wg   sync.WaitGroup
}

func newService(hub *ports.Hub, dataDir string, log *slog.Logger, now func() time.Time) *service {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &service{
		hub:       hub,
		dataDir:   dataDir,
		log:       log,
		now:       now,
		throttle:  newThrottle(),
		ownHashes: map[string]struct{}{},
		stop:      make(chan struct{}),
	}
}

func (s *service) revokedPath() string {
	return filepath.Join(s.dataDir, revokedFileName)
}

// onChange 设置存储的变更回调:只做标记,不阻塞存储。
func (s *service) onChange(c settings.Change) {
	if c.Has(settings.SectionAuth) {
		s.wantGen.Add(1)
	}
}

func (s *service) fresh() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loaded && s.haveGen >= s.wantGen.Load()
}

// refresh 保证缓存是最新的:首次使用时接上设置存储并载入作废表,之后在收到变化通知时重新载入。
func (s *service) refresh(ctx context.Context) error {
	if s.fresh() {
		return nil
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if s.fresh() {
		return nil
	}
	s.mu.RLock()
	store, closed := s.store, s.closed
	s.mu.RUnlock()
	if closed {
		return errNotReady
	}
	var (
		cancel  func()
		revoked revokedList
	)
	attach := store == nil
	if attach {
		var err error
		if store, cancel, revoked, err = s.attach(ctx); err != nil {
			return err
		}
	}
	gen := s.wantGen.Load()
	doc, err := store.Load(ctx)
	if err != nil {
		if attach {
			cancel()
		}
		s.log.Warn("auth: cannot load auth data", "err", err)
		return errLoadFailed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		if attach {
			cancel()
		}
		return errNotReady
	}
	if attach {
		s.store, s.cancelSub, s.revoked = store, cancel, revoked
	}
	s.applyLocked(doc.Auth)
	s.haveGen = gen
	return nil
}

// attach 查找设置存储、登记变更回调、载入作废表。作废表读不出来时无法知道哪些会话已退出,
// 于是轮换会话密钥(全部会话失效)并重写一份空表。
func (s *service) attach(ctx context.Context) (settings.Store, func(), revokedList, error) {
	store, err := ports.Lookup[settings.Store](s.hub)
	if err != nil {
		return nil, nil, nil, errStoreMissing
	}
	cancel := store.Subscribe(s.onChange) // 先登记再载入,中间的变化不会漏掉
	revoked, err := readRevoked(s.revokedPath(), s.now())
	if err != nil {
		s.log.Warn("auth: revoked-session list unreadable; rotating the session key", "err", err)
		if _, err := store.Update(ctx, func(doc *settings.Document) error {
			if doc.Auth.SessionKey != "" {
				doc.Auth.SessionKey = newSessionKey()
			}
			return nil
		}); err != nil {
			cancel()
			s.log.Warn("auth: cannot rotate the session key", "err", err)
			return nil, nil, nil, errSaveFailed
		}
		revoked = revokedList{}
		if err := writeFileAtomic(s.revokedPath(), revoked.encode()); err != nil {
			s.log.Warn("auth: cannot save the revoked-session list", "err", err)
		}
	}
	return store, cancel, revoked, nil
}

// applyLocked 换上新的鉴权数据(s.mu 已持有)。会话密钥变了:旧会话全部失效,作废表随之清空。
// 密码哈希被本模块之外改动了(reset-password、迁移导入等):节流计数一并清零,让刚重置密码的人不必等锁定结束;
// 本模块自己写入的哈希(首设、改密、登录时按新参数重算,写入前经 expectOwnHash 记下)不清零,
// 免得在面板里改一次密码就解除了别人的锁定。
func (s *service) applyLocked(a settings.Auth) {
	if s.loaded {
		if a.SessionKey != s.keyText {
			clear(s.revoked)
		}
		if a.PasswordHash != s.hash {
			if _, own := s.ownHashes[a.PasswordHash]; !own {
				s.throttle.clear()
				// 外部改写之后,还没写进去的本模块写入都会因哈希对不上而失败,已写进去的已被覆盖。
				clear(s.ownHashes)
			}
		}
	}
	delete(s.ownHashes, a.PasswordHash)
	s.loaded = true
	s.hash = a.PasswordHash
	s.keyText = a.SessionKey
	s.key = decodeSessionKey(a.SessionKey)
}

// expectOwnHash 本模块写入新的密码哈希之前调用:记下它,applyLocked 见到它时不清空节流计数。
// 返回的函数在写入失败时调用,撤销这条记录。hash 为空时什么都不做。
func (s *service) expectOwnHash(hash string) (forget func()) {
	if hash == "" {
		return func() {}
	}
	s.mu.Lock()
	s.ownHashes[hash] = struct{}{}
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.ownHashes, hash)
		s.mu.Unlock()
	}
}

// markStale 标记缓存过期,下一次用到时重新载入。
func (s *service) markStale() {
	s.wantGen.Add(1)
}

// invalidate 自己写入后调用:标记缓存过期并立即重新载入(失败时留给下一个请求重试)。
func (s *service) invalidate(ctx context.Context) {
	s.markStale()
	if err := s.refresh(ctx); err != nil {
		s.log.Warn("auth: reload after update failed", "err", err)
	}
}

// authView 一次请求用到的鉴权数据快照。
type authView struct {
	store settings.Store
	hash  string
	key   []byte
}

// syncStore 先让设置存储确认数据文件有没有被其他进程改写:真实存储在 Load 前检查,改写了就重新载入并通知。
// 读到的鉴权数据与缓存不一致时直接把缓存标记为过期,不等通知(通知可能正由别的 goroutine 投递、还没送到),
// 随后的 view 即重新载入。用在免鉴权的 state / setup / login:命令行刚执行完 reset-password,
// 用户马上打开面板或登录时就以新数据为准,不必等存储约 2 秒一次的定时检查,也不会把刚设的新密码当成密码错计数。
// 受保护接口的鉴权只用缓存,不读存储。读取失败不影响本次请求(随后照常按缓存处理)。
func (s *service) syncStore(ctx context.Context) {
	s.mu.RLock()
	store, hash, keyText := s.store, s.hash, s.keyText
	s.mu.RUnlock()
	if store == nil {
		return
	}
	if doc, err := store.Load(ctx); err == nil && (doc.Auth.PasswordHash != hash || doc.Auth.SessionKey != keyText) {
		s.markStale()
	}
}

func (s *service) view(ctx context.Context) (authView, error) {
	if err := s.refresh(ctx); err != nil {
		return authView{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return authView{}, errNotReady
	}
	return authView{store: s.store, hash: s.hash, key: s.key}, nil
}

// sessionOf 从请求的 wf_session Cookie 取出有效会话(其他名字的 Cookie 一律不看)。
// present 报告请求是否带了该 Cookie。
func (s *service) sessionOf(r *http.Request, key []byte, now time.Time) (sess session, present, ok bool) {
	cookies := r.CookiesNamed(apiregistry.SessionCookie)
	present = len(cookies) > 0
	if key == nil {
		return session{}, present, false
	}
	for i, c := range cookies {
		if i == maxSessionCookies {
			break
		}
		got, err := openToken(key, c.Value, now)
		if err == nil && !s.isRevoked(got.id, now) {
			return got, present, true
		}
	}
	return session{}, present, false
}

func (s *service) isRevoked(id [sessionIDLen]byte, now time.Time) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.revoked.has(id, now)
}

// authenticate 实现 apiregistry.Authenticator:不计入节流。
func (s *service) authenticate(r *http.Request) error {
	v, err := s.view(r.Context())
	if err != nil {
		return err
	}
	if v.hash == "" {
		return errNoPassword
	}
	switch _, present, ok := s.sessionOf(r, v.key, s.now()); {
	case ok:
		return nil
	case present:
		return errSessionInvalid
	default:
		return errNotLoggedIn
	}
}

// revoke 作废一个会话。作废表已满时改为轮换会话密钥(全部会话失效)并清空作废表;
// 轮换失败时仍记进内存里的作废表,保证本进程内该会话不再有效。
func (s *service) revoke(ctx context.Context, store settings.Store, sess session, now time.Time) {
	until := sess.revokeUntil(now)
	s.mu.Lock()
	s.revoked.prune(now)
	full := len(s.revoked) >= maxRevoked
	if !full {
		s.revoked[sess.id] = until
	}
	s.mu.Unlock()
	if full {
		_, err := store.Update(ctx, func(doc *settings.Document) error {
			doc.Auth.SessionKey = newSessionKey()
			return nil
		})
		if err == nil {
			s.afterKeyRotation(ctx)
			return
		}
		s.log.Warn("auth: cannot rotate the session key; keeping the revocation in memory", "err", err)
		s.mu.Lock()
		s.revoked[sess.id] = until
		s.mu.Unlock()
	}
	s.persistRevoked()
}

// afterKeyRotation 会话密钥轮换之后:清空作废表并落盘,重新载入鉴权数据。
func (s *service) afterKeyRotation(ctx context.Context) {
	s.mu.Lock()
	clear(s.revoked)
	s.mu.Unlock()
	s.persistRevoked()
	s.invalidate(ctx)
}

// persistRevoked 把作废表写到数据目录;失败只记日志(内存里的作废表照常生效)。
func (s *service) persistRevoked() {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	s.mu.RLock()
	data := s.revoked.encode()
	s.mu.RUnlock()
	if err := writeFileAtomic(s.revokedPath(), data); err != nil {
		s.log.Warn("auth: cannot save the revoked-session list", "err", err)
	}
}

// sweep 清理过期的作废条目与节流条目。
func (s *service) sweep() {
	now := s.now()
	s.throttle.prune(now)
	s.mu.Lock()
	s.revoked.prune(now)
	s.mu.Unlock()
}

func (s *service) startSweeper() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(sweepInterval)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				s.sweep()
			}
		}
	}()
}

// close 停止定时清理、取消变更回调;之后的请求回 unavailable。
func (s *service) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	cancel := s.cancelSub
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	close(s.stop)
	s.wg.Wait()
}

// lockError 本客户端或全局处于锁定中时返回 too_many_requests。
func (s *service) lockError(client string, now time.Time) error {
	until := s.throttle.lockedUntil(client, now)
	if until.IsZero() {
		return nil
	}
	return model.NewError(model.CodeTooManyRequests, "密码错误次数过多，请稍后再试").
		WithDetail(model.RetryDetail{RetryAfterSec: retryAfterSec(until, now)})
}

// verifyPassword 在一个哈希计算名额内校验密码。通过后:next 非空时按当前参数算出 next 的哈希;
// next 为空且已存哈希参数过时,按当前参数重算 password 的哈希。取得名额后再查一次锁定,
// 排队期间别的请求触发了锁定的,这次不再校验。
func (s *service) verifyPassword(ctx context.Context, client, password, encoded, next string) (ok bool, newHash string, err error) {
	release, err := acquireHashSlot(ctx)
	if err != nil {
		return false, "", err
	}
	defer release()
	if err := s.lockError(client, s.now()); err != nil {
		return false, "", err
	}
	ok, stale, err := matchPassword(password, encoded)
	if err != nil || !ok {
		return false, "", err
	}
	switch {
	case next != "":
		newHash = deriveHash(next, argonMemory, argonTime, argonThreads).String()
	case stale:
		newHash = deriveHash(password, argonMemory, argonTime, argonThreads).String()
	}
	return true, newHash, nil
}

// storeError 把存储写入失败转成统一错误:本包与存储给出的 *model.Error 原样返回,其余记日志后回 unavailable。
func (s *service) storeError(err error) error {
	var me *model.Error
	if errors.As(err, &me) {
		return me
	}
	s.log.Warn("auth: settings update failed", "err", err)
	return errSaveFailed
}

// setSessionCookie 下发会话 Cookie:Path=/、HttpOnly、SameSite=Strict、Max-Age 与令牌过期一致;
// 请求本身是 TLS 时加 Secure(不看 X-Forwarded-*)。
func setSessionCookie(w http.ResponseWriter, r *http.Request, key []byte, sess session, now time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     apiregistry.SessionCookie,
		Value:    signToken(key, sess),
		Path:     "/",
		MaxAge:   max(sess.maxAge(now), 1),
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}

// clearSessionCookie 下发同名、立即过期的 Cookie(MaxAge<0,即 Max-Age=0)。
func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     apiregistry.SessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}
