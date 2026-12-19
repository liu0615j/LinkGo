package com.liu0615j.linkgo;

import android.content.Context;
import java.io.File;
import java.io.FileOutputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;

/** 连接步骤日志：每步同步落盘+fsync，进程被 native 崩溃带走后仍能看到卡在哪步。
 *  只记步骤名，不记订阅链接/节点凭据/配置内容。 */
public final class StepLog {
    private StepLog() {}
    private static volatile String lastStep = "";
    /** 最近一步（内存版，供首页连接中/超时时直接显示卡在哪一步）。 */
    public static String lastStep() { return lastStep; }
    public static synchronized void step(Context ctx, String msg) {
        lastStep = msg;
        try {
            File f = new File(ctx.getFilesDir(), "steps.log");
            String ts = new SimpleDateFormat("HH:mm:ss.SSS", Locale.CHINA).format(new Date());
            try (FileOutputStream out = new FileOutputStream(f, true)) {
                out.write((ts + " " + msg + "\n").getBytes(StandardCharsets.UTF_8));
                out.flush();
                out.getFD().sync();
            }
            if (f.length() > 32768) {
                byte[] b = Files.readAllBytes(f.toPath());
                Files.write(f.toPath(), java.util.Arrays.copyOfRange(b, b.length - 16384, b.length));
            }
        } catch (Throwable ignored) {}
    }
    public static synchronized void clear(Context ctx) {
        lastStep = "";
        try { Files.deleteIfExists(new File(ctx.getFilesDir(), "steps.log").toPath()); }
        catch (Throwable ignored) {}
    }
    public static String read(Context ctx) {
        try {
            File f = new File(ctx.getFilesDir(), "steps.log");
            if (!f.exists()) return "（暂无步骤记录）";
            String s = new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8);
            return s.length() > 4000 ? s.substring(s.length() - 4000) : s;
        } catch (Throwable t) { return "（步骤日志读取失败）"; }
    }
    /** libbox Setup 把 Go panic/stderr 重定向到 working/CrashReport-<source>.log。 */
    public static String readNativeCrash(Context ctx) {
        StringBuilder sb = new StringBuilder();
        File dir = new File(ctx.getFilesDir(), "working");
        File[] files = dir.listFiles((d, n) -> n.startsWith("CrashReport"));
        if (files == null || files.length == 0) return "（暂无 native 崩溃报告）";
        for (File f : files) {
            try {
                if (f.length() == 0) continue;
                String s = new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8);
                sb.append("[").append(f.getName()).append("]\n");
                sb.append(s.length() > 4000 ? s.substring(s.length() - 4000) : s).append("\n");
            } catch (Throwable ignored) {}
        }
        return sb.length() == 0 ? "（native 崩溃报告为空）" : sb.toString();
    }
}
