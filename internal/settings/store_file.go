package settings

// settings.Store 的文件实现。
//
// 数据文件 <dataDir>/settings.json,权限 0600;数据目录不存在时以 0700 新建(已有目录不改权限)。
//
// 写入:同目录临时文件 → fsync → 把当前主文件硬链接为 settings.json.bak(文件系统不支持硬链接时复制)→
// rename 覆盖主文件 → fsync 目录。主文件任何时刻都是完整的一版,.bak 是上一版。
//
// 打开:
//   - 文件不存在:首次运行,以 NewDefault() 立即落盘(Revision 为 1);
//   - 读文件出错(权限、不是普通文件等):返回错误,不动文件;
//   - 内容无法使用(不是合法 JSON、被截断、字段类型不符,见 fileformat.go):改用 settings.json.bak;
//     .bak 也不可用时以默认文档启动。两种情况都先把坏文件留存为 settings.json.corrupt-<UTC 时间戳>,
//     再重写主文件,并用 slog.Error 写明原委(用户仍能进面板恢复备份);
//   - 来自更新版本(schemaVersion 更高或含不认识的字段):返回错误,不改动、不覆盖任何文件;
//   - schemaVersion 较低:按 migrate.go 的迁移表逐级升级,升级前原文件另存为 settings.json.v<旧版本>.bak;
//   - 读回的文档里 nil 列表补成空切片(见 fileformat.go);已有的用户数据不会被默认值覆盖。
//   同一进程内对同一目录多次 Open 返回同一个实例。
//
// 读写:
//   - Load 读当前快照并深拷贝(copy.go),不加锁;
//   - Update 串行(进程内信号量 + 跨进程 settings.lock,见 lock_*.go):先确认主文件没被别的进程改过
//     (改过就先重新载入),把当前文档的深拷贝交给 fn;fn 返回错误时什么都不改并原样返回;
//     随后按部分比较新旧文档,确有变化才落盘、Revision 加一并通知,没有变化不写盘、不加 Revision、不通知,
//     返回当前文档。SchemaVersion 与 Revision 由存储维护,fn 里改了也会被覆盖。
//     fn 里不要再调用同一存储的 Load / Update(需要等同一把锁)。
//
// 外部改写:Load / Update 前比对主文件的 stat(同一文件、大小、修改时间),变了就重新载入并按变化的部分通知;
// 设置模块(module.go)另在后台约每 2 秒检查一次。重新载入后 Revision 保持单调。运行中主文件变得不能用时,
// Load 继续返回内存里的文档,并记一次 error 日志;之后的 Update 与打开时的处理一致:
//   - 内容无法使用:写入前把它留存为 corrupt-<UTC 时间戳>(不让它顶替 .bak),再写入当前文档;
//   - 来自更新版本:拒绝写入(conflict),不改动、不覆盖文件;
//   - 读文件出错:返回错误,不动文件;文件被删除时直接写入当前文档。
//
// 通知:变化在锁内按 Revision 顺序排队,由同一时刻唯一的投递者在锁外依次回调,所以同一订阅者收到的
// Revision 递增;回调里调用 Load / Update 不会死锁(嵌套产生的通知排在队尾,由外层投递者送出)。
// 每个订阅者拿到自己的一份 Sections;回调 panic 时记 error 日志并继续通知其他订阅者。

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"wayfinder/internal/model"
)

const (
	fileName          = "settings.json"
	lockName          = "settings.lock"
	tempPattern       = fileName + ".tmp-*"
	corruptTimeLayout = "20060102T150405Z"
)

func init() {
	RegisterOpener(openShared)
}

var (
	openMu sync.Mutex
	opened = map[string]*fileStore{}
)

// openShared 是登记给 Open 的实现:同一目录只打开一次。
func openShared(dataDir string) (Store, error) {
	if dataDir == "" {
		return nil, errors.New("设置存储：数据目录为空")
	}
	openMu.Lock()
	defer openMu.Unlock()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建数据目录失败：%w", err)
	}
	dir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("数据目录不可用：%w", err)
	}
	key := dir
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		key = real
	}
	if s, ok := opened[key]; ok {
		return s, nil
	}
	s, err := newFileStore(dir, defaultConfig())
	if err != nil {
		return nil, err
	}
	opened[key] = s
	return s, nil
}

