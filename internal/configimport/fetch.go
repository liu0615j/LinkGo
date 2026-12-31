package configimport

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultFetchTimeout 是订阅抓取的总超时。导入第二条订阅时，
	// 系统代理可能已经指向链行自己，第一条路走不通还要换路重试；
	// 15 秒太短，慢订阅或一条路卡住就会误报超时。给满一分钟，
	// 面板导入请求也要等得比这个久（见 panel.html 的 90 秒）。
	DefaultFetchTimeout = 60 * time.Second
	// DefaultMaxSubscriptionBytes 是订阅内容大小上限（10 MB）。
	DefaultMaxSubscriptionBytes = 10 << 20
	// DefaultUserAgent 是抓取订阅时发送的 UA。
	// edgetunnel、CF-Workers-SUB 等现成订阅项目会按 UA 选格式：
	// 不认识的客户端可能拿到网页或转换后的其它格式，v2rayN 则
	// 通常返回本地生成的 base64 / 节点链接列表。链行能解析这种
	// 通用格式，所以明示兼容 v2rayN 的订阅格式；仍保留 LinkGo
	// 名字，不冒充其它客户端的完整身份。
	DefaultUserAgent = "LinkGo/0.1 (v2rayN compatible)"
)

// Fetcher 负责抓取订阅链接。Client 可注入，便于测试或走已有代理。
// Client 为 nil 时走默认多路选路：环境变量代理优先，其次 Windows
// 系统代理（注册表现行值），再直连；一条路超时、连不上、返回
// 代理类错误或坏内容时，自动换下一条路重试（见 sysproxy.go）。
//
// 连接链行后系统代理会指向链行自己。此时再导入第二条订阅若先
// 经自己出去，节点到不了订阅服务器就会一直卡到超时——2026-12-31
// 真机回报「只能导入一个链接，再导提示超时」。所以自己这条路
// 永远排最后：先走连接前的原系统代理，再直连，最后才经自己。
type Fetcher struct {
	// Client 非 nil 时原样使用（调用方自带选路，不再叠加系统代理
	// 与换路逻辑）；为 nil 时使用默认选路。
	Client *http.Client
	// SelfProxyAddr 是链行自己的本地代理地址（如 127.0.0.1:18080）。
	// 环境变量/系统代理正指向它时，它只作最后一条路，不先走。
	SelfProxyAddr string
	// SelfProxyRunning 表示链行引擎正在运行、SelfProxyAddr 真能用。
	// 系统代理没指向自己时，也把它作最后一条兜底路；没运行时
	// 不加，避免把订阅链接发给恰好占了同一端口的别的程序。
	SelfProxyRunning bool
	// OriginalProxyServer 是连接链行之前 Windows 系统代理的
	// ProxyServer 原文。当前代理指向链行自己时先走这条原路，
	// 也就是第一条订阅导入成功时走的那条路。
	OriginalProxyServer string
	// systemProxy / getenv 是测试注入点（假系统代理/假环境变量），
	// 生产为 nil 时读真实注册表/环境变量。
	systemProxy func() systemProxyState
	getenv      func(string) string
	// Timeout 为 0 时使用 DefaultFetchTimeout。这是所有路加起来的
	// 总超时，每条路按权重分一份，一条卡住不会吃光全部时间。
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

	maxBytes := f.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxSubscriptionBytes
	}

	// 注入 Client 时调用方自带选路，只走这一条，不叠加换路。
	if f.Client != nil {
		profile, attemptErr := f.fetchOnce(ctx, req, f.Client, timeout, maxBytes, parsed, subscriptionURL)
		if attemptErr != nil {
			return nil, finalFetchError(attemptErr, timeout, false)
		}
		return profile, nil
	}

	routes := f.fetchRoutes(parsed)
	deadline := time.Now().Add(timeout)
	remainingWeight := 0
	for _, route := range routes {
		remainingWeight += route.weight
	}
	var lastErr *fetchAttemptError
	attempts := 0
	for i, route := range routes {
		if ctx.Err() != nil {
			break
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		// 每条路按权重分剩余时间：原代理/外部代理 3、直连 2、
		// 链行自己 1。一条路卡住只吃掉自己那份，后面的路还有
		// 时间；前面的路很快失败时，后面的路自动分到更多。
		attemptTimeout := remaining
		if i < len(routes)-1 && remainingWeight > 0 {
			attemptTimeout = remaining * time.Duration(route.weight) / time.Duration(remainingWeight)
			if attemptTimeout <= 0 {
				attemptTimeout = remaining
			}
		}
		remainingWeight -= route.weight

		attemptCtx, attemptCancel := context.WithTimeout(ctx, attemptTimeout)
		transport := fetchTransport(route.proxy)
		profile, attemptErr := f.fetchOnce(attemptCtx, req.Clone(attemptCtx),
			&http.Client{Transport: transport}, attemptTimeout, maxBytes, parsed, subscriptionURL)
		attemptCancel()
		transport.CloseIdleConnections()
		attempts++
		if attemptErr == nil {
			return profile, nil
		}
		lastErr = attemptErr
		if !attemptErr.retryable {
			break
		}
	}
	if lastErr == nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, finalFetchError(&fetchAttemptError{kind: fetchTimeout}, timeout, attempts > 1)
		}
		return nil, fmt.Errorf("抓取订阅已取消")
	}
	return nil, finalFetchError(lastErr, timeout, attempts > 1)
}

