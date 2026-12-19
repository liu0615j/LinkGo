package configimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// DefaultFetchTimeout 是订阅抓取的默认超时。
	DefaultFetchTimeout = 15 * time.Second
	// DefaultMaxSubscriptionBytes 是订阅内容大小上限（10 MB）。
	DefaultMaxSubscriptionBytes = 10 << 20
	// DefaultUserAgent 是抓取订阅时发送的 UA。
	// 部分订阅服务会按 UA 返回不同格式；这里表明自己是通用客户端，
	// 返回 base64 列表或 Clash YAML 都能被 ParseContent 识别。
	DefaultUserAgent = "LinkGo/0.1"
)

// Fetcher 负责抓取订阅链接。Client 可注入，便于测试或走已有代理。
// Client 为 nil 时走默认选路：环境变量代理优先，其次 Windows
// 系统代理（注册表现行值），都没有则直连；经代理连接层失败时
// 自动回退直连一次（见 sysproxy.go）。
type Fetcher struct {
	// Client 非 nil 时原样使用（调用方自带选路，不再叠加系统代理
	// 与回退逻辑）；为 nil 时使用默认选路。
	Client *http.Client
	// systemProxy / getenv 是测试注入点（假系统代理/假环境变量），
	// 生产为 nil 时读真实注册表/环境变量。
	systemProxy func() systemProxyState
	getenv      func(string) string
	// Timeout 为 0 时使用 DefaultFetchTimeout。
	Timeout time.Duration
	// UserAgent 为空时使用 DefaultUserAgent。
	UserAgent string
	// MaxBytes 为 0 时使用 DefaultMaxSubscriptionBytes。
	MaxBytes int64
}

// FetchSubscription 用默认设置抓取订阅链接并解析。
func FetchSubscription(ctx context.Context, subscriptionURL string) (*Profile, error) {
	return (&Fetcher{}).FetchSubscription(ctx, subscriptionURL)
}

// FetchSubscription 抓取订阅链接，自动识别返回内容格式并解析成 Profile。
// Profile.Source 为 subscription，DetectedFormat 记录内容实际格式。
func (f *Fetcher) FetchSubscription(ctx context.Context, subscriptionURL string) (*Profile, error) {
	subscriptionURL = strings.TrimSpace(subscriptionURL)
	parsed, err := url.Parse(subscriptionURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("订阅链接格式不对，应以 http:// 或 https:// 开头")
	}

	timeout := f.Timeout
	if timeout <= 0 {
		timeout = DefaultFetchTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, subscriptionURL, nil)
	if err != nil {
		// 不带 err 原文：url 解析错误可能回显完整订阅链接（含 token）。
		return nil, fmt.Errorf("订阅链接格式不对，应以 http:// 或 https:// 开头")
	}
	ua := f.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")

	resp, err := f.doFetch(ctx, req, timeout)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("抓取订阅超时（%s 内没响应），请检查网络或链接是否正确", timeout)
		}
		var netErr net.Error
		if isTimeout(err, &netErr) {
			return nil, fmt.Errorf("抓取订阅超时，请检查网络或链接是否正确")
		}
		return nil, fmt.Errorf("抓取订阅失败，请检查网络和链接：%v", unwrapURLError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("订阅服务器返回了错误状态 %d，链接可能已过期或填错了", resp.StatusCode)
	}

	maxBytes := f.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxSubscriptionBytes
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("抓取订阅超时（%s 内没下完），请检查网络", timeout)
		}
		return nil, fmt.Errorf("读取订阅内容失败：%v", err)
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("订阅内容太大了（超过 %d MB），不像是正常的订阅", maxBytes>>20)
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, fmt.Errorf("订阅服务器返回了空内容，链接可能已过期")
	}

	name := profileNameFromHeaders(resp.Header)
	if name == "" {
		name = parsed.Hostname()
	}
	profile, err := ParseContent(name, body)
	if err != nil {
		return nil, fmt.Errorf("订阅内容解析失败：%w", err)
	}
	// ParseContent 已填好 DetectedFormat（内容实际格式），这里只改来源。
	profile.Source = SourceSubscription
	profile.SourceURL = subscriptionURL
	profile.Subscription = parseSubscriptionUserinfo(resp.Header.Get("Subscription-Userinfo"))
	return profile, nil
}

// profileNameFromHeaders 读取部分订阅服务返回的 Profile-Title 头
// （格式为 base64:xxxx 或明文），没有则返回空。
func profileNameFromHeaders(header http.Header) string {
	title := strings.TrimSpace(header.Get("Profile-Title"))
	if title == "" {
		return ""
	}
	if strings.HasPrefix(title, "base64:") {
		decoded, err := decodeBase64Loose(strings.TrimPrefix(title, "base64:"))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(decoded))
	}
	return title
}

