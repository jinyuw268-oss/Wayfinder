// http_probe:测速请求的发法与延迟换算,由补丁 0040 的 urlTest 调用。
// 只读应答头、不跟随重定向(客户端已设);HEAD 遇 405 / 501 时在同一超时内改用 GET 再试一次,其余状态码(含 403 / 404)
// 与错误不回退。成功但不足 1 毫秒的记为 1 毫秒,免得 0 被当成不可用。

package urltest

import (
	"context"
	"math"
	"net/http"
	"time"
)

// wayfinderProbeRequest 用给定的客户端对 link 发一次测速请求,返回状态码。
func wayfinderProbeRequest(ctx context.Context, client *http.Client, link string) (int, error) {
	status, err := wayfinderDoRequest(ctx, client, http.MethodHead, link)
	if err != nil {
		return 0, err
	}
	if status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented {
		return wayfinderDoRequest(ctx, client, http.MethodGet, link)
	}
	return status, nil
}

func wayfinderDoRequest(ctx context.Context, client *http.Client, method, link string) (int, error) {
	request, err := http.NewRequestWithContext(ctx, method, link, nil)
	if err != nil {
		return 0, err
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	response.Body.Close()
	return response.StatusCode, nil
}

// wayfinderProbeDelay 把一次成功测速的耗时换算成毫秒延迟,下限 1、上限 uint16。
func wayfinderProbeDelay(elapsed time.Duration) uint16 {
	milliseconds := elapsed / time.Millisecond
	switch {
	case milliseconds < 1:
		return 1
	case milliseconds > math.MaxUint16:
		return math.MaxUint16
	default:
		return uint16(milliseconds)
	}
}
