// Command linkgo 是链行 LinkGo（工作名）的桌面入口：
// 本地 HTTP 服务内嵌面板 + appcore 核心 + sing-box 子进程。
//
// 双击试用形态（Windows 单文件试用版，未经 Windows 真机验证）：
//   - 单文件版把官方 sing-box 引擎内嵌在程序里，第一次打开自动释放
//     到数据目录并校验哈希，不用解压、不用把几个文件放一起。
//   - 双击 LinkGo.exe 启动后自动用默认浏览器打开面板
//     http://127.0.0.1:18767（--no-open 可关）。Windows 版是 GUI
//     子系统（-H windowsgui），不再弹黑色控制台窗口挡着；启动信息与
//     报错写数据目录 linkgo-run.log，启动失败弹窗提示，不静默死。
//   - 退出路径：面板「设置」里点「退出程序」（先恢复系统代理再停
//     引擎）。只关浏览器标签不会退出，程序在后台运行；重复双击只会
//     打开已在运行的那个面板。从终端跑时 Ctrl+C 仍可退出。
//   - 实在没机会清理的死法（任务管理器结束任务、崩溃、断电）靠
//     appcore 的启动残留恢复：下次打开程序会自动把系统代理恢复原值。
//   - 面板端口已被本程序占用时（重复双击），不报错退出，而是直接
//     打开已在运行的那个面板；被别的程序占用才报错并停住窗口说明。
//
// 面板内嵌方式：go:embed 只能嵌本目录及子目录文件，不能跨目录引用
// ../../ui/panel.html，所以 ui/panel.html 是源文件，本目录 panel.html
// 是它的复制件并被 embed；panel_sync_test.go 校验两份逐字节一致，
// 改面板时改 ui/panel.html 后同步复制过来（见 docs/windows-prototype.md）。
//
// 用法：
//
//	linkgo [--port 18767] [--data-dir <目录>] [--singbox <路径>]
//	       [--no-rulesets] [--no-open] [--no-pause] [--version]
//
// 只监听 127.0.0.1。Windows 下连接时写系统代理、断开/退出恢复原值；
// 非 Windows 不自动改系统代理（面板明示）。TUN 本阶段未接入。
package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"linkgo/internal/appcore"
)

//go:embed panel.html
var panelHTML []byte

// cleanupOnPanic 是 main 注册的统一清理（恢复系统代理、停引擎），
// panic 兜底时调用；未注册前为 nil。
var cleanupOnPanic func()

// logSink 是数据目录就绪后注册的运行日志写入（linkgo-run.log），
// fatal/panic 在无控制台时靠它落盘；未注册前为 nil。
var logSink func(msg string)

func main() {
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprintf("程序意外出错：%v\n%s", r, debug.Stack())
			if logSink != nil {
				logSink(msg)
			}
			fmt.Fprintln(os.Stderr, msg)
			if cleanupOnPanic != nil {
				cleanupOnPanic()
			}
			if !hasConsoleWindow() {
				showMessageBox("链行 LinkGo 出错了",
					"程序意外出错，已经退出。\n详情记在数据目录的 linkgo-run.log 里，重新双击程序再试。", true)
			}
			os.Exit(1)
		}
	}()
	runMain()
}

