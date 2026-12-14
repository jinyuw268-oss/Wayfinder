package settings

// 深拷贝(存储实现的一部分)。
//
// Load 很频繁,文档里内联订阅内容可达数 MB,所以不用 JSON 往返,而用按类型缓存的反射拷贝:
//   - 字符串不可变,直接共享;布尔、数值等标量按值复制;
//   - 切片、map、指针、接口一律新建后逐项拷贝(json.RawMessage 是 []byte,字节同样真拷贝);
//   - 含未导出字段的结构体(如 time.Time)整体按值复制,不深入其内部;
//   - map 的键按值复用,只深拷贝值;通道、函数按引用共享(设置文档里不会出现)。
//
// 每个类型的拷贝函数只生成一次并缓存;递归类型先放一个转发函数占位,生成完再替换。

import (
	"reflect"
	"sync"
)

// copyFunc 把 src 深拷贝到 dst;dst 可写,类型与 src 相同。
type copyFunc func(dst, src reflect.Value)

var copierCache sync.Map // reflect.Type → copyFunc

// deepCopy 返回 v 的深拷贝。
func deepCopy[T any](v T) T {
	var out T
	copierFor(reflect.TypeFor[T]())(reflect.ValueOf(&out).Elem(), reflect.ValueOf(&v).Elem())
	return out
}

func copierFor(t reflect.Type) copyFunc {
	if fn, ok := copierCache.Load(t); ok {
		return fn.(copyFunc)
	}
	// 先登记一个等待真正实现的转发函数,递归类型在生成过程中引用自己时拿到的就是它。
	var (
		wg sync.WaitGroup
		fn copyFunc
	)
	wg.Add(1)
	got, loaded := copierCache.LoadOrStore(t, copyFunc(func(dst, src reflect.Value) {
		wg.Wait()
		fn(dst, src)
	}))
	if loaded {
		return got.(copyFunc)
	}
	fn = buildCopier(t)
	wg.Done()
	copierCache.Store(t, fn)
	return fn
}

// needsDeepCopy 报告 t 的值里是否含有需要新建的引用(切片、map、指针、接口)。
func needsDeepCopy(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Slice, reflect.Map, reflect.Pointer, reflect.Interface:
		return true
	case reflect.Array:
		return t.Len() > 0 && needsDeepCopy(t.Elem())
	case reflect.Struct:
		if hasUnexportedField(t) {
			return false
		}
		for i := range t.NumField() {
			if needsDeepCopy(t.Field(i).Type) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func hasUnexportedField(t reflect.Type) bool {
	for i := range t.NumField() {
		if !t.Field(i).IsExported() {
			return true
		}
	}
	return false
}

func copyByValue(dst, src reflect.Value) { dst.Set(src) }

func buildCopier(t reflect.Type) copyFunc {
	if !needsDeepCopy(t) {
		return copyByValue
	}
	switch t.Kind() {
	case reflect.Pointer:
		et := t.Elem()
		elem := copierFor(et)
		return func(dst, src reflect.Value) {
			if src.IsNil() {
				dst.SetZero()
				return
			}
			p := reflect.New(et)
			elem(p.Elem(), src.Elem())
			dst.Set(p)
		}
	case reflect.Slice:
		if !needsDeepCopy(t.Elem()) {
			return func(dst, src reflect.Value) {
				if src.IsNil() {
					dst.SetZero()
					return
				}
				s := reflect.MakeSlice(t, src.Len(), src.Len())
				reflect.Copy(s, src)
				dst.Set(s)
			}
		}
		elem := copierFor(t.Elem())
		return func(dst, src reflect.Value) {
			if src.IsNil() {
				dst.SetZero()
				return
			}
			n := src.Len()
			s := reflect.MakeSlice(t, n, n)
			for i := range n {
				elem(s.Index(i), src.Index(i))
			}
			dst.Set(s)
		}
	case reflect.Array:
		elem := copierFor(t.Elem())
		return func(dst, src reflect.Value) {
			for i := range src.Len() {
				elem(dst.Index(i), src.Index(i))
			}
		}
	case reflect.Map:
		vt := t.Elem()
		deep := needsDeepCopy(vt)
		elem := copierFor(vt)
		return func(dst, src reflect.Value) {
			if src.IsNil() {
				dst.SetZero()
				return
			}
			m := reflect.MakeMapWithSize(t, src.Len())
			it := src.MapRange()
			for it.Next() {
				v := it.Value()
				if deep {
					c := reflect.New(vt).Elem()
					elem(c, v)
					v = c
				}
				m.SetMapIndex(it.Key(), v)
			}
			dst.Set(m)
		}
	case reflect.Interface:
		return func(dst, src reflect.Value) {
			if src.IsNil() {
				dst.SetZero()
				return
			}
			v := src.Elem()
			c := reflect.New(v.Type()).Elem()
			copierFor(v.Type())(c, v)
			dst.Set(c)
		}
	case reflect.Struct:
		type field struct {
			index int
			copy  copyFunc
		}
		var fields []field
		for i := range t.NumField() {
			if ft := t.Field(i).Type; needsDeepCopy(ft) {
				fields = append(fields, field{i, copierFor(ft)})
			}
		}
		return func(dst, src reflect.Value) {
			dst.Set(src) // 先整体按值复制,再把含引用的字段换成新拷贝
			for _, f := range fields {
				f.copy(dst.Field(f.index), src.Field(f.index))
			}
		}
	default:
		return copyByValue
	}
}
