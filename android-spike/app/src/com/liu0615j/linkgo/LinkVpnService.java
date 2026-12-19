package com.liu0615j.linkgo;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.VpnService;
import android.os.Build;
import android.os.ParcelFileDescriptor;
import android.util.Log;

import java.io.File;
import java.net.InetAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

import io.nekohasekai.libbox.BridgeOptions;
import io.nekohasekai.libbox.BridgeSession;
import io.nekohasekai.libbox.CommandClient;
import io.nekohasekai.libbox.CommandClientHandler;
import io.nekohasekai.libbox.CommandClientOptions;
import io.nekohasekai.libbox.CommandServer;
import io.nekohasekai.libbox.CommandServerHandler;
import io.nekohasekai.libbox.ConnectionOwner;
import io.nekohasekai.libbox.InterfaceUpdateListener;
import io.nekohasekai.libbox.Libbox;
import io.nekohasekai.libbox.LocalDNSTransport;
import io.nekohasekai.libbox.LogEntry;
import io.nekohasekai.libbox.LogIterator;
import io.nekohasekai.libbox.NeighborUpdateListener;
import io.nekohasekai.libbox.NetworkInterfaceIterator;
import io.nekohasekai.libbox.OverrideOptions;
import io.nekohasekai.libbox.PlatformInterface;
import io.nekohasekai.libbox.PlatformUser;
import io.nekohasekai.libbox.RoutePrefix;
import io.nekohasekai.libbox.RoutePrefixIterator;
import io.nekohasekai.libbox.SetupOptions;
import io.nekohasekai.libbox.ShellSession;
import io.nekohasekai.libbox.StringIterator;
import io.nekohasekai.libbox.SystemProxyStatus;
import io.nekohasekai.libbox.TunOptions;
import io.nekohasekai.libbox.WIFIState;

/**
 * 试用版 VpnService：实现 libbox PlatformInterface 关键回调，
 * 配置由自有核心按用户导入节点生成（filesDir/linkgo-config.json），
 * 不内置任何真实节点/出口。未真机验证；LocalDNSTransport（配置用
 * HTTPS DNS，不依赖 local）、分应用识别等仍待补。
 */
public class LinkVpnService extends VpnService implements PlatformInterface, CommandServerHandler, CommandClientHandler {
    public static final String ACTION_START = "com.liu0615j.linkgo.START";
    public static final String ACTION_STOP = "com.liu0615j.linkgo.STOP";
    private static final String TAG = "LinkGo";
    private static final int NOTIFICATION_ID = 1001;


    private CommandServer commandServer;
    private CommandClient commandClient;
    // SFA 同款：保存 TUN 的 ParcelFileDescriptor、返回 pfd.fd，
    // 停服时显式关。旧版 detachFd 后 libbox dup 一份、原始 fd
    // 从不 close，每次连接/reload 泄漏一个 TUN fd，重连残留。
    private volatile ParcelFileDescriptor tunPfd;
    private volatile Network currentDefaultNetwork;
    private volatile int logReconnects;
    private ConnectivityManager.NetworkCallback networkCallback;
    private android.os.HandlerThread networkThread;
    private volatile int currentDefaultIndex = -1;
    // 内核通过 registerMyInterface 告知的自有 TUN 接口名，默认接口监控必须排除它。
    private final java.util.Set<String> myInterfaces =
            java.util.Collections.newSetFromMap(new java.util.concurrent.ConcurrentHashMap<>());
    private volatile String currentDefaultInterface = "";

    // 界面轮询的状态与日志尾（不含订阅链接/节点密码）。
    // 连接状态机：未连接 -> 连接中(connecting, 有30秒超时+可取消)
    // -> 已连接(running) / 连接失败(state写明卡在哪一步)。
    // 0.1.21 及以前只有 running 一个布尔：连接中按钮仍显示「连接」、
    // 无超时无取消，内核启动一旦卡住界面就无限转圈（0.1.20 真机）。
    public static final int CONNECT_TIMEOUT_SECONDS = 30;
    private static volatile boolean running;
    private static volatile boolean connecting;
    private static volatile long connectStartedAtMs;
    private static final java.util.concurrent.atomic.AtomicInteger GENERATION =
            new java.util.concurrent.atomic.AtomicInteger();
    private static volatile String state = "未连接";
    private static final java.util.ArrayDeque<String> LOGS = new java.util.ArrayDeque<>();

    public static boolean isRunning() { return running; }
    public static boolean isConnecting() { return connecting; }
    public static void resetState(String s) {
        GENERATION.incrementAndGet();
        running = false; connecting = false; state = s;
    }
    public static String stateText() { return state; }
    /** 首页状态行：连接中带已等秒数与当前步，失败/已连接原样显示。 */
    public static String statusDetail() {
        if (!connecting) return state;
        long waited = Math.max(0,
                (System.currentTimeMillis() - connectStartedAtMs) / 1000);
        String step = StepLog.lastStep();
        return "连接中…已等 " + waited + " 秒（最多等 "
                + CONNECT_TIMEOUT_SECONDS + " 秒）"
                + (step.isEmpty() ? "" : "\n当前步：" + step)
                + "\n等不及可点「取消连接」";
    }
    /** 用户在连接中点取消：立刻改界面状态，不等内核线程返回。 */
    public static void cancelConnecting() {
        GENERATION.incrementAndGet();
        connecting = false;
        running = false;
        state = "已取消连接，可重新点「连接」";
        addLog(state);
    }
    public static synchronized String logTail() {
        return LOGS.isEmpty() ? "（暂无）" : String.join("\n", LOGS);
    }
    public static synchronized void noteFailure(String message) {
        connecting = false;
        running = false;
        state = "连接失败：" + message;
        addLog(state);
    }
    private static synchronized void addLog(String line) {
        if (line == null) return;
        String clean = stripAnsi(line);
        // 「libbox 已启动」等重复行去重：与上一行相同不重复记，
        // 否则数据页被刷满、关键行看不到。
        if (!LOGS.isEmpty() && LOGS.peekLast().equals(clean)) return;
        LOGS.addLast(clean);
        while (LOGS.size() > 80) LOGS.removeFirst();
    }

    /** 剥 ANSI 颜色码（内核日志带 [36mINFO[0m 等，数据页拍照看不清）。 */
    private static String stripAnsi(String s) {
        if (s == null) return "";
        return s.replaceAll("\u001B\\[[0-9;]*[A-Za-z]", "")
                .replaceAll("\\[[0-9;]*m", "");
    }

