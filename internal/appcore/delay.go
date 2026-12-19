package appcore

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

// 节点延迟：TCP 连接节点 server:port 计时（连接延迟）。
// 不走 sing-box clash_api：未连接时引擎没在跑，clash_api 用不了；
// TCP 计时断开/连接状态都能测，结果如实标注「连接延迟，仅供参考」。
// UDP 类协议（hysteria2/tuic/hysteria）服务器可能不回 TCP，
// 测出超时不等于节点不能用，界面文案明示。

type delayResult struct {
	state string // ok / timeout / failed
	ms    int
}

const (
	delayTimeout     = 3 * time.Second
	delayConcurrency = 20
)

// TestDelays 并发测全部可用节点的 TCP 连接延迟，结果存进 Core，
// Status 随节点列表返回。失败/超时如实记录，不编数字。
func (c *Core) TestDelays(ctx context.Context) error {
	return c.TestDelaysForSource(ctx, "")
}

// TestDelaysForSource 只测某一条订阅/手动导入的节点（长按菜单「测试」）；
// sourceID 为空测全部。结果合并进已有延迟，不清掉其他订阅的。
func (c *Core) TestDelaysForSource(ctx context.Context, sourceID string) error {
	type target struct {
		tag, server string
		port        int
	}
	c.mu.Lock()
	var targets []target
	if c.profile != nil && c.genResult != nil {
		// 与 Status 相同的对齐方式：按来源顺序消费 Generated 队列。
		gi := 0
		generated := c.genResult.Generated
		for _, src := range c.sources {
			if src.Profile == nil {
				continue
			}
			for _, node := range src.Profile.Nodes {
				if gi < len(generated) && generated[gi].Name == node.Name {
					if sourceID == "" || sourceID == src.ID {
						targets = append(targets, target{generated[gi].Tag, node.Server, node.Port})
					}
					gi++
				}
			}
		}
	}
	c.mu.Unlock()
	if len(targets) == 0 {
		return fmt.Errorf("还没有可用节点，先导入订阅或节点再测延迟")
	}

	results := make(map[string]delayResult, len(targets))
	var rmu sync.Mutex
	sem := make(chan struct{}, delayConcurrency)
	var wg sync.WaitGroup
	dialer := net.Dialer{Timeout: delayTimeout}
	for _, t := range targets {
		wg.Add(1)
		go func(t target) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			addr := net.JoinHostPort(t.server, strconv.Itoa(t.port))
			start := time.Now()
			conn, err := dialer.DialContext(ctx, "tcp", addr)
			res := delayResult{state: "failed"}
			if err == nil {
				_ = conn.Close()
				res = delayResult{state: "ok", ms: int(time.Since(start).Milliseconds())}
			} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
				res.state = "timeout"
			}
			rmu.Lock()
			results[t.tag] = res
			rmu.Unlock()
		}(t)
	}
	wg.Wait()

	c.mu.Lock()
	if sourceID == "" || c.delays == nil {
		c.delays = results
	} else {
		for tag, r := range results {
			c.delays[tag] = r
		}
	}
	c.mu.Unlock()
	ok := 0
	for _, r := range results {
		if r.state == "ok" {
			ok++
		}
	}
	c.logs.add(fmt.Sprintf("延迟测完：%d 个可用节点，%d 个连得上", len(targets), ok))
	return nil
}