// fetchAttemptError 是一条路抓取失败的原因。retryable 表示换一条
// 路可能成功（超时、连不上、代理类状态码、坏内容）；链接本身
// 的问题（404、内容过大、用户取消）换路也没用，不重试，免得
// 同一条订阅链接被反复请求。
type fetchAttemptError struct {
	kind      string
	msg       string
	retryable bool
}

const (
	fetchTimeout  = "timeout"
	fetchCanceled = "canceled"
	fetchNetwork  = "network"
	fetchStatus   = "status"
	fetchBody     = "body"
	fetchParse    = "parse"
	fetchTooLarge = "too-large"
)

func (e *fetchAttemptError) Error() string { return e.msg }

// finalFetchError 把最后一条路的失败变成给用户看的话。超时按
// 总超时说，不拿单条路那份时间吓人；真换过路就明说换过，并给
// 一条手动退路（先断开链行再导入），不让用户对着超时干等。
func finalFetchError(err *fetchAttemptError, timeout time.Duration, retried bool) error {
	if err.kind == fetchCanceled {
		return fmt.Errorf("抓取订阅已取消")
	}
	if err.kind == fetchTimeout {
		msg := fmt.Sprintf("抓取订阅超时（%s 内没通），请检查网络或链接是否正确", timeout)
		if retried {
			msg += "；已自动换路重试，可以先断开链行再导入一次"
		}
		return fmt.Errorf("%s", msg)
	}
	if retried {
		if err.kind == fetchParse {
			return fmt.Errorf("%s（已自动换路重试）", err.msg)
		}
		return fmt.Errorf("%s（已自动换路重试，还是没通；可以先断开链行再导入一次）", err.msg)
	}
	return err
}

