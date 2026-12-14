package wfdirect

import (
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// 面板清空放行集的约定:给内核进程发 SIGUSR1。内核收到后清空 direct_answer4 / direct_answer6,并删掉存档,
// 下次启动不会再恢复清空之前的地址。SIGHUP 仍是上游的重新加载配置,这里不碰。

// watchFlush 在放行集建好之后登记 SIGUSR1,返回撤销登记的函数。只有真正启动了的内核才会走到这里,
// check 只建入站、不启动,不会登记。
func (m *Manager) watchFlush() (stop func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGUSR1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-signals:
				m.flush()
			case <-done:
				return
			}
		}
	}()
	return func() {
		signal.Stop(signals)
		close(done)
	}
}

// flush 在锁内清空两个放行集并删掉存档。
func (m *Manager) flush() {
	m.access.Lock()
	defer m.access.Unlock()
	if m.sets == nil || m.closed {
		return
	}
	err := m.sets.flush()
	if m.config.StatePath != "" {
		if removeErr := os.Remove(m.config.StatePath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}
	if err != nil {
		m.logger.Warn("direct answer: clear on SIGUSR1: ", err)
		return
	}
	m.logger.Info("direct answer: cleared the pass sets on SIGUSR1")
}

// flush 清空两个集合,集合本身留着。
func (s *answerSets) flush() error {
	s.conn.FlushSet(s.set4)
	s.conn.FlushSet(s.set6)
	return s.conn.Flush()
}
