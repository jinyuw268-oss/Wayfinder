package settings

import (
	"context"
	"errors"
	"sync"

	"wayfinder/internal/model"
)

// Store 设置存储接口(本包的 store_file.go 实现,各功能包只经它读写)。
//
// 实现须保证:
//   - Load 返回当前文档的深拷贝,调用方改它不影响存储;
//   - Update 串行执行:把当前文档的深拷贝交给 fn 修改,fn 返回 nil 才原子落盘(先写临时文件再改名),
//     Revision 加一,随后按变化的部分通知订阅者;fn 返回错误时什么都不改并原样返回该错误;
//   - 通知在 Update 返回之前或之后异步发出均可,但同一订阅者收到的 Revision 单调递增;
//   - 落盘文件权限 0600,含敏感值。
type Store interface {
	Load(ctx context.Context) (*Document, error)
	Update(ctx context.Context, fn func(doc *Document) error) (*Document, error)
	// Subscribe 登记变更回调,返回取消函数。回调不得阻塞;耗时处理请自行转到 goroutine。
	Subscribe(fn func(Change)) (cancel func())
}

// Change 一次成功写入的变更摘要。
type Change struct {
	Revision int64
	Sections []Section
}

// Has 报告这次变更是否涉及某个部分。
func (c Change) Has(s Section) bool {
	for _, x := range c.Sections {
		if x == s {
			return true
		}
	}
	return false
}

// ErrNotFound 供存储实现与各功能包表示「对象不存在」时使用,接口层映射为 not_found。
var ErrNotFound = errors.New("settings: not found")

// Opener 按数据目录打开存储。
type Opener func(dataDir string) (Store, error)

var (
	openerMu sync.Mutex
	opener   Opener
)

// RegisterOpener 由存储实现在 init() 里登记;重复登记会 panic。
func RegisterOpener(fn Opener) {
	openerMu.Lock()
	defer openerMu.Unlock()
	if opener != nil {
		panic("settings: opener registered twice")
	}
	opener = fn
}

// Open 打开数据目录下的设置存储。面板服务的设置模块与命令行子命令(重置密码、导入旧数据)都经它取存储;
// 同一进程内对同一目录只应打开一次。存储实现未登记时返回 unavailable。
func Open(dataDir string) (Store, error) {
	openerMu.Lock()
	fn := opener
	openerMu.Unlock()
	if fn == nil {
		return nil, model.NewError(model.CodeUnavailable, "设置存储未就绪")
	}
	return fn(dataDir)
}