// storeConfig 存储的可替换参数(测试里换成假的迁移表、固定时钟与日志)。
type storeConfig struct {
	schema     int
	migrations map[int]migration
	now        func() time.Time
	logger     *slog.Logger // 为 nil 时用 slog.Default()
}

func defaultConfig() storeConfig {
	return storeConfig{schema: SchemaVersion, migrations: migrations, now: time.Now}
}

type fileStore struct {
	dir, path, bakPath, lockPath string
	cfg                          storeConfig

	// op 容量为 1 的信号量:写入与重新载入在进程内串行,等待时可随 ctx 取消。
	op chan struct{}
	// snap 当前快照,只在持有 op 时替换。
	snap atomic.Pointer[snapshot]

	notifyMu   sync.Mutex
	subs       []subscriber
	nextSub    uint64
	pending    []Change
	delivering bool
}

// snapshot 某一时刻的文档,发布后不再修改。
type snapshot struct {
	doc *Document
	// hashes 文档按文件格式编码后各顶层成员的摘要,用于按部分比较。
	hashes sectionHashes
	// authVersion 仅在本进程内比较，能识别通知投递前已改回原值的鉴权数据。
	authVersion uint64
	// stamp 已经看过的磁盘主文件;nil 表示当时不存在或读不到。
	stamp os.FileInfo
	// diskErr 非空表示 stamp 那一份主文件不能用(原因见错误),内存里的文档来自更早的一版。
	diskErr error
}

// CurrentAuthGeneration 仅供本地信任库核对面板身份。使用已发布的整段鉴权摘要，
// 不读取口令明文，不投递通知，也不在信任库持锁期间回调设置订阅者。
// 无可用密码、会话密钥或有效的磁盘快照时返回零摘要。磁盘暂时故障不会
// 伪造密码变更通知，恢复后仍按实际载入的鉴权数据比较。
func (s *fileStore) CurrentAuthGeneration() ([32]byte, uint64) {
	mark, version, _ := s.CurrentSetupGeneration()
	return mark, version
}

// CurrentSetupGeneration 允许全新安装在未设置面板密码时使用路由器身份。
// 只接受确实为空的初始值。磁盘异常和不完整的认证信息均阻止接入。
func (s *fileStore) CurrentSetupGeneration() ([32]byte, uint64, bool) {
	cur := s.snap.Load()
	if cur.diskErr == nil && cur.doc.Auth == (Auth{}) {
		return [32]byte{}, cur.authVersion, true
	}
	if cur.diskErr != nil || cur.doc.Auth.PasswordHash == "" || len(cur.doc.Auth.SessionKey) != base64.StdEncoding.EncodedLen(32) {
		return [32]byte{}, cur.authVersion, false
	}
	key, err := base64.StdEncoding.Strict().DecodeString(cur.doc.Auth.SessionKey)
	clear(key)
	if err != nil || len(key) != 32 {
		return [32]byte{}, cur.authVersion, false
	}
	return cur.hashes[string(SectionAuth)], cur.authVersion, true
}

// publish 在同一快照中发布鉴权摘要和进程内版本。调用方持有 op。
func (s *fileStore) publish(next *snapshot, changed []Section) {
	next.authVersion = s.snap.Load().authVersion
	if slices.Contains(changed, SectionAuth) {
		next.authVersion++
	}
	s.snap.Store(next)
}

type subscriber struct {
	id uint64
	fn func(Change)
}

func newFileStore(dir string, cfg storeConfig) (*fileStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("创建数据目录失败：%w", err)
	}
	s := &fileStore{
		dir:      dir,
		path:     filepath.Join(dir, fileName),
		bakPath:  filepath.Join(dir, fileName+".bak"),
		lockPath: filepath.Join(dir, lockName),
		cfg:      cfg,
		op:       make(chan struct{}, 1),
	}
	release, err := lockFile(context.Background(), s.lockPath)
	if err != nil {
		return nil, err
	}
	defer release()
	s.removeStaleTemps()
	snap, err := s.loadInitial()
	if err != nil {
		return nil, err
	}
	s.snap.Store(snap)
	return s, nil
}

