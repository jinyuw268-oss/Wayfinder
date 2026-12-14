package settings

import "time"

// 改名覆盖（主文件、备份）用 renameOver，见 rename_*.go。
//
// Windows 上目标文件正被打开的那一刻，改名覆盖会被拒绝：os.SameFile 取文件标识时会把文件独占打开一瞬间
// （statFile 在 op 锁外调用它），读文件时也没有共享删除（readFile 与别的进程都是这样）。这类拒绝很快就会过去，
// 所以 Windows 上遇到时等一下再试。Linux 上 rename(2) 不受已打开的文件影响，renameOver 就是 os.Rename。

const (
	// renameFirstWait 第一次重试前的等待，之后每次加倍，到 renameMaxWait 为止。
	renameFirstWait = time.Millisecond
	// renameMaxWait 单次等待的上限。打开文件的一方往往在不停地开关，多试几次比久等一次更容易碰上空档。
	renameMaxWait = 16 * time.Millisecond
	// renameWaitLimit 累计等待的上限。
	renameWaitLimit = 2 * time.Second
)

// retryRename 调 rename(oldpath, newpath)，返回的错误被 busy 判为暂时性时等一下再试：等待从 renameFirstWait 起
// 每次加倍、单次不超过 renameMaxWait，下一次等待会让累计超过 renameWaitLimit 时不再等。成功返回 nil；
// 别的错误立即原样返回；到上限仍是暂时性错误时原样返回最后一次的错误。
func retryRename(oldpath, newpath string, rename func(oldpath, newpath string) error, busy func(error) bool, sleep func(time.Duration)) error {
	var waited time.Duration
	wait := renameFirstWait
	for {
		err := rename(oldpath, newpath)
		if err == nil || !busy(err) || waited+wait > renameWaitLimit {
			return err
		}
		sleep(wait)
		waited += wait
		wait = min(2*wait, renameMaxWait)
	}
}