func isTimeout(err error, target *net.Error) bool {
	for err != nil {
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			*target = netErr
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// unwrapURLError 去掉 *url.Error 的包装，避免报错里带出完整订阅链接
// （链接里可能含用户自己的 token，不应出现在日志/界面上）。
func unwrapURLError(err error) error {
	if urlErr, ok := err.(*url.Error); ok && urlErr.Err != nil {
		return urlErr.Err
	}
	return err
}

// doFetch 执行抓取请求。注入 Client 时原样单次执行；默认选路时
// 按 环境变量代理 > Windows 系统代理 > 直连 选第一跳，经代理的
// 第一次尝试在连接层失败（请求未送达订阅服务器）则回退直连一次。
func (f *Fetcher) doFetch(ctx context.Context, req *http.Request, timeout time.Duration) (*http.Response, error) {
	if f.Client != nil {
		return f.Client.Do(req)
	}
	proxyURL := f.selectProxy(req.URL)
	if proxyURL == nil {
		return (&http.Client{Transport: fetchTransport(nil)}).Do(req)
	}

	// 给直连回退留时间：经代理第一次尝试最多用 timeout-5s
	// （timeout 太短时不预留，第一次尝试用满）。
	attemptTimeout := timeout
	if timeout >= 10*time.Second {
		attemptTimeout = timeout - 5*time.Second
	}
	attemptCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
	resp, err := (&http.Client{Transport: fetchTransport(proxyURL)}).Do(req.Clone(attemptCtx))
	attemptTimedOut := attemptCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil
	cancel()
	if err == nil {
		return resp, nil
	}
	if ctx.Err() != nil || (!attemptTimedOut && !isConnectionLayerError(err)) {
		return nil, err
	}
	// 连接层失败且请求未送达：系统代理可能指向失效地址，
	// 回退直连再试一次（剩余时间由外层 ctx 控制）。
	return (&http.Client{Transport: fetchTransport(nil)}).Do(req.Clone(ctx))
}

// selectProxy 按 环境变量 > Windows 系统代理 的顺序选代理，
// 都没有（或 PAC-only、NO_PROXY 豁免）返回 nil 表示直连。
func (f *Fetcher) selectProxy(target *url.URL) *url.URL {
	getenv := f.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if envProxySet(getenv, target.Scheme) {
		if noProxyMatch(getenv, target.Hostname()) {
			return nil
		}
		name := "HTTP_PROXY"
		if strings.EqualFold(target.Scheme, "https") {
			name = "HTTPS_PROXY"
		}
		value := strings.TrimSpace(getenv(name))
		if value == "" {
			value = strings.TrimSpace(getenv(strings.ToLower(name)))
		}
		if u := parseProxyAddr(value, "http"); u != nil {
			return u
		}
		// 环境变量写了但解析不出可用代理：如实直连，
		// 不再叠加系统代理（环境变量优先的含义）。
		return nil
	}
	read := f.systemProxy
	if read == nil {
		read = readSystemProxy
	}
	st := read()
	if !st.enabled {
		// 没开固定代理（含 PAC-only）：直连，不假装解析了 PAC。
		return nil
	}
	return parseWindowsProxyServer(st.server, target.Scheme)
}

// noProxyMatch 做 NO_PROXY/no_proxy 的基本匹配：逗号分隔的域名
// 后缀（example.com 或 .example.com）、* 全豁免。端口部分忽略。
func noProxyMatch(getenv func(string) string, host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		for _, entry := range strings.Split(getenv(name), ",") {
			entry = strings.ToLower(strings.TrimSpace(entry))
			if entry == "" {
				continue
			}
			if entry == "*" {
				return true
			}
			if h, _, err := net.SplitHostPort(entry); err == nil {
				entry = h
			}
			entry = strings.TrimPrefix(entry, ".")
			if host == entry || strings.HasSuffix(host, "."+entry) {
				return true
			}
		}
	}
	return false
}

// fetchTransport 克隆默认 Transport 并固定选路：proxyURL 非 nil 时
// 全部经该代理，nil 时直连（显式关掉环境变量代理，避免回退直连
// 时又被环境变量带回代理）。拨号/TLS 握手超时收紧到 5s，
// 死代理不至于把总超时吃光、没时间回退。
func fetchTransport(proxyURL *url.URL) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if proxyURL != nil {
		tr.Proxy = http.ProxyURL(proxyURL)
	} else {
		tr.Proxy = nil
	}
	tr.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = 5 * time.Second
	return tr
}

// isConnectionLayerError 判断错误是否发生在连接层（请求还没送达
// 订阅服务器）：连不上代理、代理拒绝 CONNECT、DNS 失败、连接被
// 拒/重置/超时等。这类错误回退直连重试是安全的；证书错误、
// 上下文取消等不回退（直连大概率同样失败或用户已取消）。
func isConnectionLayerError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	inner := unwrapURLError(err)
	var dnsErr *net.DNSError
	if errors.As(inner, &dnsErr) {
		return true
	}
	var opErr *net.OpError
	if errors.As(inner, &opErr) && opErr.Op == "dial" {
		return true
	}
	for _, errno := range []error{
		syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ETIMEDOUT,
		syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.EPIPE,
	} {
		if errors.Is(inner, errno) {
			return true
		}
	}
	if errors.Is(inner, io.EOF) || errors.Is(inner, io.ErrUnexpectedEOF) {
		return true
	}
	// Go 代理 CONNECT 阶段的错误带 "proxyconnect" 前缀，
	// 此时请求还没送达订阅服务器。
	if strings.Contains(inner.Error(), "proxyconnect") {
		return true
	}
	var netErr net.Error
	if errors.As(inner, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

// parseSubscriptionUserinfo 解析 "upload=..; download=..; total=..; expire=.."
// 响应头。没有/解析不出任何字段返回 nil，界面就不显示流量行。
func parseSubscriptionUserinfo(v string) *SubscriptionInfo {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	info := &SubscriptionInfo{}
	found := false
	for _, part := range strings.Split(v, ";") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(kv[1]), 10, 64)
		if err != nil || n < 0 {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(kv[0])) {
		case "upload":
			info.Upload, found = n, true
		case "download":
			info.Download, found = n, true
		case "total":
			info.Total, found = n, true
		case "expire":
			info.Expire, found = n, true
		}
	}
	if !found {
		return nil
	}
	return info
}