func (s *fileStore) log() *slog.Logger {
	if s.cfg.logger != nil {
		return s.cfg.logger
	}
	return slog.Default()
}

// ---- 打开 ----------------------------------------------------------------

func (s *fileStore) loadInitial() (*snapshot, error) {
	raw, fi, err := readFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		doc := NewDefault()
		doc.Revision = 1
		return s.persist(doc, false)
	}
	if err != nil {
		return nil, fmt.Errorf("读取设置文件失败：%w", err)
	}
	doc, from, err := decodeDocument(raw, s.path, s.cfg.schema, s.cfg.migrations)
	var bad *unusableError
	switch {
	case err == nil && from < s.cfg.schema:
		if err := s.keepVersion(raw, from); err != nil {
			return nil, err
		}
		return s.persist(doc, true)
	case err == nil:
		_, hashes, err := s.prepare(doc)
		if err != nil {
			return nil, err
		}
		return &snapshot{doc: doc, hashes: hashes, stamp: fi}, nil
	case errors.As(err, &bad):
		return s.recoverFrom(bad)
	default:
		return nil, err
	}
}

// recoverFrom 主文件无法使用:改用 .bak,.bak 也不可用时用默认文档;坏文件先留存。
func (s *fileStore) recoverFrom(cause *unusableError) (*snapshot, error) {
	var (
		doc  *Document
		from int
	)
	braw, _, err := readFile(s.bakPath)
	switch {
	case err == nil:
		d, f, err := decodeDocument(braw, s.bakPath, s.cfg.schema, s.cfg.migrations)
		var bad *unusableError
		switch {
		case err == nil:
			doc, from = d, f
		case errors.As(err, &bad):
			// .bak 也不可用,用默认文档
		default:
			return nil, err
		}
	case errors.Is(err, fs.ErrNotExist):
	default:
		return nil, fmt.Errorf("读取设置备份失败：%w", err)
	}

	kept, err := s.keepAside(s.path)
	if err != nil {
		return nil, fmt.Errorf("留存无法使用的设置文件失败：%w", err)
	}
	fromBackup := doc != nil
	if !fromBackup {
		doc = NewDefault()
		doc.Revision = 1
	} else if from < s.cfg.schema {
		if err := s.keepVersion(braw, from); err != nil {
			return nil, err
		}
	}
	snap, err := s.persist(doc, false)
	if err != nil {
		return nil, err
	}
	if fromBackup {
		s.log().Error("settings file unusable; kept it aside and switched to the previous version from the backup copy",
			"file", s.path, "reason", cause.reason, "kept", kept, "backup", s.bakPath)
	} else {
		s.log().Error("settings file and its backup copy unusable; kept the file aside and started from defaults, a backup can be imported from the panel",
			"file", s.path, "reason", cause.reason, "kept", kept)
	}
	return snap, nil
}

// ---- 编码与写入 ------------------------------------------------------------

// prepare 补齐空列表、写上结构版本,按文件格式编码并算出各顶层成员的摘要。
func (s *fileStore) prepare(doc *Document) ([]byte, sectionHashes, error) {
	doc.SchemaVersion = s.cfg.schema
	normalizeLists(doc)
	raw, err := encodeDocument(doc)
	if err != nil {
		return nil, nil, err
	}
	hashes, err := hashSections(raw)
	if err != nil {
		return nil, nil, err
	}
	return raw, hashes, nil
}

// persist 把 doc 写成主文件并返回对应的快照;rotate 为 true 时先把当前主文件留作 .bak。
func (s *fileStore) persist(doc *Document, rotate bool) (*snapshot, error) {
	raw, hashes, err := s.prepare(doc)
	if err != nil {
		return nil, err
	}
	fi, err := s.writeMain(raw, rotate)
	if err != nil {
		return nil, err
	}
	return &snapshot{doc: doc, hashes: hashes, stamp: fi}, nil
}

