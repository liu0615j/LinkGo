package com.liu0615j.linkgo;

import android.content.Context;
import java.io.File;
import java.io.FileWriter;
import java.io.PrintWriter;
import java.io.StringWriter;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;

/** 崩溃/失败日志落盘，数据页显示；不记录订阅链接与节点凭据。 */
public final class CrashLog {
    private static volatile boolean installed;
    private CrashLog() {}
    public static synchronized void install(Context ctx) {
        if (installed) return;
        installed = true;
        final File file = new File(ctx.getFilesDir(), "crash.log");
        Thread.UncaughtExceptionHandler prev = Thread.getDefaultUncaughtExceptionHandler();
        Thread.setDefaultUncaughtExceptionHandler((t, e) -> {
            append(file, "未捕获异常（线程 " + t.getName() + "）", e);
            if (prev != null) prev.uncaughtException(t, e);
        });
    }
    public static void record(Context ctx, String where, Throwable e) {
        append(new File(ctx.getFilesDir(), "crash.log"), where, e);
    }
    private static synchronized void append(File file, String where, Throwable e) {
        try {
            StringWriter sw = new StringWriter();
            if (e != null) e.printStackTrace(new PrintWriter(sw));
            String ts = new SimpleDateFormat("MM-dd HH:mm:ss", Locale.CHINA).format(new Date());
            try (FileWriter w = new FileWriter(file, true)) {
                w.write(ts + " " + where + "\n" + sw + "\n");
            }
            if (file.length() > 65536) {
                byte[] b = Files.readAllBytes(file.toPath());
                Files.write(file.toPath(), java.util.Arrays.copyOfRange(b, b.length - 32768, b.length));
            }
        } catch (Throwable ignored) {}
    }
    public static String read(Context ctx) {
        try {
            File f = new File(ctx.getFilesDir(), "crash.log");
            if (!f.exists()) return "（暂无崩溃记录）";
            String s = new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8);
            return s.length() > 6000 ? s.substring(s.length() - 6000) : s;
        } catch (Throwable t) { return "（崩溃日志读取失败）"; }
    }
}