    // 内核日志（CommandClient 订阅 CommandLog）：0.1.24 及以前数据页
    // 只有「libbox 已启动」，内核拨号/DNS 报错全丢，是诊断盲区。
    // 只留 error/warn 与关键 info，地址/域名脱敏后给数据页拍照核对，
    // 不回显节点服务器与访问域名。
    private static final java.util.ArrayDeque<String> KERNEL_LOGS =
            new java.util.ArrayDeque<>();
    private static final java.util.concurrent.atomic.AtomicLong PROTECT_OK =
            new java.util.concurrent.atomic.AtomicLong();
    private static final java.util.concurrent.atomic.AtomicLong PROTECT_FAIL =
            new java.util.concurrent.atomic.AtomicLong();
    private static final java.util.concurrent.atomic.AtomicLong OWNER_COUNT =
            new java.util.concurrent.atomic.AtomicLong();
    // 出站已建立：内核连接事件 New 计数 + 收到过下行数据的连接数，
    // 与 protect 尝试次数分开，一张数据页照片能区分尝试与已通。
    private static final java.util.concurrent.atomic.AtomicLong CONN_NEW =
            new java.util.concurrent.atomic.AtomicLong();
    private static final java.util.Set<String> CONN_DOWNLINK_IDS =
            java.util.Collections.newSetFromMap(
                    new java.util.concurrent.ConcurrentHashMap<>());

    /** 每次连接清零计数与内核日志，不再是进程生命周期累计。 */
    private static synchronized void resetCounters() {
        PROTECT_OK.set(0);
        PROTECT_FAIL.set(0);
        OWNER_COUNT.set(0);
        CONN_NEW.set(0);
        CONN_DOWNLINK_IDS.clear();
        KERNEL_LOGS.clear();
    }

    public static synchronized String kernelLogTail() {
        String head = "出站 protect 成功=" + PROTECT_OK.get()
                + " 失败=" + PROTECT_FAIL.get()
                + "，分应用识别=" + OWNER_COUNT.get()
                + "，出站已建立=" + CONN_NEW.get()
                + "，收到下行=" + CONN_DOWNLINK_IDS.size() + "\n";
        return head + (KERNEL_LOGS.isEmpty()
                ? "（暂无内核日志）" : String.join("\n", KERNEL_LOGS));
    }

    private static String redactKernelLog(String message) {
        if (message == null) return "";
        String s = stripAnsi(message);
        // IPv6（含 zone）与 IPv4 先脱敏；基础设施 DNS 地址保留便于判断。
        s = s.replaceAll("\\b(?:[0-9a-fA-F]{0,4}:){2,}[0-9a-fA-F]{0,4}(?:%[A-Za-z0-9_]+)?\\b", "[IPv6]");
        s = s.replaceAll("\\b(?!223\\.5\\.5\\.5\\b)(?!1\\.1\\.1\\.1\\b)(?!8\\.8\\.8\\.8\\b)(?:\\d{1,3}\\.){3}\\d{1,3}\\b", "[IP]");
        // 域名脱敏（保留测速域名，便于认出 urltest 日志）。
        s = s.replaceAll("\\b(?!www\\.gstatic\\.com\\b)(?:[A-Za-z0-9-]+\\.)+[A-Za-z]{2,}\\b", "[域名]");
        return s.length() > 300 ? s.substring(0, 300) : s;
    }

    private static synchronized void addKernelLog(int level, String message) {
        // log.Level: panic0 fatal1 error2 warn3 info4 debug5 trace6。
        boolean keep = level <= 3;
        if (!keep && level == 4 && message != null) {
            String m = message.toLowerCase(java.util.Locale.ROOT);
            keep = m.contains("dial")
                    || m.contains("connect")
                    || m.contains("default interface")
                    || m.contains("available networks")
                    || m.contains("missing default interface")
                    || m.contains("outbound/")
                    || m.contains("dns")
                    || m.contains("urltest")
                    || m.contains("reset network");
        }
        if (!keep) return;
        String tag = level <= 2 ? "错误" : (level == 3 ? "警告" : "信息");
        String line = "[" + tag + "] " + redactKernelLog(message);
        if (!KERNEL_LOGS.isEmpty() && KERNEL_LOGS.peekLast().equals(line)) return;
        KERNEL_LOGS.addLast(line);
        while (KERNEL_LOGS.size() > 60) KERNEL_LOGS.removeFirst();
    }

    private static volatile boolean libboxSetupDone;

