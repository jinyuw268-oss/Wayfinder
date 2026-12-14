package kconfig

import (
	"context"
	"slices"
	"sync"
)

// File 生成的配置引用的一个本地文件(如本地规则集):配置里只写它的路径,内容随节点等运行数据变化。
// 内核管理在检查配置、启动内核与热替换出站之前写出它;内核按文件变化重新加载,内容变了也不必重新部署。
type File struct {
	// Path 绝对路径,与配置里引用的写法相同(取生成器的运行目录)。
	Path    string
	Content []byte
}

// FileProducer 产出配置引用的本地文件。与配置分段用同一份输入(同一份节点快照),配置与文件才对得上;
// 同样的输入给出同样的文件。在功能包的 init() 里经 RegisterFiles 登记。
type FileProducer interface {
	Name() string
	Files(ctx context.Context, in *Input) ([]File, error)
}

var (
	fileMu        sync.Mutex
	fileProducers []FileProducer
)

// RegisterFiles 登记一个文件产出方;名字重复时 panic。
func RegisterFiles(p FileProducer) {
	fileMu.Lock()
	defer fileMu.Unlock()
	if slices.ContainsFunc(fileProducers, func(q FileProducer) bool { return q.Name() == p.Name() }) {
		panic("kconfig: duplicate file producer " + p.Name())
	}
	fileProducers = append(fileProducers, p)
}

// FileProducers 已登记的文件产出方,按登记顺序。
func FileProducers() []FileProducer {
	fileMu.Lock()
	defer fileMu.Unlock()
	return slices.Clone(fileProducers)
}