func (s *fileStore) writeMain(raw []byte, rotate bool) (os.FileInfo, error) {
	return s.writeAtomic(s.path, raw, func() {
		if !rotate {
			return
		}
		if err := cloneFile(s.path, s.bakPath); err != nil {
			s.log().Warn("settings backup copy not refreshed", "file", s.bakPath, "err", err)
		}
	})
}

// writeAtomic 同目录临时文件 → fsync → beforeRename → rename 覆盖 dst → fsync 目录;返回写入文件的 stat。
func (s *fileStore) writeAtomic(dst string, raw []byte, beforeRename func()) (os.FileInfo, error) {
	tmp, err := os.CreateTemp(s.dir, tempPattern)
	if err != nil {
		return nil, fmt.Errorf("写设置文件失败：%w", err)
	}
	name := tmp.Name()
	done := false
	defer func() {
		if !done {
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		return nil, fmt.Errorf("写设置文件失败：%w", err)
	}
	if err := tmp.Sync(); err != nil {
		return nil, fmt.Errorf("写设置文件失败：%w", err)
	}
	fi, err := tmp.Stat()
	if err != nil {
		return nil, fmt.Errorf("写设置文件失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("写设置文件失败：%w", err)
	}
	if beforeRename != nil {
		beforeRename()
	}
	if err := renameOver(name, dst); err != nil {
		return nil, fmt.Errorf("写设置文件失败：%w", err)
	}
	done = true
	if err := syncDir(s.dir); err != nil {
		s.log().Warn("settings directory sync failed", "dir", s.dir, "err", err)
	}
	return fi, nil
}

// keepVersion 升级前把原文件内容另存为 settings.json.v<版本>.bak。
func (s *fileStore) keepVersion(raw []byte, version int) error {
	dst := s.path + ".v" + strconv.Itoa(version) + ".bak"
	if _, err := s.writeAtomic(dst, raw, nil); err != nil {
		return fmt.Errorf("另存升级前的设置文件失败：%w", err)
	}
	return nil
}

// keepAside 把 src 留存为 settings.json.corrupt-<UTC 时间戳>(同一秒内重名时加序号),返回留存的路径。
func (s *fileStore) keepAside(src string) (string, error) {
	base := s.path + ".corrupt-" + s.cfg.now().UTC().Format(corruptTimeLayout)
	for i := 1; i <= 100; i++ {
		name := base
		if i > 1 {
			name = base + "-" + strconv.Itoa(i)
		}
		if _, err := os.Lstat(name); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		return name, cloneFile(src, name)
	}
	return "", errors.New("同名的留存文件过多")
}

// cloneFile 让 dst 成为 src 当前内容的一份(先试硬链接,不支持时复制),原子替换已有的 dst,权限 0600。
func cloneFile(src, dst string) error {
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Link(src, tmp); err != nil {
		if err := copyFile(src, tmp); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := renameOver(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(dst, 0o600)
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// removeStaleTemps 清掉上次异常退出留下的临时文件。持有跨进程锁时调用。
func (s *fileStore) removeStaleTemps() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		stale, _ := filepath.Match(tempPattern, name)
		if !stale {
			stale, _ = filepath.Match(fileName+"*.tmp", name)
		}
		if stale && e.Type().IsRegular() {
			_ = os.Remove(filepath.Join(s.dir, name))
		}
	}
}

// readFile 从同一个打开的文件读出内容与 stat,两者对应同一份文件。
func readFile(path string) ([]byte, os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s 不是普通文件", path)
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, err
	}
	return raw, fi, nil
}

// ---- Store 接口 ------------------------------------------------------------

// Load 返回当前文档的深拷贝。主文件被其他进程改写过时先重新载入。
func (s *fileStore) Load(ctx context.Context) (*Document, error) {
	err := s.syncExternal(ctx)
	s.deliver()
	if err != nil {
		return nil, err
	}
	return deepCopy(s.snap.Load().doc), nil
}

// Update 见文件头说明。
func (s *fileStore) Update(ctx context.Context, fn func(doc *Document) error) (*Document, error) {
	defer s.deliver() // 在释放锁之后投递
	if err := s.lockOp(ctx); err != nil {
		return nil, err
	}
	defer s.unlockOp()
	release, err := lockFile(ctx, s.lockPath)
	if err != nil {
		return nil, err
	}
	defer release()

	s.reloadLocked()
	cur := s.snap.Load()
	work := deepCopy(cur.doc)
	if err := fn(work); err != nil {
		return nil, err
	}
	work.Revision = cur.doc.Revision + 1
	raw, hashes, err := s.prepare(work)
	if err != nil {
		return nil, err
	}
	changed := changedSections(cur.hashes, hashes)
	if len(changed) == 0 {
		return deepCopy(cur.doc), nil
	}
	rotate, err := s.beforeOverwrite(cur)
	if err != nil {
		return nil, err
	}
	fi, err := s.writeMain(raw, rotate)
	if err != nil {
		return nil, err
	}
	s.publish(&snapshot{doc: deepCopy(work), hashes: hashes, stamp: fi}, changed)
	s.enqueue(Change{Revision: work.Revision, Sections: changed})
	return work, nil
}

// errNewerOnDisk 运行中主文件被更新版本的面板改写过,本版本不再写入。
var errNewerOnDisk = model.NewError(model.CodeConflict, "设置文件已被更新版本的面板改写，本版本不能保存设置；请升级面板")

// beforeOverwrite 写入前按主文件的状态决定怎么做,返回是否把当前主文件轮换为 .bak。
// 主文件能用时轮换;不能用时与打开时的处理一致(见文件头)。
func (s *fileStore) beforeOverwrite(cur *snapshot) (rotate bool, err error) {
	var (
		bad   *unusableError
		newer *newerFileError
	)
	switch e := cur.diskErr; {
	case e == nil:
		return true, nil
	case errors.As(e, &newer):
		return false, errNewerOnDisk
	case errors.As(e, &bad):
		kept, err := s.keepAside(s.path)
		if err != nil {
			return false, fmt.Errorf("留存无法使用的设置文件失败：%w", err)
		}
		s.log().Error("unusable settings file kept aside before writing the current settings", "file", s.path, "kept", kept)
		return false, nil
	case errors.Is(e, fs.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("读取设置文件失败：%w", e)
	}
}

// Subscribe 登记变更回调;取消后不再收到新的通知(正在进行的那一次回调可能仍在执行)。
func (s *fileStore) Subscribe(fn func(Change)) (cancel func()) {
	if fn == nil {
		return func() {}
	}
	s.notifyMu.Lock()
	s.nextSub++
	id := s.nextSub
	s.subs = append(s.subs, subscriber{id: id, fn: fn})
	s.notifyMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.notifyMu.Lock()
			s.subs = slices.DeleteFunc(slices.Clone(s.subs), func(x subscriber) bool { return x.id == id })
			s.notifyMu.Unlock()
		})
	}
}

