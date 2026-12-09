package io.github.flexit01.fpt;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Color;
import android.hardware.Camera;
import android.os.Bundle;
import android.os.Handler;
import android.os.HandlerThread;
import android.view.Gravity;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.widget.FrameLayout;
import android.widget.TextView;
import android.widget.Toast;

import com.google.zxing.BarcodeFormat;
import com.google.zxing.BinaryBitmap;
import com.google.zxing.DecodeHintType;
import com.google.zxing.PlanarYUVLuminanceSource;
import com.google.zxing.Result;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;

import java.util.EnumMap;
import java.util.List;
import java.util.Map;

/** QR-Code der fpt-Fernbedienung mit der Kamera lesen (ZXing). Liefert den Link an MainActivity. */
@SuppressWarnings("deprecation")
public class ScanActivity extends Activity implements SurfaceHolder.Callback, Camera.PreviewCallback {
    private Camera cam;
    private SurfaceHolder holder;
    private HandlerThread worker;
    private Handler work;
    private volatile boolean busy, done;
    private int w, h;
    private final QRCodeReader reader = new QRCodeReader();
    private final Map<DecodeHintType, Object> hints = new EnumMap<DecodeHintType, Object>(DecodeHintType.class);
    private long lastHint;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        hints.put(DecodeHintType.POSSIBLE_FORMATS, java.util.Collections.singletonList(BarcodeFormat.QR_CODE));
        hints.put(DecodeHintType.TRY_HARDER, Boolean.TRUE);
        FrameLayout f = new FrameLayout(this);
        f.setBackgroundColor(Color.BLACK);
        SurfaceView sv = new SurfaceView(this);
        f.addView(sv);
        TextView t = new TextView(this);
        t.setText(L.t("QR-Code der fpt-Fernbedienung ins Bild halten", "Point the camera at the fpt remote QR code"));
        t.setTextColor(Color.WHITE);
        t.setTextSize(18);
        t.setBackgroundColor(0x99000000);
        t.setPadding(40, 30, 40, 30);
        t.setGravity(Gravity.CENTER);
        f.addView(t, new FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM));
        setContentView(f);
        holder = sv.getHolder();
        holder.addCallback(this);
        worker = new HandlerThread("qr");
        worker.start();
        work = new Handler(worker.getLooper());
        if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[] {Manifest.permission.CAMERA}, 1);
        }
    }

    @Override
    public void onRequestPermissionsResult(int req, String[] p, int[] r) {
        if (r.length > 0 && r[0] == PackageManager.PERMISSION_GRANTED) {
            if (holder.getSurface() != null && holder.getSurface().isValid()) start();
        } else {
            Toast.makeText(this, L.t("Ohne Kamera kein Scannen – Link stattdessen einfügen.", "No scanning without the camera – paste the link instead."), Toast.LENGTH_LONG).show();
            finish();
        }
    }

    private void start() {
        if (cam != null || checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) return;
        try {
            cam = Camera.open();
            if (cam == null) throw new RuntimeException("keine Rückkamera");
            Camera.Parameters p = cam.getParameters();
            Camera.Size best = null;
            List<Camera.Size> sizes = p.getSupportedPreviewSizes();
            for (Camera.Size s : sizes) {
                if (best == null || Math.abs(s.width * s.height - 1280 * 720) < Math.abs(best.width * best.height - 1280 * 720)) best = s;
            }
            if (best != null) p.setPreviewSize(best.width, best.height);
            if (p.getSupportedFocusModes().contains(Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE)) {
                p.setFocusMode(Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE);
            } else if (p.getSupportedFocusModes().contains(Camera.Parameters.FOCUS_MODE_AUTO)) {
                p.setFocusMode(Camera.Parameters.FOCUS_MODE_AUTO);
            }
            cam.setParameters(p);
            Camera.Size s = cam.getParameters().getPreviewSize();
            w = s.width;
            h = s.height;
            cam.setDisplayOrientation(90);
            cam.setPreviewDisplay(holder);
            cam.setPreviewCallback(this);
            cam.startPreview();
        } catch (Exception e) {
            Toast.makeText(this, L.t("Kamera nicht verfügbar: ", "Camera not available: ") + e.getMessage(), Toast.LENGTH_LONG).show();
            finish();
        }
    }

    private void stop() {
        if (cam != null) {
            cam.setPreviewCallback(null);
            cam.stopPreview();
            cam.release();
            cam = null;
        }
    }

    @Override
    public void onPreviewFrame(final byte[] data, Camera c) {
        if (busy || done) return;
        busy = true;
        final int fw = w, fh = h;
        work.post(new Runnable() {
            public void run() {
                String text = null;
                try {
                    PlanarYUVLuminanceSource src = new PlanarYUVLuminanceSource(data, fw, fh, 0, 0, fw, fh, false);
                    Result r = reader.decode(new BinaryBitmap(new HybridBinarizer(src)), hints);
                    text = r.getText();
                } catch (Exception ignored) {
                } finally {
                    reader.reset();
                }
                if (text != null) found(text);
                busy = false;
            }
        });
    }

    private void found(final String text) {
        runOnUiThread(new Runnable() {
            public void run() {
                if (done) return;
                if (Link.parse(text) == null) {
                    if (System.currentTimeMillis() - lastHint > 3000) {
                        lastHint = System.currentTimeMillis();
                        Toast.makeText(ScanActivity.this, L.t("Das ist kein QR-Code der fpt-Fernbedienung.", "This is not an fpt remote QR code."), Toast.LENGTH_SHORT).show();
                    }
                    return;
                }
                done = true;
                setResult(RESULT_OK, new Intent().putExtra("url", text));
                finish();
            }
        });
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (holder.getSurface() != null && holder.getSurface().isValid()) start();
    }

    @Override
    protected void onPause() {
        super.onPause();
        stop();
    }

    @Override
    protected void onDestroy() {
        super.onDestroy();
        worker.quit();
    }

    public void surfaceCreated(SurfaceHolder sh) {
        start();
    }

    public void surfaceChanged(SurfaceHolder sh, int f, int a, int b) { }

    public void surfaceDestroyed(SurfaceHolder sh) {
        stop();
    }
}
