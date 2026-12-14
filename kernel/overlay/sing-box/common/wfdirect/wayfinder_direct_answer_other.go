//go:build !linux

package wfdirect

import (
	"net/netip"

	E "github.com/sagernet/sing/common/exceptions"
)

// 放行集是 nftables 集合,只有 Linux 上有。

type answerSets struct{}

func openAnswerSets(netns string, passMark uint32) (*answerSets, error) {
	return nil, E.New("direct answer sets need nftables (Linux only)")
}

// 清空放行集的 SIGUSR1 也只在 Linux 上登记。
func (m *Manager) watchFlush() (stop func()) { return func() {} }

func (s *answerSets) add([]Element) error       { return nil }
func (s *answerSets) remove([]netip.Addr) error { return nil }
func (s *answerSets) list() ([]Element, error)  { return nil, nil }
func (s *answerSets) destroy() error            { return nil }