// ---- 外部改写 --------------------------------------------------------------

// checkExternal 主文件被其他进程改写时重新载入并通知。设置模块在后台定时调用。
func (s *fileStore) checkExternal(ctx context.Context) {
	_ = s.syncExternal(ctx)
	s.deliver()
}

// syncExternal 主文件与快照记下的不一致时(持锁)重新载入。只在等锁时因 ctx 返回错误。
func (s *fileStore) syncExternal(ctx context.Context) error {
	fi, err := statFile(s.path)
	if sameDisk(s.snap.Load().stamp, fi, err) {
		return nil
	}
	if err := s.lockOp(ctx); err != nil {
		return err
	}
	defer s.unlockOp()
	s.reloadLocked()
	return nil
}

// reloadLocked 主文件与快照记下的不一致时重新载入,按变化的部分排队通知。持有 op 时调用。
func (s *fileStore) reloadLocked() {
	cur := s.snap.Load()
	fi, err := statFile(s.path)
	if sameDisk(cur.stamp, fi, err) {
		return
	}
	// 不能用的这一份连同原因记进快照,文件再变之前不重复读取、不重复记日志。
	keep := func(stamp os.FileInfo, msg string, err error) {
		s.publish(&snapshot{doc: cur.doc, hashes: cur.hashes, stamp: stamp, diskErr: err}, nil)
		s.log().Error(msg, "file", s.path, "err", err)
	}
	if err != nil {
		keep(nil, "settings file missing or unreadable; keeping the settings in memory", err)
		return
	}
	raw, fi, err := readFile(s.path)
	if err != nil {
		st, _ := statFile(s.path)
		keep(st, "settings file unreadable; keeping the settings in memory", err)
		return
	}
	doc, _, err := decodeDocument(raw, s.path, s.cfg.schema, s.cfg.migrations)
	if err != nil {
		keep(fi, "settings file rewritten with content this version cannot use; keeping the settings in memory", err)
		return
	}
	_, hashes, err := s.prepare(doc)
	if err != nil {
		keep(fi, "settings file rewritten with content this version cannot use; keeping the settings in memory", err)
		return
	}
	changed := changedSections(cur.hashes, hashes)
	// Revision 保持单调:外部写入的版本号不高于当前时接着当前往上数。
	switch {
	case len(changed) > 0 && doc.Revision <= cur.doc.Revision:
		doc.Revision = cur.doc.Revision + 1
	case doc.Revision < cur.doc.Revision:
		doc.Revision = cur.doc.Revision
	}
	s.publish(&snapshot{doc: doc, hashes: hashes, stamp: fi}, changed)
	if len(changed) > 0 {
		s.enqueue(Change{Revision: doc.Revision, Sections: changed})
	}
}

