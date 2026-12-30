package strictproxy

import (
	"context"
	"os"

	"wayfinder/internal/ports"
	"wayfinder/internal/strictpolicy/domainreview"
)

func init() {
	ports.RegisterCommand(ports.Command{
		Name: "strict-domain-review", Summary: "管理本地候选域名清单及离线对照，不挂载 DNS",
		Run: func(ctx context.Context, _ *ports.Env, args []string) error {
			return domainreview.Run(ctx, args, os.Stdin, os.Stdout)
		},
	})
}