    @Override
    public void onCreate() {
        super.onCreate();
        try { CrashLog.install(this); } catch (Throwable ignored) {}
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        try {
            // 空 intent（系统重启残留）或未知动作：绝不自动连接，直接停。
            // 停止放后台线程：startTunnel 持有同步锁时在主线程等它会
            // 把界面一起卡死，连接中就没法取消（0.1.21 及以前的缺口）。
            if (intent == null || !ACTION_START.equals(intent.getAction())) {
                GENERATION.incrementAndGet();
                connecting = false;
                new Thread(() -> {
                    try { stopTunnel(); } catch (Throwable ignored) {}
                    stopSelf();
                }, "linkgo-stop").start();
                return START_NOT_STICKY;
            }
            final int generation = GENERATION.incrementAndGet();
            connecting = true;
            connectStartedAtMs = System.currentTimeMillis();
            StepLog.step(this, "7 服务收到启动命令");
            state = "连接中…";
            startConnectWatchdog(generation);
            // Android 14(targetSdk34)：必须带与清单一致的前台服务类型，
            // 旧写法 startForeground(id, n) 会抛 MissingForegroundServiceTypeException 直接闪退。
            if (Build.VERSION.SDK_INT >= 34) {
                startForeground(NOTIFICATION_ID, buildNotification("链行连接中"),
                        android.content.pm.ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
            } else {
                startForeground(NOTIFICATION_ID, buildNotification("链行连接中"));
            }
            StepLog.step(this, "8 前台服务已启动，开线程启动内核");
            new Thread(() -> startTunnel(generation), "linkgo-spike-start").start();
        } catch (Throwable t) {
            connecting = false;
            running = false;
            CrashLog.record(this, "启动前台服务失败", t);
            noteFailure("启动失败：" + t.getMessage() + "（详情在数据页）");
            try { stopForeground(true); } catch (Throwable ignored) {}
            stopSelf();
        }
        return START_NOT_STICKY;
    }

    /**
     * 连接超时看门狗：30 秒内核还没起来就如实报失败（写明卡在哪一步），
     * 并请内核中断本次启动（daemon CloseService 会先 cancel 正在启动
     * 的实例再等它退出），绝不让界面无限转圈。界面状态先改，内核
     * 线程若之后才返回，由 generation 校验防止它覆盖失败状态。
     */
    private void startConnectWatchdog(final int generation) {
        Thread watchdog = new Thread(() -> {
            try { Thread.sleep(CONNECT_TIMEOUT_SECONDS * 1000L); }
            catch (InterruptedException e) { return; }
            if (generation != GENERATION.get() || !connecting) return;
            String step = StepLog.lastStep();
            StepLog.step(this, "18 连接超时（" + CONNECT_TIMEOUT_SECONDS
                    + " 秒），卡在：" + (step.isEmpty() ? "未知步" : step));
            GENERATION.incrementAndGet();
            connecting = false;
            running = false;
            state = "连接失败：等了 " + CONNECT_TIMEOUT_SECONDS
                    + " 秒还没连上，卡在「" + (step.isEmpty() ? "未知步" : step)
                    + "」。可点「连接」重试，或到「配置」换一个延迟小的节点再连；"
                    + "详情在「数据」页。";
            addLog(state);
            clearWasConnecting();
            CommandServer server = commandServer;
            if (server != null) {
                // 中断可能阻塞的启动；此调用可能等启动线程退出，
                // 只在本看门狗线程里等，不卡界面。
                try { server.closeService(); } catch (Throwable ignored) {}
            }
            try { stopForeground(true); } catch (Throwable ignored) {}
            stopSelf();
        }, "linkgo-connect-watchdog");
        watchdog.setDaemon(true);
        watchdog.start();
    }

    private void clearWasConnecting() {
        try {
            getSharedPreferences("linkgo", MODE_PRIVATE).edit()
                    .putBoolean("wasConnecting", false).apply();
        } catch (Throwable ignored) {}
    }

    private synchronized void startTunnel(final int generation) {
        resetCounters();
        protectLogged = false;
        ownerLogged = false;
        logReconnects = 0;
        try {
            File base = getFilesDir();
            SetupOptions options = new SetupOptions();
            options.setBasePath(base.getAbsolutePath());
            options.setWorkingPath(new File(base, "working").getAbsolutePath());
            options.setTempPath(getCacheDir().getAbsolutePath());
            options.setFixAndroidStack(true);
            options.setCrashReportSource("LinkGo");
            options.setAppVersion("0.1.27");
            options.setAppMarketingVersion("0.1.27");
            options.setLogMaxLines(300);
            options.setOomKillerDisabled(true);
            new File(base, "working").mkdirs();
            if (!libboxSetupDone) {
                StepLog.step(this, "9 调用 Libbox.setup");
                Libbox.setup(options);
                libboxSetupDone = true;
                StepLog.step(this, "10 Libbox.setup 完成");
            } else {
                StepLog.step(this, "9 Libbox 已 setup 过，跳过");
            }
            java.io.File cfgFile = new java.io.File(base, "linkgo-config.json");
            String config = new String(java.nio.file.Files.readAllBytes(cfgFile.toPath()),
                    java.nio.charset.StandardCharsets.UTF_8);
            StepLog.step(this, "11 读取配置完成，校验配置");
            Libbox.checkConfig(config);
            StepLog.step(this, "12 配置校验通过");
            if (commandServer == null) {
                StepLog.step(this, "13 创建 CommandServer");
                commandServer = Libbox.newCommandServer(this, this);
                StepLog.step(this, "14 启动 CommandServer");
                commandServer.start();
                StepLog.step(this, "15 CommandServer 已启动");
            }
            StepLog.step(this, "16 调用 startOrReloadService（内部会建 TUN）");
            commandServer.startOrReloadService(config, new OverrideOptions());
            StepLog.step(this, "17 startOrReloadService 返回，连接建立");
            // 内核日志订阅必须在服务启动成功之后 connect：旧版在
            // startOrReloadService 之前订阅，libbox handleLogStream
            // 先 SubscribeLog 再 GetDefaultLogLevel，实例不存在时
            // 后者返回 ErrInvalid，整条流放弃且永不重试——每次冷
            // 启动内核日志必死，报错全被吞（0.1.25 数据页暂无日志
            // 确证）。daemon 有 300 行 ring 回放，后订阅不丢启动日志。
            subscribeKernelLogs();
            if (generation != GENERATION.get()) {
                // 已被取消/超时/新一次启动取代：不覆盖界面状态；
                // 若没人在连接了，把刚起来的内核关掉，不假装已连接。
                addLog("启动返回但已被取消或取代，不标记已连接");
                if (!connecting) stopTunnel();
                return;
            }
            connecting = false;
            running = true;
            state = "已连接";
            clearWasConnecting();
            addLog("libbox 已启动，版本 " + Libbox.version());
            Log.i(TAG, "libbox 已启动，版本 " + Libbox.version());
            try {
                if (Build.VERSION.SDK_INT >= 34) {
                    startForeground(NOTIFICATION_ID, buildNotification("链行已连接"),
                            android.content.pm.ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
                } else {
                    startForeground(NOTIFICATION_ID, buildNotification("链行已连接"));
                }
            } catch (Throwable ignored) {}
        } catch (Throwable t) {
            CrashLog.record(this, "libbox 启动失败", t);
            Log.e(TAG, "libbox 启动失败", t);
            if (generation != GENERATION.get()) {
                // 取消/超时后内核才报错：保留已显示的取消/超时原因。
                addLog("启动失败（已被取消或超时）：" + t.getMessage());
                return;
            }
            connecting = false;
            running = false;
            String step = StepLog.lastStep();
            noteFailure(String.valueOf(t.getMessage())
                    + (step.isEmpty() ? "" : "（卡在「" + step + "」）")
                    + "（详情在数据页）");
            clearWasConnecting();
            try { stopForeground(true); } catch (Throwable ignored) {}
            stopSelf();
        }
    }

    private void subscribeKernelLogs() {
        if (commandClient != null) return;
        try {
            CommandClientOptions clientOptions = new CommandClientOptions();
            clientOptions.addCommand(Libbox.CommandLog);
            clientOptions.addCommand(Libbox.CommandConnections);
            commandClient = Libbox.newCommandClient(this, clientOptions);
            commandClient.connect();
            StepLog.step(this, "17a 内核日志订阅已建立（服务启动后）");
        } catch (Throwable t) {
            commandClient = null;
            StepLog.step(this, "17a 内核日志订阅失败（不影响连接）：" + t.getMessage());
        }
    }

    private synchronized void stopTunnel() {
        connecting = false;
        running = false;
        if (!state.startsWith("连接失败") && !state.startsWith("已取消")) {
            state = "未连接";
        }
        try {
            if (commandClient != null) {
                try { commandClient.disconnect(); } catch (Throwable ignored) {}
                commandClient = null;
            }
            if (commandServer != null) {
                commandServer.closeService();
                commandServer.close();
                commandServer = null;
            }
            // SFA 同款：closeService 后显式关 TUN PFD，不留残留。
            if (tunPfd != null) {
                try { tunPfd.close(); } catch (Throwable ignored) {}
                tunPfd = null;
            }
        } catch (Throwable t) {
            Log.e(TAG, "libbox 停止失败", t);
        }
        try { stopForeground(true); } catch (Throwable ignored) {}
    }

    @Override
    public void onDestroy() {
        // 后台停内核：启动线程卡住时不能在主线程等同步锁卡死界面。
        new Thread(() -> {
            try { stopTunnel(); } catch (Throwable ignored) {}
        }, "linkgo-destroy-stop").start();
        super.onDestroy();
    }

    private Notification buildNotification(String text) {
        String channelId = "linkgo";
        NotificationManager nm = getSystemService(NotificationManager.class);
        if (Build.VERSION.SDK_INT >= 26 && nm.getNotificationChannel(channelId) == null) {
            nm.createNotificationChannel(new NotificationChannel(
                    channelId, "链行连接", NotificationManager.IMPORTANCE_LOW));
        }
        Notification.Builder builder = Build.VERSION.SDK_INT >= 26
                ? new Notification.Builder(this, channelId)
                : new Notification.Builder(this);
        return builder.setContentTitle("链行 LinkGo").setContentText(text)
                .setSmallIcon(android.R.drawable.stat_sys_warning).build();
    }

    // ---------- PlatformInterface 关键回调 ----------

    @Override
    public int openTun(TunOptions options) throws Exception {
        StepLog.step(this, "16a 内核回调 openTun，建 TUN");
        Builder builder = new Builder();
        try { builder.setMetered(false); } catch (Throwable ignored) {}
        builder.setSession("链行 LinkGo");
        builder.setMtu(options.getMTU());
        boolean hasInet6Address = false;
        RoutePrefixIterator inet4 = options.getInet4Address();
        while (inet4.hasNext()) {
            RoutePrefix p = inet4.next();
            builder.addAddress(p.address(), p.prefix());
        }
        RoutePrefixIterator inet6 = options.getInet6Address();
        while (inet6.hasNext()) {
            RoutePrefix p = inet6.next();
            builder.addAddress(p.address(), p.prefix());
            hasInet6Address = true;
        }
        // 确证 bug（0.1.24 及以前）：配置没写 route_address 时
        // getInet4/6RouteAddress 为空，旧代码只兜底加 0.0.0.0/0，
        // IPv6 地址与 IPv6 DNS 都加了却没有 ::/0 路由。官方 SFA
        // 用 getInet4/6RouteRange（libbox 按 auto_route 算出的
        // 默认路由范围），这里同款，RouteAddress 只作补充。
        boolean hasRoute4 = false;
        boolean hasRoute6 = false;
        StringBuilder routeSummary = new StringBuilder();
        RoutePrefixIterator ranges4 = options.getInet4RouteRange();
        while (ranges4.hasNext()) {
            RoutePrefix p = ranges4.next();
            builder.addRoute(p.address(), p.prefix());
            hasRoute4 = true;
            routeSummary.append(p.address()).append('/').append(p.prefix()).append(' ');
        }
        RoutePrefixIterator ranges6 = options.getInet6RouteRange();
        while (ranges6.hasNext()) {
            RoutePrefix p = ranges6.next();
            builder.addRoute(p.address(), p.prefix());
            hasRoute6 = true;
            routeSummary.append(p.address()).append('/').append(p.prefix()).append(' ');
        }
        if (!hasRoute4) {
            builder.addRoute("0.0.0.0", 0);
            routeSummary.append("0.0.0.0/0(兜底) ");
        }
        if (!hasRoute6 && hasInet6Address) {
            builder.addRoute("::", 0);
            routeSummary.append("::/0(兜底) ");
        }
        StringBuilder dnsSummary = new StringBuilder();
        try {
            StringIterator dns = options.getDNSServerAddress();
            boolean hasDns = false;
            while (dns.hasNext()) {
                String server = dns.next();
                builder.addDnsServer(server);
                dnsSummary.append(server).append(' ');
                hasDns = true;
            }
            if (!hasDns) {
                builder.addDnsServer("223.5.5.5");
                dnsSummary.append("223.5.5.5(兜底) ");
            }
        } catch (Exception e) {
            builder.addDnsServer("223.5.5.5");
            dnsSummary.append("223.5.5.5(兜底) ");
        }
        StepLog.step(this, "16b TUN 路由=" + routeSummary.toString().trim()
                + " DNS=" + dnsSummary.toString().trim()
                + " MTU=" + options.getMTU());
        StringIterator include = options.getIncludePackage();
        boolean hasInclude = false;
        while (include.hasNext()) {
            builder.addAllowedApplication(include.next());
            hasInclude = true;
        }
        if (!hasInclude) {
            StringIterator exclude = options.getExcludePackage();
            while (exclude.hasNext()) {
                builder.addDisallowedApplication(exclude.next());
            }
            // spike：排除自身防回环（正式版靠 protect + 分应用策略决定）。
            builder.addDisallowedApplication(getPackageName());
        }
        // strict_route 时内核给排除路由，API33+ 必须逐条 excludeRoute，
        // 忽略会让本机直连流量也被吸进 TUN。
        if (Build.VERSION.SDK_INT >= 33) {
            try {
                RoutePrefixIterator ex4 = options.getInet4RouteExcludeAddress();
                while (ex4.hasNext()) { RoutePrefix p = ex4.next();
                    builder.excludeRoute(new android.net.IpPrefix(
                        java.net.InetAddress.getByName(p.address()), p.prefix())); }
                RoutePrefixIterator ex6 = options.getInet6RouteExcludeAddress();
                while (ex6.hasNext()) { RoutePrefix p = ex6.next();
                    builder.excludeRoute(new android.net.IpPrefix(
                        java.net.InetAddress.getByName(p.address()), p.prefix())); }
            } catch (Throwable t) { StepLog.step(this, "16b2 排除路由设置失败：" + t); }
        }
        StepLog.step(this, "16c TUN 参数就绪，调用 establish");
        ParcelFileDescriptor pfd = builder.establish();
        StepLog.step(this, "16d establish 返回 " + (pfd == null ? "空" : "成功"));
        if (pfd == null) {
            throw new IllegalStateException("VpnService.Builder.establish() 返回空（未授权？）");
        }
        // 保存 PFD 返回 fd（SFA 同款）；reload 建新 TUN 时关旧的。
        ParcelFileDescriptor old = tunPfd;
        tunPfd = pfd;
        if (old != null && old != pfd) {
            try { old.close(); } catch (Throwable ignored) {}
        }
        return pfd.getFd();
    }

    @Override
    public boolean usePlatformAutoDetectInterfaceControl() {
        return true;
    }

    // 热路径回调（每条连接都可能触发）绝不能写 StepLog：step() 同步
    // 落盘+fsync，0.1.23 真机数据页被 protect/findConnectionOwner
    // 刷屏、关键行被冲掉，且在路由路径上同步写盘拖慢建连。
    // 只记首次与失败，计数供数据页核对。
    private volatile boolean protectLogged;
    private volatile boolean ownerLogged;

    @Override
    public void autoDetectInterfaceControl(int fd) throws Exception {
        if (!protect(fd)) {
            PROTECT_FAIL.incrementAndGet();
            StepLog.step(this, "protect(fd) 失败 fd=" + fd);
            throw new IllegalStateException("protect(fd) 失败，fd=" + fd);
        }
        PROTECT_OK.incrementAndGet();
        if (!protectLogged) {
            protectLogged = true;
            StepLog.step(this, "出站 protect 已生效（后续同类回调不再记日志）");
        }
    }

    @Override
    public void startDefaultInterfaceMonitor(final InterfaceUpdateListener listener) {
        StepLog.step(this, "回调 startDefaultInterfaceMonitor（只认非 VPN 网络）");
        final ConnectivityManager cm = getSystemService(ConnectivityManager.class);
        // 只监听 NOT_VPN 的网络（官方 SFA 同款）：VPN 建立后系统默认
        // 网络就是 VPN 本身，绝不能把 TUN 报给内核当默认接口。
        // 内核侧机制（vendor 源码核对）：auto_detect_interface 开时
        // 出站拨号走 networkStrategy 接口选择，默认接口不在接口清单
        // 里或为 nil 时拨号判死/网络暂停，表现为已连接但整机无网。
        networkCallback = new ConnectivityManager.NetworkCallback() {
            @Override
            public void onAvailable(Network network) {
                notifyDefaultInterface(cm, network, listener);
            }
            @Override
            public void onLinkPropertiesChanged(Network network, LinkProperties lp) {
                notifyDefaultInterface(cm, network, listener);
            }
            @Override
            public void onCapabilitiesChanged(Network network, NetworkCapabilities caps) {
                notifyDefaultInterface(cm, network, listener);
            }
            @Override
            public void onLost(Network network) {
                LinkProperties lp = cm.getLinkProperties(network);
                String name = lp != null ? lp.getInterfaceName() : null;
                if (name == null || !name.equals(currentDefaultInterface)) return;
                StepLog.step(LinkVpnService.this, "默认接口丢失：" + name + "，找替代网络");
                // 先找替代非 VPN 网络再通知，避免把默认接口清成 nil
                // 触发内核 NetworkPause 把流量挂起。
                Network replacement = pickUnderlyingNetwork(cm);
                if (replacement != null) {
                    currentDefaultInterface = "";
                    currentDefaultIndex = -1;
                    currentDefaultNetwork = null;
                    notifyDefaultInterface(cm, replacement, listener);
                } else {
                    currentDefaultInterface = "";
                    currentDefaultIndex = -1;
                    currentDefaultNetwork = null;
                    try { listener.updateDefaultInterface("", -1, false, false); }
                    catch (Throwable ignored) {}
                    try { setUnderlyingNetworks(null); } catch (Throwable ignored) {}
                }
            }
        };
        NetworkRequest request = new NetworkRequest.Builder()
                .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
                .build();
        // 回调放后台线程：notify 里要枚举接口+落盘日志，不能堵主线程，
        // 主线程一堵默认接口通知就迟到，内核先判无接口/暂停。
        try {
            networkThread = new android.os.HandlerThread("linkgo-network");
            networkThread.start();
            android.os.Handler handler = new android.os.Handler(networkThread.getLooper());
            // 只用 registerNetworkCallback 监听：requestNetwork 是
            // “请求网络”会保活蜂窝，且无 CHANGE_NETWORK_STATE 时
            // 部分机型抛 SecurityException，行为不一致（深查清单）。
            cm.registerNetworkCallback(request, networkCallback, handler);
        } catch (Throwable t) {
            CrashLog.record(this, "网络监听注册失败", t);
        }
        // 初始值：优先当前活动网络（未连 VPN 时就是真实默认网络），
        // 其次 Wi-Fi > 以太网 > 蜂窝。旧版取 getAllNetworks 第一个，
        // 顺序不定，可能先报蜂窝再被 Wi-Fi 回调覆盖，引发接口翻转
        // 与内核 ResetNetwork 断连重连。
        try {
            Network initial = pickUnderlyingNetwork(cm);
            if (initial != null) {
                notifyDefaultInterface(cm, initial, listener);
            } else {
                StepLog.step(this, "初始默认接口：没找到可用非 VPN 网络，等系统回调");
            }
        } catch (Throwable ignored) {}
    }

    private boolean isUsableUnderlying(ConnectivityManager cm, Network network) {
        try {
            NetworkCapabilities caps = cm.getNetworkCapabilities(network);
            return caps != null
                    && caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                    && caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
                    && !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN);
        } catch (Throwable t) {
            return false;
        }
    }

    private int transportRank(ConnectivityManager cm, Network network) {
        try {
            NetworkCapabilities caps = cm.getNetworkCapabilities(network);
            if (caps == null) return 9;
            if (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) return 0;
            if (caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)) return 1;
            if (caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)) return 2;
            return 3;
        } catch (Throwable t) {
            return 9;
        }
    }

    private Network pickUnderlyingNetwork(ConnectivityManager cm) {
        try {
            Network active = cm.getActiveNetwork();
            if (active != null && isUsableUnderlying(cm, active)) {
                return active;
            }
        } catch (Throwable ignored) {}
        Network best = null;
        int bestRank = Integer.MAX_VALUE;
        try {
            for (Network network : cm.getAllNetworks()) {
                if (!isUsableUnderlying(cm, network)) continue;
                int rank = transportRank(cm, network);
                if (rank < bestRank) {
                    bestRank = rank;
                    best = network;
                }
            }
        } catch (Throwable ignored) {}
        return best;
    }

    private void notifyDefaultInterface(ConnectivityManager cm, Network network,
                                        InterfaceUpdateListener listener) {
        try {
            if (!isUsableUnderlying(cm, network)) {
                return; // VPN 自身或无互联网的网络绝不能当默认接口
            }
            LinkProperties lp = cm.getLinkProperties(network);
            if (lp == null || lp.getInterfaceName() == null) {
                return;
            }
            String name = lp.getInterfaceName();
            if (myInterfaces.contains(name) || name.startsWith("tun")) {
                return;
            }
            NetworkInterface ni = NetworkInterface.getByName(name);
            int index = ni != null ? ni.getIndex() : 0;
            if (index <= 0) return;
            // 去重：同一接口重复回调不再通知内核。旧版每次
            // onCapabilitiesChanged 都通知，内核每次都全量
            // UpdateInterfaces 枚举，翻转时还会 ResetNetwork。
            if (name.equals(currentDefaultInterface) && index == currentDefaultIndex) {
                return;
            }
            // 非最优网络不抢默认接口：蜂窝 capabilities 一变就把
            // 默认从 wlan0 翻到 rmnet 会引发内核 ResetNetwork。
            Network current = currentDefaultNetwork;
            if (current != null && !current.equals(network)
                    && isUsableUnderlying(cm, current)
                    && transportRank(cm, network) > transportRank(cm, current)) {
                return;
            }
            boolean expensive = false;
            try {
                NetworkCapabilities caps = cm.getNetworkCapabilities(network);
                expensive = caps != null && !caps.hasCapability(
                        NetworkCapabilities.NET_CAPABILITY_NOT_METERED);
            } catch (Throwable ignored) {}
            // 先通知内核、成功后才落账去重：旧版先落账再通知，
            // 内核侧找不到接口报错时 Java 因去重永不重报，内核
            // 永久 missing default interface 暂停拨号。
            listener.updateDefaultInterface(name, index, expensive, false);
            StepLog.step(this, "默认接口=" + name + "（非 VPN，index=" + index + "）");
            currentDefaultInterface = name;
            currentDefaultIndex = index;
            currentDefaultNetwork = network;
            // 告诉系统 VPN 的底层网络（官方 SFA 同款），
            // 系统连通性判断与底层切换才有依据。
            try { setUnderlyingNetworks(new Network[]{network}); }
            catch (Throwable ignored) {}
        } catch (Throwable t) {
            Log.w(TAG, "默认接口通知失败", t);
        }
    }

    @Override
    public void closeDefaultInterfaceMonitor(InterfaceUpdateListener listener) {
        if (networkCallback != null) {
            try {
                getSystemService(ConnectivityManager.class)
                        .unregisterNetworkCallback(networkCallback);
            } catch (Throwable ignored) {}
            networkCallback = null;
        }
        if (networkThread != null) {
            try { networkThread.quitSafely(); } catch (Throwable ignored) {}
            networkThread = null;
        }
        currentDefaultInterface = "";
        currentDefaultIndex = -1;
        currentDefaultNetwork = null;
    }

    @Override
    public NetworkInterfaceIterator getInterfaces() throws Exception {
        // 热路径：不记日志（0.1.23 刷屏教训），接口清单靠默认接口行核对。
        // 按接口名收集系统 DNS/网关（官方 SFA 同款来源：LinkProperties）
        java.util.Map<String, LinkProperties> lpByName = new java.util.HashMap<>();
        java.util.Map<String, Boolean> meteredByName = new java.util.HashMap<>();
        // 只报有默认路由的接口：旧版把所有 up 的非 tun 接口
        // （rmnet/dummy/p2p/clat）都报上去，默认接口为空/竞速时
        // 内核向全部接口 BindToInterface，放大 EPERM 黑洞面。
        java.util.Set<String> hasDefaultRoute = new java.util.HashSet<>();
        try {
            ConnectivityManager cm = getSystemService(ConnectivityManager.class);
            for (Network network : cm.getAllNetworks()) {
                if (!isUsableUnderlying(cm, network)) continue;
                LinkProperties lp = cm.getLinkProperties(network);
                if (lp != null && lp.getInterfaceName() != null) {
                    lpByName.put(lp.getInterfaceName(), lp);
                    for (android.net.RouteInfo route : lp.getRoutes()) {
                        if (route.isDefaultRoute()) {
                            hasDefaultRoute.add(lp.getInterfaceName());
                        }
                    }
                    NetworkCapabilities caps = cm.getNetworkCapabilities(network);
                    meteredByName.put(lp.getInterfaceName(), caps != null
                            && !caps.hasCapability(
                                    NetworkCapabilities.NET_CAPABILITY_NOT_METERED));
                }
            }
        } catch (Throwable ignored) {}
        List<io.nekohasekai.libbox.NetworkInterface> result = new ArrayList<>();
        for (NetworkInterface ni : Collections.list(NetworkInterface.getNetworkInterfaces())) {
            // 自有 TUN 不报给内核，避免它被当成可用出站接口选中回环。
            if (myInterfaces.contains(ni.getName())
                    || (ni.getName() != null && ni.getName().startsWith("tun"))) {
                continue;
            }
            io.nekohasekai.libbox.NetworkInterface item =
                    new io.nekohasekai.libbox.NetworkInterface();
            item.setIndex(ni.getIndex());
            try { item.setMTU(ni.getMTU()); } catch (Throwable t) { item.setMTU(1500); }
            item.setName(ni.getName());
            // 关键：libbox 用 netip.MustParsePrefix 解析地址，必须带前缀长度
            // （如 192.168.1.5/24），裸 IP 会直接 panic 崩进程（0.1.19 真机确证）。
            List<String> addresses = new ArrayList<>();
            for (InterfaceAddress ia : ni.getInterfaceAddresses()) {
                InetAddress addr = ia.getAddress();
                if (addr == null) continue;
                String h = addr.getHostAddress();
                if (h == null) continue;
                int z = h.indexOf('%');
                if (z >= 0) h = h.substring(0, z);
                int prefix = ia.getNetworkPrefixLength();
                int maxPrefix = h.contains(":") ? 128 : 32;
                if (prefix < 0 || prefix > maxPrefix) prefix = maxPrefix;
                addresses.add(h + "/" + prefix);
            }
            // lo 与无地址接口不报：默认接口为空时内核会拿清单里
            // 全部接口竞速拨号，lo/dummy 只会添乱与误判。
            boolean loopback = false;
            boolean up = false;
            try { loopback = ni.isLoopback(); up = ni.isUp(); }
            catch (Throwable ignored) {}
            if (loopback || !up || addresses.isEmpty()
                    || !hasDefaultRoute.contains(ni.getName())) {
                continue;
            }
            item.setAddresses(new StringListIterator(addresses));
            int flags = 0;
            try {
                if (ni.isUp()) flags |= 1 | 64; // IFF_UP | IFF_RUNNING
                if (ni.isLoopback()) flags |= 8; // IFF_LOOPBACK
                if (ni.supportsMulticast()) flags |= 4096; // IFF_MULTICAST
                if (ni.isPointToPoint()) flags |= 16; // IFF_POINTOPOINT
            } catch (Throwable ignored) {}
            item.setFlags(flags);
            String name = ni.getName() == null ? "" : ni.getName();
            if (name.startsWith("wlan")) {
                item.setType(Libbox.InterfaceTypeWIFI);
            } else if (name.startsWith("rmnet") || name.startsWith("ccmni")
                    || name.startsWith("pdp") || name.startsWith("v4-rmnet")) {
                item.setType(Libbox.InterfaceTypeCellular);
            } else if (name.startsWith("eth")) {
                item.setType(Libbox.InterfaceTypeEthernet);
            } else {
                item.setType(Libbox.InterfaceTypeOther);
            }
            List<String> dns = new ArrayList<>();
            List<String> gateways = new ArrayList<>();
            LinkProperties lp = lpByName.get(name);
            if (lp != null) {
                for (InetAddress d : lp.getDnsServers()) {
                    String h = d.getHostAddress();
                    if (h != null) { int z = h.indexOf('%'); if (z >= 0) h = h.substring(0, z); dns.add(h); }
                }
                for (android.net.RouteInfo route : lp.getRoutes()) {
                    if (route.isDefaultRoute() && route.getGateway() != null) {
                        String h = route.getGateway().getHostAddress();
                        if (h != null) { int z = h.indexOf('%'); if (z >= 0) h = h.substring(0, z); gateways.add(h); }
                    }
                }
            }
            item.setDNSServer(new StringListIterator(dns));
            item.setGateway(new StringListIterator(gateways));
            Boolean metered = meteredByName.get(name);
            item.setMetered(metered != null && metered);
            result.add(item);
        }
        return new NetworkInterfaceListIterator(result);
    }

    @Override
    public void sendNotification(io.nekohasekai.libbox.Notification notification) {
        try {
        NotificationManager nm = getSystemService(NotificationManager.class);
        Notification.Builder builder = Build.VERSION.SDK_INT >= 26
                ? new Notification.Builder(this, "linkgo")
                : new Notification.Builder(this);
        nm.notify(notification.getIdentifier().hashCode(), builder
                .setContentTitle(notification.getTitle())
                .setContentText(notification.getBody())
                .setSmallIcon(android.R.drawable.stat_sys_warning).build());
        } catch (Throwable ignored) {}
    }

    @Override
    public void cancelNotification(String identifier, int typeID) {
        getSystemService(NotificationManager.class).cancel(identifier.hashCode());
    }

    // ---------- PlatformInterface 其余回调：spike 降级实现 ----------

    @Override
    public LocalDNSTransport localDNSTransport() {
        // 返回空：配置不用 local DNS；不记日志防刷屏。
        // spike 返回空：配置里不能用 type=local 的 DNS。正式版须用
        // android.net.DnsResolver 实现（SFA 同款路径）。
        return null;
    }

    /**
     * 分应用识别。安卓上内核恒开 find_process（router.go:
     * needFindProcess = ... || IsAndroid && platformInterface != nil），
     * 配置里关不掉、也没有 process 规则可删，所以必须实现。
     * 旧版抛错不会判死连接（route/process_cache.go searchProcessInfo
     * 失败只记日志后 return，连接照常路由），但每条连接都抛错+
     * StepLog fsync 刷屏。实现顺序：API29+ 官方
     * ConnectivityManager.getConnectionOwnerUid（SFA 同款）→
     * libbox 自带 procfs 兜底 → 返回空 owner（userId=-1，内核按
     * 未识别处理，不报错、不刷日志）。
     */
    @Override
    public ConnectionOwner findConnectionOwner(int ipProtocol, String sourceAddress,
                                               int sourcePort, String destinationAddress,
                                               int destinationPort) {
        OWNER_COUNT.incrementAndGet();
        int uid = -1;
        if (Build.VERSION.SDK_INT >= 29) {
            try {
                ConnectivityManager cm = getSystemService(ConnectivityManager.class);
                uid = cm.getConnectionOwnerUid(ipProtocol,
                        new java.net.InetSocketAddress(
                                InetAddress.getByName(sourceAddress), sourcePort),
                        new java.net.InetSocketAddress(
                                InetAddress.getByName(destinationAddress), destinationPort));
            } catch (Throwable ignored) {}
        }
        if (uid < 0) {
            try {
                ConnectionOwner owner = Libbox.findConnectionOwner(ipProtocol,
                        sourceAddress, sourcePort, destinationAddress, destinationPort);
                if (owner != null && owner.getUserId() >= 0) {
                    uid = owner.getUserId();
                }
            } catch (Throwable ignored) {}
        }
        ConnectionOwner result = new ConnectionOwner();
        result.setUserId(uid);
        result.setUserName("");
        result.setProcessPath("");
        if (uid >= 0) {
            try {
                String[] packages = getPackageManager().getPackagesForUid(uid);
                if (packages != null && packages.length > 0) {
                    result.setAndroidPackageNames(
                            new StringListIterator(java.util.Arrays.asList(packages)));
                }
            } catch (Throwable ignored) {}
        }
        if (!ownerLogged) {
            ownerLogged = true;
            StepLog.step(this, "分应用识别已生效（首次 uid=" + uid
                    + "，后续同类回调不再记日志）");
        }
        return result;
    }

    @Override public boolean underNetworkExtension() { return false; }
    @Override public boolean underAppStore() { return false; }
    @Override public boolean includeAllNetworks() { return false; }
    @Override public WIFIState readWIFIState() { return null; } // 内核对空值有兜底（service.go ReadWIFIState）
    @Override public void clearDNSCache() { }
    @Override public void startNeighborMonitor(NeighborUpdateListener listener) { }
    @Override public void closeNeighborMonitor(NeighborUpdateListener listener) { }
    @Override public void registerMyInterface(String name) {
        // 旧版空实现：内核告知的自有 TUN 名被丢弃，监控无从排除自己。
        if (name != null && !name.isEmpty()) {
            myInterfaces.add(name);
            StepLog.step(this, "内核登记自有 TUN 接口=" + name);
        }
    }
    @Override public boolean usePlatformShell() { return false; }
    @Override public void checkPlatformShell() throws Exception {
        throw new UnsupportedOperationException("spike 不支持平台 Shell");
    }
    @Override
    public ShellSession openShellSession(PlatformUser user, String command,
                                         StringIterator environ, String term,
                                         int rows, int cols) throws Exception {
        throw new UnsupportedOperationException("spike 不支持 Shell 会话");
    }
    @Override public PlatformUser lookupUser(String username) throws Exception {
        throw new UnsupportedOperationException("spike 不支持 lookupUser");
    }
    @Override public String lookupSFTPServer() throws Exception {
        throw new UnsupportedOperationException("spike 不支持 SFTP");
    }
    @Override public String readSystemSSHHostKey() throws Exception {
        throw new UnsupportedOperationException("spike 不支持 SSH 主机密钥");
    }
    @Override public String tailscaleHostname() { return ""; }
    @Override public boolean usePlatformBridge() { return false; }
    @Override public BridgeSession createBridge(BridgeOptions options) throws Exception {
        throw new UnsupportedOperationException("spike 不支持 Bridge");
    }

    // ---------- CommandServerHandler ----------

    @Override public void serviceStop() {
        new Thread(() -> { stopTunnel(); stopSelf(); }, "linkgo-service-stop").start();
    }
    @Override public void serviceReload() { }
    @Override public SystemProxyStatus getSystemProxyStatus() {
        SystemProxyStatus status = new SystemProxyStatus();
        status.setAvailable(false);
        status.setEnabled(false);
        return status;
    }
    @Override public void setSystemProxyEnabled(boolean enabled) throws Exception {
        throw new UnsupportedOperationException("安卓无系统代理开关");
    }
    @Override public void triggerNativeCrash() { }
    @Override public void writeDebugMessage(String message) { Log.d(TAG, message); if (message != null && message.length() < 300) addLog(message); }
    @Override public int connectSSHAgent() throws Exception {
        throw new UnsupportedOperationException("spike 不支持 SSH Agent");
    }

    // ---------- CommandClientHandler（内核日志订阅） ----------

    @Override public void writeLogs(LogIterator messageList) {
        try {
            while (messageList != null && messageList.hasNext()) {
                LogEntry entry = messageList.next();
                if (entry != null) addKernelLog(entry.getLevel(), entry.getMessage());
            }
        } catch (Throwable ignored) {}
    }
    @Override public void clearLogs() {
        synchronized (LinkVpnService.class) { KERNEL_LOGS.clear(); }
    }
    @Override public void connected() {
        StepLog.step(this, "内核日志流已连接");
    }
    @Override public void disconnected(String message) {
        // 旧版空实现：日志流死了完全无痕。记录并在仍连接时重连
        // （最多 5 次，间隔 2 秒），重连仍在服务启动后订阅。
        StepLog.step(this, "内核日志流断开：" + message);
        commandClient = null;
        if ((running || connecting) && logReconnects < 5) {
            logReconnects++;
            new Thread(() -> {
                try { Thread.sleep(2000); } catch (InterruptedException e) { return; }
                if (running || connecting) subscribeKernelLogs();
            }, "linkgo-log-reconnect").start();
        }
    }
    @Override public void setDefaultLogLevel(int level) { }
    @Override public void initializeClashMode(StringIterator modeList, String currentMode) { }
    @Override public void updateClashMode(String newMode) { }
    @Override public void writeConnectionEvents(io.nekohasekai.libbox.ConnectionEvents events) {
        try {
            if (events == null) return;
            io.nekohasekai.libbox.ConnectionEventIterator it = events.iterator();
            while (it != null && it.hasNext()) {
                io.nekohasekai.libbox.ConnectionEvent event = it.next();
                if (event == null) continue;
                if (event.getType() == Libbox.ConnectionEventNew) {
                    CONN_NEW.incrementAndGet();
                }
                if (event.getDownlinkDelta() > 0 && event.getID() != null) {
                    CONN_DOWNLINK_IDS.add(event.getID());
                }
            }
        } catch (Throwable ignored) {}
    }
    @Override public void writeGroups(io.nekohasekai.libbox.OutboundGroupIterator message) { }
    @Override public void writeOutbounds(io.nekohasekai.libbox.OutboundGroupItemIterator message) { }
    @Override public void writeStatus(io.nekohasekai.libbox.StatusMessage message) { }

    // ---------- 迭代器小工具 ----------

    static class StringListIterator implements StringIterator {
        private final List<String> values;
        private int index;
        StringListIterator(List<String> values) { this.values = values; }
        @Override public int len() { return values.size(); }
        @Override public boolean hasNext() { return index < values.size(); }
        @Override public String next() { return values.get(index++); }
    }

    static class NetworkInterfaceListIterator implements NetworkInterfaceIterator {
        private final List<io.nekohasekai.libbox.NetworkInterface> values;
        private int index;
        NetworkInterfaceListIterator(List<io.nekohasekai.libbox.NetworkInterface> values) {
            this.values = values;
        }
        @Override public boolean hasNext() { return index < values.size(); }
        @Override public io.nekohasekai.libbox.NetworkInterface next() {
            return values.get(index++);
        }
    }
}