// statFile 取文件的 stat,并让 Windows 上惰性取得的文件标识立即生效(之后比对的就是这一刻的文件)。
func statFile(path string) (os.FileInfo, error) {
	fi, err := os.Stat(path)
	if err == nil {
		os.SameFile(fi, fi)
	}
	return fi, err
}

// sameDisk 报告磁盘上的主文件(fi, err 来自 statFile)是否还是 stamp 记下的那一份。
func sameDisk(stamp, fi os.FileInfo, err error) bool {
	if err != nil {
		return stamp == nil
	}
	return stamp != nil && os.SameFile(stamp, fi) && stamp.Size() == fi.Size() && stamp.ModTime().Equal(fi.ModTime())
}

// ---- 锁与通知 --------------------------------------------------------------

func (s *fileStore) lockOp(ctx context.Context) error {
	select {
	case s.op <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *fileStore) unlockOp() { <-s.op }

// enqueue 排入一次变化。持有 op 时调用,所以队列按 Revision 递增。
func (s *fileStore) enqueue(c Change) {
	s.notifyMu.Lock()
	s.pending = append(s.pending, c)
	s.notifyMu.Unlock()
}

// deliver 在锁外依次投递排队的变化;已有投递者时直接返回,由它送出。
func (s *fileStore) deliver() {
	s.notifyMu.Lock()
	if s.delivering {
		s.notifyMu.Unlock()
		return
	}
	s.delivering = true
	locked := true
	defer func() {
		// 回调里 runtime.Goexit 时走到这里不持锁:先补上锁再复位,剩下的变化由下一次投递送出。
		if !locked {
			s.notifyMu.Lock()
		}
		s.delivering = false
		s.notifyMu.Unlock()
	}()
	for len(s.pending) > 0 {
		c := s.pending[0]
		s.pending = s.pending[1:]
		if len(s.pending) == 0 {
			s.pending = nil
		}
		for _, sub := range s.subs {
			if !s.subscribedLocked(sub.id) {
				continue
			}
			locked = false
			s.notifyMu.Unlock()
			s.call(sub.fn, Change{Revision: c.Revision, Sections: slices.Clone(c.Sections)})
			s.notifyMu.Lock()
			locked = true
		}
	}
}

func (s *fileStore) subscribedLocked(id uint64) bool {
	return slices.ContainsFunc(s.subs, func(x subscriber) bool { return x.id == id })
}

func (s *fileStore) call(fn func(Change), c Change) {
	defer func() {
		if v := recover(); v != nil {
			s.log().Error("settings subscriber panicked", "revision", c.Revision, "panic", v)
		}
	}()
	fn(c)
}
