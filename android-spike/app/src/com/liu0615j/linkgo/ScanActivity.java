package com.liu0615j.linkgo;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Color;
import android.hardware.Camera;
import android.os.Bundle;
import android.view.Gravity;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.widget.FrameLayout;
import android.widget.TextView;
import android.widget.Toast;

import com.google.zxing.BinaryBitmap;
import com.google.zxing.DecodeHintType;
import com.google.zxing.MultiFormatReader;
import com.google.zxing.PlanarYUVLuminanceSource;
import com.google.zxing.Result;
import com.google.zxing.common.HybridBinarizer;

import java.util.EnumMap;
import java.util.EnumSet;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.atomic.AtomicBoolean;

import com.google.zxing.BarcodeFormat;

/**
 * 扫码导入：相机预览 + ZXing 只解二维码。扫到的内容只通过
 * Activity 结果回给 MainActivity 走现有导入链路，不显示、
 * 不写日志、不进数据页（可能含订阅链接/节点凭据）。
 * 用旧 Camera API：minSdk 24 / targetSdk 28 下够用且行为稳定。
 */
@SuppressWarnings("deprecation")
public class ScanActivity extends Activity implements SurfaceHolder.Callback {
    public static final String EXTRA_TEXT = "scannedText";

    private Camera camera;
    private SurfaceView surface;
    private final ExecutorService decoder = Executors.newSingleThreadExecutor();
    private final AtomicBoolean decoding = new AtomicBoolean(false);
    private final AtomicBoolean done = new AtomicBoolean(false);
    private final MultiFormatReader reader = new MultiFormatReader();

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        Map<DecodeHintType, Object> hints = new EnumMap<>(DecodeHintType.class);
        hints.put(DecodeHintType.POSSIBLE_FORMATS, EnumSet.of(BarcodeFormat.QR_CODE));
        hints.put(DecodeHintType.TRY_HARDER, Boolean.TRUE);
        reader.setHints(hints);

        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(Color.BLACK);
        surface = new SurfaceView(this);
        surface.getHolder().addCallback(this);
        root.addView(surface, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));
        TextView tip = new TextView(this);
        tip.setText("把订阅或节点的二维码对准画面中间");
        tip.setTextColor(Color.WHITE);
        tip.setTextSize(16);
        tip.setGravity(Gravity.CENTER);
        tip.setPadding(24, 24, 24, 24);
        FrameLayout.LayoutParams tipParams = new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.TOP);
        root.addView(tip, tipParams);
        setContentView(root);
    }

    @Override
    public void surfaceCreated(SurfaceHolder holder) {
        try {
            camera = Camera.open();
            if (camera == null) throw new IllegalStateException("没有可用相机");
            camera.setDisplayOrientation(90);
            camera.setPreviewDisplay(holder);
            Camera.Parameters params = camera.getParameters();
            if (params.getSupportedFocusModes().contains(
                    Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE)) {
                params.setFocusMode(Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE);
            }
            camera.setParameters(params);
            camera.setPreviewCallback((data, cam) -> {
                if (done.get() || !decoding.compareAndSet(false, true)) return;
                Camera.Size size = cam.getParameters().getPreviewSize();
                byte[] frame = data.clone();
                decoder.execute(() -> {
                    try {
                        String text = decode(frame, size.width, size.height);
                        if (text != null && done.compareAndSet(false, true)) {
                            runOnUiThread(() -> {
                                Intent result = new Intent();
                                result.putExtra(EXTRA_TEXT, text);
                                setResult(RESULT_OK, result);
                                finish();
                            });
                        }
                    } finally {
                        decoding.set(false);
                    }
                });
            });
            camera.startPreview();
        } catch (Throwable t) {
            Toast.makeText(this, "打开相机失败，请检查相机权限后再试",
                    Toast.LENGTH_LONG).show();
            finish();
        }
    }

    /** 预览帧是横向 YUV、显示旋转 90 度，解码前把亮度面转正。 */
    private String decode(byte[] data, int width, int height) {
        // 先按原方向试一次（个别机型预览帧已是竖向），再转 90 度试。
        String text = tryDecode(data, width, height);
        if (text != null) return text;
        byte[] rotated = new byte[width * height];
        for (int y = 0; y < height; y++) {
            for (int x = 0; x < width; x++) {
                rotated[x * height + (height - 1 - y)] = data[y * width + x];
            }
        }
        return tryDecode(rotated, height, width);
    }

    private String tryDecode(byte[] luminance, int width, int height) {
        try {
            PlanarYUVLuminanceSource source = new PlanarYUVLuminanceSource(
                    luminance, width, height, 0, 0, width, height, false);
            BinaryBitmap bitmap = new BinaryBitmap(new HybridBinarizer(source));
            Result result = reader.decodeWithState(bitmap);
            String text = result.getText();
            return text == null || text.trim().isEmpty() ? null : text.trim();
        } catch (Throwable t) {
            return null; // 没扫到就继续下一帧，不报错刷屏
        } finally {
            reader.reset();
        }
    }

    @Override
    public void surfaceChanged(SurfaceHolder holder, int format, int width, int height) {
    }

    @Override
    public void surfaceDestroyed(SurfaceHolder holder) {
        releaseCamera();
    }

    @Override
    protected void onPause() {
        super.onPause();
        releaseCamera();
    }

    @Override
    protected void onDestroy() {
        releaseCamera();
        decoder.shutdownNow();
        super.onDestroy();
    }

    private void releaseCamera() {
        if (camera != null) {
            try { camera.setPreviewCallback(null); } catch (Throwable ignored) {}
            try { camera.stopPreview(); } catch (Throwable ignored) {}
            try { camera.release(); } catch (Throwable ignored) {}
            camera = null;
        }
    }
}