func runMain() {
	port := flag.Int("port", appcore.DefaultPanelPort, "面板监听端口（只绑 127.0.0.1）")
	dataDir := flag.String("data-dir", "", "数据目录（默认：Windows %LOCALAPPDATA%\\LinkGo，其余用户配置目录/linkgo）")
	singboxPath := flag.String("singbox", "", "sing-box 二进制路径（默认按 LINKGO_SINGBOX_PATH/数据目录/程序旁/PATH 查找）")
	noRuleSets := flag.Bool("no-rulesets", false, "关闭规则集（离线验证用；规则模式降级为私有网段直连、其余代理）")
	noOpen := flag.Bool("no-open", false, "启动后不自动打开浏览器面板")
	noPause := flag.Bool("no-pause", false, "启动失败时不停住控制台窗口等回车（仅从终端跑时有用；双击 GUI 版改弹窗提示）")
	showVersion := flag.Bool("version", false, "显示版本号后退出")
	flag.Parse()

	if *showVersion {
		msg := fmt.Sprintf("链行 LinkGo %s %s", appcore.AppVersion, appcore.AppVersionNote)
		fmt.Println(msg)
		if !hasConsoleWindow() {
			showMessageBox("链行 LinkGo", msg, false)
		}
		return
	}

	// fatal 记录原因后退出：落盘 linkgo-run.log；有控制台打印并停住，
	// 无控制台（双击 GUI 版）弹窗提示，绝不静默死。
	fatal := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		if logSink != nil {
			logSink("启动失败：" + msg)
		}
		fmt.Fprintln(os.Stderr, msg)
		if hasConsoleWindow() {
			pauseBeforeExit(*noPause)
		} else {
			showMessageBox("链行 LinkGo 启动失败",
				msg+"\n\n详情记在数据目录的 linkgo-run.log 里。", true)
		}
		os.Exit(1)
	}

	dir := *dataDir
	if dir == "" {
		var err error
		dir, err = appcore.DefaultDataDir()
		if err != nil {
			fatal("找不到数据目录：%v", err)
		}
	}

	// 运行日志：程序若被杀毒软件杀掉或意外退出，数据目录里留一行记录，
	// 下次打开能看出上次是正常退出还是没了（不记订阅/节点内容）。
	runLog := func(msg string) {
		f, err := os.OpenFile(dir+"/linkgo-run.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), msg)
		_ = f.Close()
	}
	_ = os.MkdirAll(dir, 0o700)
	logSink = runLog

	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(*port))
	panelURL := "http://" + addr

	// 先占面板端口再建核心：重复双击时第二个实例在这里就发现已有实例，
	// 直接打开它的面板退出，不会去动系统代理残留检查、更不会抢引擎。
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if probeExistingPanel(panelURL) {
			fmt.Printf("链行 LinkGo 已经在运行了，面板在这里：%s\n", panelURL)
			if !*noOpen {
				if oerr := openBrowser(panelURL); oerr != nil {
					fmt.Printf("没能自动打开浏览器，请手动打开上面的地址。\n")
					if !hasConsoleWindow() {
						showMessageBox("链行 LinkGo 已经在运行了",
							"没能自动打开浏览器，请手动打开面板：\n"+panelURL, false)
					}
				}
			}
			return
		}
		fatal("面板端口 %s 被别的程序占用或无法监听：%v\n请先关掉占用这个端口的程序，再重新打开链行 LinkGo。", addr, err)
	}

	runLog("启动 链行 LinkGo " + appcore.AppVersion)
	if !hasConsoleWindow() {
		// 无控制台时 stdout/stderr 无处可去：重定向到运行日志，
		// 这样 fmt 打印与其它 goroutine 的 runtime panic 都能落盘。
		if lf, err := os.OpenFile(dir+"/linkgo-run.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			os.Stdout = lf
			os.Stderr = lf
		}
	}

	var core *appcore.Core
	var server *http.Server
	var shutdownOnce sync.Once
	var quitRequested atomic.Bool
	// shutdown 是所有退出路径的统一清理：恢复系统代理、停引擎、关服务。
	shutdown := func() {
		shutdownOnce.Do(func() {
			if core != nil {
				core.Shutdown()
			}
			if server != nil {
				_ = server.Close()
			}
		})
	}

	cleanupOnPanic = shutdown

	// 单文件版：没显式指定引擎时，先把内嵌引擎释放到数据目录。
	// 释放失败就停住说明，不开一个连不上的面板让用户白试。
	enginePath := *singboxPath
	if enginePath == "" {
		if files := embeddedEngineFiles(); len(files) > 0 {
			fmt.Println("正在准备连接引擎（第一次打开稍等几秒）…")
			ep, eerr := appcore.EnsureEmbeddedEngine(dir, files)
			if eerr != nil {
				_ = ln.Close()
				fatal("连接引擎准备失败：%v\n也可能是杀毒软件拦了，先不要乱点允许；把这个弹窗拍照反馈。", eerr)
			}
			enginePath = ep
		}
	}

	core, err = appcore.New(appcore.Options{
		DataDir:         dir,
		EnginePath:      enginePath,
		DisableRuleSets: *noRuleSets,
		QuitFunc:        func() { quitRequested.Store(true); runLog("面板退出程序"); shutdown() },
	})
	if err != nil {
		_ = ln.Close()
		fatal("启动失败：%v", err)
	}

	server = &http.Server{
		Handler:           core.Handler(panelHTML),
		ReadHeaderTimeout: 10 * time.Second,
	}

	st := core.Status()
	fmt.Printf("链行 LinkGo %s %s 已启动，面板：%s\n", appcore.AppVersion, appcore.AppVersionNote, panelURL)
	fmt.Printf("数据目录：%s\n", dir)
	if st.Engine.Available {
		fmt.Printf("sing-box 引擎：%s（锁定版本 %s）\n", st.Engine.FileName, st.Engine.PinnedVersion)
	} else {
		fmt.Printf("还没找到 sing-box 引擎（锁定版本 %s）。面板可先打开导入，但连接会失败，请把面板拍照反馈。\n", st.Engine.PinnedVersion)
	}
	if st.Note != "" {
		// 如启动时自动恢复了残留系统代理，控制台也明示。
		fmt.Println(st.Note)
	}
	fmt.Println("退出：在面板「设置」里点「退出程序」（会恢复系统代理、停止引擎）。")
	fmt.Println("注意：只关浏览器标签不会退出程序，程序在后台运行；重复双击只打开面板。")

	// Ctrl+C / SIGTERM / 关终端（SIGHUP）退出清理。
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-sigCh
		shutdown()
	}()

	// Windows 控制台关闭/注销/关机事件：尽量清理后退出
	// （GUI 版无控制台时注册可能不生效，注销/关机靠启动残留恢复兜底；
	// 非 Windows 为 no-op，靠上面的信号）。
	registerConsoleCloseHandler(func() {
		shutdown()
		os.Exit(0)
	})

	if !*noOpen {
		go func() {
			if oerr := openBrowser(panelURL); oerr != nil {
				fmt.Printf("没能自动打开浏览器，请手动打开 %s\n", panelURL)
			}
		}()
	}

	// 自动连接开着且已导入节点时，启动后自动连接（设置页开关）。
	go core.AutoConnectOnStartup()

	if err := server.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "服务退出：", err)
		runLog("服务意外退出：" + err.Error())
		shutdown()
		pauseBeforeExit(*noPause)
		os.Exit(1)
	}
	shutdown()
	runLog("已退出")
	if !quitRequested.Load() {
		// 不是从面板退出的：有控制台停住看清，无控制台只落盘，
		// 不弹窗打扰（Ctrl+C/信号退出是用户主动操作）。
		fmt.Println("程序已退出。")
		runLog("非面板退出（信号/服务结束）")
		if hasConsoleWindow() {
			pauseBeforeExit(*noPause)
		}
	}
}

// probeExistingPanel 判断面板端口上是否已经有一个链行 LinkGo 在运行
// （重复双击时打开已有面板，而不是报端口占用）。
func probeExistingPanel(panelURL string) bool {
	client := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(panelURL + "/api/status")
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var st struct {
		State  string `json:"state"`
		Engine struct {
			PinnedVersion string `json:"pinnedVersion"`
		} `json:"engine"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return false
	}
	switch st.State {
	case appcore.StateDisconnected, appcore.StateConnecting,
		appcore.StateConnected, appcore.StateFailed:
		return st.Engine.PinnedVersion != ""
	}
	return false
}

// pauseBeforeExit 从终端跑且启动失败时停住控制台窗口等回车，
// 免得报错一闪而过。无控制台（双击 GUI 版）、非 Windows、--no-pause、
// 或 stdin 不是控制台时不停（GUI 版改弹窗，见 fatal）。
func pauseBeforeExit(noPause bool) {
	if noPause || runtime.GOOS != "windows" || !hasConsoleWindow() {
		return
	}
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return
	}
	fmt.Println("按回车键关闭这个窗口…")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}
