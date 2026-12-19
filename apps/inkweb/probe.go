package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// probeSiteReachable 轻量探测目标网址是否网络可达（仅检查 DNS/TCP/TLS 与首包响应，
// 收到任意 HTTP 状态码即视为可达，不阻塞正常网页加载）。
// 若父 context 被取消（用户已切站或退出），返回 (true, "") 避免弹出过期报错。
func probeSiteReachable(ctx context.Context, rawURL string) (bool, string) {
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout: 4 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   4 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		DisableKeepAlives:     true,
	}
	defer tr.CloseIdleConnections()
	return probeSiteReachableWithTransport(ctx, rawURL, tr)
}

func probeSiteReachableWithTransport(ctx context.Context, rawURL string, rt http.RoundTripper) (bool, string) {
	probeCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	if _, err := http.NewRequestWithContext(probeCtx, http.MethodHead, rawURL, nil); err != nil {
		return false, "网址格式无效，请检查后重试。"
	}

	client := &http.Client{
		Transport: rt,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	do := func(method string, ranged bool) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(probeCtx, method, rawURL, nil)
		req.Header.Set("User-Agent", desktopUAStr)
		if ranged {
			// Ask for a single byte so we don't pull a whole page on a ranged retry.
			req.Header.Set("Range", "bytes=0-0")
		}
		resp, err := client.Do(req)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return resp, err
	}

	resp, err := do(http.MethodHead, false)
	if resp != nil || err == nil {
		return true, ""
	}
	if ctx.Err() != nil {
		return true, ""
	}
	// Some servers or WAFs drop HEAD connections (bare EOF / connection reset) even though
	// ordinary GET pages load fine in Chromium. Retry once with a ranged GET before
	// declaring the site unreachable, and if both attempts were only torn down at the
	// protocol level (no timeout, no DNS/TLS/refused error) stay conservative: no alert.
	if probeCtx.Err() == nil && isProbeProtocolNoise(err) {
		resp, err = do(http.MethodGet, true)
		if resp != nil || err == nil {
			return true, ""
		}
		if ctx.Err() != nil {
			return true, ""
		}
		if isProbeProtocolNoise(err) {
			return true, ""
		}
	}
	return false, classifyProbeError(err)
}

// isProbeProtocolNoise reports errors where the peer accepted the connection (TCP/TLS
// succeeded) but the response was torn down without an HTTP status. These are unreliable
// signals for reachability because they depend on the request method.
func isProbeProtocolNoise(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "connection reset") ||
		strings.Contains(low, "broken pipe") ||
		strings.Contains(low, "unexpected eof") ||
		strings.Contains(low, "server closed") ||
		strings.HasSuffix(low, "eof")
}

func classifyProbeError(err error) string {
	if err == nil {
		return ""
	}
	low := strings.ToLower(err.Error())

	if strings.Contains(low, "network is unreachable") ||
		strings.Contains(low, "no route to host") ||
		strings.Contains(low, "network is down") {
		return "当前未连接 Wi-Fi 或网络不可达，请先检查 Kindle 的 Wi-Fi 连接。"
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) || strings.Contains(low, "no such host") {
		if dnsErr != nil && dnsErr.IsTimeout {
			return "域名解析超时，请检查 Wi-Fi 或网络代理设置。"
		}
		return "无法解析该域名，请检查网址拼写或当前 Wi-Fi 网络。"
	}

	if strings.Contains(low, "connection refused") {
		return "目标服务器拒绝连接；若是局域网地址，请确认对应服务已启动。"
	}

	if strings.Contains(low, "x509:") ||
		strings.Contains(low, "tls:") ||
		strings.Contains(low, "certificate") ||
		strings.Contains(low, "handshake") {
		return "HTTPS 安全握手失败，该站点的证书或加密协议可能不被 Kindle 支持。"
	}

	if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) || strings.Contains(low, "timeout") {
		return "连接超时（6 秒内无响应），该站点在当前网络环境下可能无法直接访问。"
	}

	return "网络连接失败，请确认该站点在当前网络下可正常访问。"
}
