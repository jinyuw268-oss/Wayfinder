//go:build linux

package tun

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/sagernet/nftables"
	"github.com/sagernet/nftables/expr"
	E "github.com/sagernet/sing/common/exceptions"
)

// 首包预匹配要用 nft 的 queue 表达式(内核的 nft_queue,CONFIG_NFT_QUEUE)。NFQUEUE 监听靠的是另一个模块
// (nfnetlink_queue),它能起来不代表 queue 表达式可用;缺 queue 表达式时带预匹配的整批 auto_redirect 规则都会被
// 内核拒绝。所以启用预匹配之前先单独试一次,不行就只关掉预匹配,其余规则照常建立。

// wayfinderNFTQueueProbe 在当前网络命名空间里试一次 queue 表达式;返回 nil 表示可用。测试可替换。
var wayfinderNFTQueueProbe = wayfinderProbeNFTQueue

// wayfinderNFTQueueUsable 在 tun 所在的网络命名空间里探测 queue 表达式。不可用时记一条警告并返回 false,
// 调用方据此不启用首包预匹配(补丁 0140-nfqueue-probe 接在 Start 里)。
func (r *autoRedirect) wayfinderNFTQueueUsable() bool {
	queue := r.effectiveNFQueue()
	err := runInNetworkNamespace(r.tunOptions.NetNs, func() error {
		return wayfinderNFTQueueProbe(queue)
	})
	if err != nil {
		r.logger.Warn("nft queue expression not available, pre-match disabled (missing nft_queue kernel module?): ", err)
		return false
	}
	return true
}

func wayfinderProbeNFTQueue(queue uint16) error {
	nft, err := nftables.New()
	if err != nil {
		return E.Cause(err, "create nftables connection")
	}
	defer nft.CloseLasting()
	return wayfinderNFTQueueProbeBatch(nft, wayfinderNFTQueueProbeTableName(), queue)
}

// wayfinderNFTQueueProbeBatch 把「建临时表、建普通链、加一条 queue 规则、删表」放进同一个批次提交。
// 内核按事务处理整个批次:全部通过时表在批次末尾已被删掉;任何一步被拒时整批回滚,临时表根本不会出现。
// 链不挂 hook,规则不会碰到任何流量。queue 参数与预匹配规则相同(队列号、bypass)。
func wayfinderNFTQueueProbeBatch(nft *nftables.Conn, tableName string, queue uint16) error {
	table := nft.AddTable(&nftables.Table{
		Name:   tableName,
		Family: nftables.TableFamilyINet,
	})
	chain := nft.AddChain(&nftables.Chain{
		Name:  "probe",
		Table: table,
	})
	nft.AddRule(&nftables.Rule{
		Table: table,
		Chain: chain,
		Exprs: []expr.Any{
			&expr.Queue{Num: queue, Flag: expr.QueueFlagBypass},
		},
	})
	nft.DelTable(table)
	return nft.Flush()
}

// wayfinderNFTQueueProbeTableName 临时表名带随机后缀,不会和已有的表或同时进行的探测撞名。
func wayfinderNFTQueueProbeTableName() string {
	var suffix [6]byte
	_, _ = rand.Read(suffix[:])
	return "wayfinder_probe_" + hex.EncodeToString(suffix[:])
}
