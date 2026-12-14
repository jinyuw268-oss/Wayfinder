package probe

import (
	"log/slog"
	"time"

	"wayfinder/internal/model"
)

// backgroundLoop 后台定时测速:BackgroundIntervalSec > 0 时每隔这么久以 background 发起一次 all 范围测速,
// 与其他测速共用额度与去重;间隔为 0 时只等设置变化。计时从模块启动、上一轮发起或间隔改变的时刻算起
// (since / interval 为模块启动时的值)。设置还没读到时隔 retryInterval 再试。
func (s *scheduler) backgroundLoop(since time.Time, interval int) {
	defer s.wg.Done()
	for {
		cfg, ok := s.config()
		if ok && cfg.BackgroundIntervalSec != interval {
			interval, since = cfg.BackgroundIntervalSec, s.clk.Now()
		}
		d := time.Duration(-1)
		switch {
		case !ok:
			d = retryInterval
		case interval > 0:
			d = max(since.Add(secs(interval)).Sub(s.clk.Now()), 0)
		}
		fired, alive := s.wait(s.base, d, s.bgKick)
		if !alive {
			return
		}
		if !fired {
			continue // 设置变了:重新计算下一轮的时刻
		}
		if !ok {
			if _, err := s.loadDoc(s.base); err != nil {
				s.noteStoreDown(err)
			} else {
				s.noteStoreUp()
			}
			continue
		}
		since = s.clk.Now()
		s.backgroundRound()
	}
}

// backgroundRound 一轮后台测速;内核未运行、上一轮还没结束或设置读不到时跳过本轮。
func (s *scheduler) backgroundRound() {
	log := slog.Default()
	s.mu.Lock()
	busy := s.bgBatch != nil
	s.mu.Unlock()
	if busy {
		log.Debug("background probe round skipped: previous round still running")
		return
	}
	ctx := s.base
	doc, err := s.loadDoc(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.noteStoreDown(err)
		}
		return
	}
	s.noteStoreUp()
	clash, err := s.kernelReady(ctx)
	if err != nil {
		log.Debug("background probe round skipped", "code", codeOf(err))
		return
	}
	targets, ids, err := s.resolve(ctx, doc, clash, model.ProbeRequest{Scope: model.ProbeAll})
	if err != nil {
		log.Debug("background probe round skipped", "code", codeOf(err))
		return
	}
	if _, err := s.enqueueBatch(targets, ids, tierBackground, true); err != nil {
		log.Debug("background probe round skipped", "code", codeOf(err))
	}
}