// fetchOnce 用一条路抓一次：请求、读完内容、解析都在这条路的
// 时间内完成。只拿到响应头、内容下到一半卡住也算这条路失败，
// 换下一条路重下（订阅是 GET，重下安全）。
func (f *Fetcher) fetchOnce(ctx context.Context, req *http.Request, client *http.Client,
	attemptTimeout time.Duration, maxBytes int64, parsed *url.URL, subscriptionURL string) (*Profile, *fetchAttemptError) {
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() == context.Canceled {
			return nil, &fetchAttemptError{kind: fetchCanceled, msg: "抓取订阅已取消"}
		}
		var netErr net.Error
		if ctx.Err() == context.DeadlineExceeded || isTimeout(err, &netErr) {
			return nil, &fetchAttemptError{
				kind:      fetchTimeout,
				msg:       fmt.Sprintf("抓取订阅超时（%s 内没响应），请检查网络或链接是否正确", attemptTimeout),
				retryable: true,
			}
		}
		return nil, &fetchAttemptError{
			kind:      fetchNetwork,
			msg:       fmt.Sprintf("抓取订阅失败，请检查网络和链接：%v", unwrapURLError(err)),
			retryable: true,
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// 403 可能是这个出口被订阅服务器拦、502/503/504 多半是
		// 代理或上游的问题，换路可能就通；404/401 这类是链接
		// 本身的问题，换路也一样，不重试。
		retryable := false
		switch resp.StatusCode {
		case http.StatusForbidden, http.StatusProxyAuthRequired,
			http.StatusRequestTimeout, http.StatusBadGateway,
			http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			retryable = true
		}
		return nil, &fetchAttemptError{
			kind:      fetchStatus,
			msg:       fmt.Sprintf("订阅服务器返回了错误状态 %d，链接可能已过期或填错了", resp.StatusCode),
			retryable: retryable,
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		if ctx.Err() == context.Canceled {
			return nil, &fetchAttemptError{kind: fetchCanceled, msg: "抓取订阅已取消"}
		}
		var netErr net.Error
		if ctx.Err() == context.DeadlineExceeded || isTimeout(err, &netErr) {
			return nil, &fetchAttemptError{
				kind:      fetchTimeout,
				msg:       fmt.Sprintf("抓取订阅超时（%s 内没下完），请检查网络", attemptTimeout),
				retryable: true,
			}
		}
		return nil, &fetchAttemptError{
			kind:      fetchBody,
			msg:       fmt.Sprintf("读取订阅内容失败：%v", err),
			retryable: true,
		}
	}
	if int64(len(body)) > maxBytes {
		return nil, &fetchAttemptError{
			kind: fetchTooLarge,
			msg:  fmt.Sprintf("订阅内容太大了（超过 %d MB），不像是正常的订阅", maxBytes>>20),
		}
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, &fetchAttemptError{
			kind:      fetchParse,
			msg:       "订阅服务器返回了空内容，链接可能已过期",
			retryable: true,
		}
	}

	name := profileNameFromHeaders(resp.Header)
	if name == "" {
		name = parsed.Hostname()
	}
	profile, err := ParseContent(name, body)
	if err != nil {
		// 代理返回的拦截页/错误页也会解析失败，换路可能拿到真内容。
		return nil, &fetchAttemptError{
			kind:      fetchParse,
			msg:       fmt.Sprintf("订阅内容解析失败：%v", err),
			retryable: true,
		}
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

// fetchRoute 是一条抓取路：proxy 为 nil 表示直连。weight 是
// 分总超时时的权重（原代理/外部代理 3、直连 2、链行自己 1）。
type fetchRoute struct {
	proxy  *url.URL
	weight int
}

// fetchRoutes 按顺序列出要试的路，去重后返回。顺序就是优先级：
//
//   - 环境变量/系统代理是外部代理：外部代理 → 直连 → 链行自己
//     （自己在运行时才加，作最后兜底）；
//   - 当前代理正指向链行自己（已连接后导入第二条）：连接前的
//     原系统代理 → 直连 → 链行自己。自己排最后是这次修复的
//     关键，先经自己出去正是第二条导入超时的原因；
//   - 没有代理：直连 → 链行自己（运行时）；
//   - NO_PROXY 豁免或环境变量代理写坏：只直连，尊重原意，
//     不再叠加别的代理（环境变量优先的含义）。
func (f *Fetcher) fetchRoutes(target *url.URL) []fetchRoute {
	primary, directOnly := f.primaryProxy(target)
	if directOnly {
		return []fetchRoute{{proxy: nil, weight: 2}}
	}
	var routes []fetchRoute
	seen := map[string]bool{}
	add := func(proxy *url.URL, weight int) {
		key := "direct"
		if proxy != nil {
			key = strings.ToLower(proxy.Scheme) + "://" + strings.ToLower(proxy.Host)
			if proxy.User != nil {
				key += "|" + proxy.User.String()
			}
		}
		if seen[key] {
			return
		}
		seen[key] = true
		routes = append(routes, fetchRoute{proxy: proxy, weight: weight})
	}

	if primary != nil && f.isSelfProxy(primary) {
		// 已连接：先走连接前的原路（第一条订阅就是这么进来的），
		// 再直连，自己最后。
		if original := f.originalProxy(target); original != nil {
			add(original, 3)
		}
		add(nil, 2)
		add(primary, 1)
		return routes
	}
	if primary != nil {
		add(primary, 3)
	}
	add(nil, 2)
	if f.SelfProxyRunning {
		if self := f.selfProxyURL(); self != nil {
			add(self, 1)
		}
	}
	return routes
}

// primaryProxy 按 环境变量 > Windows 系统代理 的顺序选当前代理。
// directOnly 为 true 表示明确只直连（NO_PROXY 豁免，或环境变量
// 代理写了但解析不出可用代理），不再叠加系统代理和自己。
func (f *Fetcher) primaryProxy(target *url.URL) (proxy *url.URL, directOnly bool) {
	getenv := f.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if envProxySet(getenv, target.Scheme) {
		if noProxyMatch(getenv, target.Hostname()) {
			return nil, true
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
			return u, false
		}
		return nil, true
	}
	read := f.systemProxy
	if read == nil {
		read = readSystemProxy
	}
	st := read()
	if !st.enabled {
		// 没开固定代理（含 PAC-only）：直连，不假装解析了 PAC。
		return nil, false
	}
	return parseWindowsProxyServer(st.server, target.Scheme), false
}

// selfProxyURL 把 SelfProxyAddr 解析成代理 URL，解析不出返回 nil。
func (f *Fetcher) selfProxyURL() *url.URL {
	if strings.TrimSpace(f.SelfProxyAddr) == "" {
		return nil
	}
	return parseProxyAddr(f.SelfProxyAddr, "http")
}

// originalProxy 解析连接前的原系统代理；原代理也指向自己时
// 返回 nil（那不是原路，是残留）。
func (f *Fetcher) originalProxy(target *url.URL) *url.URL {
	if strings.TrimSpace(f.OriginalProxyServer) == "" {
		return nil
	}
	u := parseWindowsProxyServer(f.OriginalProxyServer, target.Scheme)
	if u == nil || f.isSelfProxy(u) {
		return nil
	}
	return u
}

// isSelfProxy 判断一个代理是不是链行自己。localhost 与
// 127.0.0.1 同端口算同一个，免得写法不同就认不出来、又先走自己。
func (f *Fetcher) isSelfProxy(proxy *url.URL) bool {
	self := f.selfProxyURL()
	if proxy == nil || self == nil {
		return false
	}
	return normalizeProxyHost(proxy.Host) == normalizeProxyHost(self.Host)
}

func normalizeProxyHost(host string) string {
	h, port, err := net.SplitHostPort(strings.TrimSpace(host))
	if err != nil {
		return strings.ToLower(strings.TrimSpace(host))
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	if h == "localhost" || h == "::1" {
		h = "127.0.0.1"
	}
	return net.JoinHostPort(h, port)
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
// 全部经该代理，nil 时直连（显式关掉环境变量代理，避免换路直连
// 时又被环境变量带回代理）。拨号 10s、TLS 握手 15s：慢网络和
// 慢节点不至于被 5 秒小超时误杀，每条路的总时长另由 attempt
// 上下文封顶，死路不会吃光全部时间。
func fetchTransport(proxyURL *url.URL) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if proxyURL != nil {
		tr.Proxy = http.ProxyURL(proxyURL)
	} else {
		tr.Proxy = nil
	}
	tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = 15 * time.Second
	return tr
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
