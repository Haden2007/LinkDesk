package com.limelight;

import android.Manifest;
import android.app.Activity;
import android.content.ContentResolver;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.util.Base64;
import android.view.View;
import android.view.WindowManager;
import android.widget.TextView;

import com.google.zxing.BarcodeFormat;
import com.google.zxing.BinaryBitmap;
import com.google.zxing.DecodeHintType;
import com.google.zxing.RGBLuminanceSource;
import com.google.zxing.ReaderException;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;
import com.journeyapps.barcodescanner.BarcodeView;
import com.journeyapps.barcodescanner.CameraPreview;
import com.journeyapps.barcodescanner.DecoratedBarcodeView;
import com.journeyapps.barcodescanner.DefaultDecoderFactory;

import java.io.IOException;
import java.io.InputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.Collections;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.regex.Pattern;

/** Private, silent QR reader. Never put invitations in logs, saved state or the clipboard. */
public final class InvitationScanner extends Activity {
    static final String RESULT_CODE = "linkdesk.invitation";
    private static final int CAMERA = 1, IMAGE = 2;
    private static final Pattern FORMAT = Pattern.compile(
            "LD-[DFR]-[A-Za-z0-9_-]{24}[.][A-Za-z0-9_-]+([.][A-Za-z0-9_-]{43})?");
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private BarcodeView preview;
    private TextView message;
    private View permission, album;
    private boolean foreground, reading, delivering, picking, cameraActive;
    private String imageCode;

    // Do not pass arbitrary QR contents to the manual address or URL handlers.
    // The native connection layer still validates the full credential and endpoint.
    static String invitation(String raw) {
        if (raw == null) return null;
        String code = raw.trim();
        if (code.length() > 512 || !FORMAT.matcher(code).matches()) return null;
        int end = code.indexOf('.', 30);
        if (end < 0 && !code.startsWith("LD-D-")) return null;
        try {
            String endpoint = code.substring(30, end < 0 ? code.length() : end);
            byte[] bytes = Base64.decode(endpoint, Base64.URL_SAFE | Base64.NO_WRAP | Base64.NO_PADDING);
            String url = new String(bytes, StandardCharsets.UTF_8);
            URI uri = URI.create(url);
            if (uri.getHost() == null || uri.getRawUserInfo() != null ||
                    !url.equals("https://" + uri.getRawAuthority())) return null;
            return code;
        } catch (IllegalArgumentException e) {
            return null;
        }
    }

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        setContentView(R.layout.linkdesk_scanner);
        message = findViewById(R.id.scanMessage);
        permission = findViewById(R.id.scanPermission);
        album = findViewById(R.id.scanAlbum);
        findViewById(R.id.scanCancel).setOnClickListener(v -> finish());
        DecoratedBarcodeView view = findViewById(R.id.scanPreview);
        view.setStatusText("");
        preview = view.getBarcodeView();
        preview.setDecoderFactory(new DefaultDecoderFactory(Collections.singletonList(BarcodeFormat.QR_CODE)));
        preview.addStateListener(new CameraPreview.StateListener() {
            public void previewSized() {}
            public void previewStarted() {}
            public void previewStopped() {}
            public void cameraClosed() {}
            public void cameraError(Exception error) {
                cameraActive = false;
                if (foreground && !reading) unavailable();
            }
        });
        preview.decodeContinuous(result -> {
            if (!foreground || !cameraActive || picking || reading || delivering) return;
            String code = invitation(result.getText());
            if (code == null) message.setText(R.string.linkdesk_scan_invalid);
            else deliver(code);
        });
        permission.setOnClickListener(v -> requestCamera());
        album.setOnClickListener(v -> {
            picking = true;
            stopCamera();
            try {
                startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT)
                        .addCategory(Intent.CATEGORY_OPENABLE).setType("image/*"), IMAGE);
            } catch (android.content.ActivityNotFoundException e) {
                picking = false;
                message.setText(R.string.linkdesk_scan_error);
                startCamera();
            }
        });
        if (state == null && !allowed()) requestCamera();
    }

    private boolean allowed() {
        return Build.VERSION.SDK_INT < 23 || checkSelfPermission(Manifest.permission.CAMERA)
                == PackageManager.PERMISSION_GRANTED;
    }

    private void requestCamera() {
        if (allowed()) startCamera();
        else if (Build.VERSION.SDK_INT >= 23) requestPermissions(new String[]{Manifest.permission.CAMERA}, CAMERA);
    }

    @Override public void onRequestPermissionsResult(int request, String[] permissions, int[] grants) {
        super.onRequestPermissionsResult(request, permissions, grants);
        if (request == CAMERA) {
            if (allowed()) {
                message.setText(R.string.linkdesk_scan_hint);
                startCamera();
            } else unavailable();
        }
    }

    private void unavailable() {
        permission.setVisibility(View.VISIBLE);
        message.setText(R.string.linkdesk_scan_denied);
    }

    private void startCamera() {
        if (!foreground || reading || delivering || picking || cameraActive || isFinishing()) return;
        if (!allowed()) {
            permission.setVisibility(View.VISIBLE);
            return;
        }
        permission.setVisibility(View.GONE);
        cameraActive = true;
        preview.resume();
    }

    private void stopCamera() {
        if (cameraActive) {
            cameraActive = false;
            preview.pause();
        }
    }

    private void deliver(String code) {
        if (delivering || isFinishing() || isDestroyed()) return;
        delivering = true;
        stopCamera();
        setResult(RESULT_OK, new Intent().putExtra(RESULT_CODE, code));
        finish();
    }

    @Override protected void onResume() {
        super.onResume();
        foreground = true;
        if (imageCode != null) deliver(imageCode);
        else startCamera();
    }

    @Override protected void onPause() {
        foreground = false;
        stopCamera();
        super.onPause();
    }

    @Override protected void onDestroy() {
        worker.shutdownNow();
        super.onDestroy();
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request != IMAGE) return;
        picking = false;
        Uri uri = data == null ? null : data.getData();
        if (result != RESULT_OK || uri == null || !"content".equals(uri.getScheme())) {
            startCamera();
            return;
        }
        reading = true;
        album.setEnabled(false);
        message.setText(R.string.linkdesk_scan_reading);
        worker.execute(() -> {
            try {
                String value = readImage(getContentResolver(), uri);
                runOnUiThread(() -> imageRead(value, R.string.linkdesk_scan_invalid));
            } catch (IOException | RuntimeException e) {
                runOnUiThread(() -> imageRead(null, R.string.linkdesk_scan_error));
            }
        });
    }

    private void imageRead(String code, int error) {
        if (isFinishing() || isDestroyed()) return;
        reading = false;
        album.setEnabled(true);
        if (code == null) {
            message.setText(error);
            startCamera();
        } else if (foreground) deliver(code);
        else imageCode = code;
    }

    static String readImage(ContentResolver resolver, Uri uri) throws IOException {
        BitmapFactory.Options opts = new BitmapFactory.Options();
        opts.inJustDecodeBounds = true;
        try (InputStream input = resolver.openInputStream(uri)) {
            BitmapFactory.decodeStream(input, null, opts);
        }
        if (opts.outWidth <= 0 || opts.outHeight <= 0) throw new IOException();
        opts.inJustDecodeBounds = false;
        opts.inSampleSize = 1;
        while (Math.max(opts.outWidth, opts.outHeight) / opts.inSampleSize > 2560 ||
                (long) opts.outWidth * opts.outHeight / opts.inSampleSize / opts.inSampleSize > 4000000) {
            opts.inSampleSize *= 2;
        }
        Bitmap image;
        try (InputStream input = resolver.openInputStream(uri)) {
            image = BitmapFactory.decodeStream(input, null, opts);
        }
        if (image == null) throw new IOException();
        int w = image.getWidth(), h = image.getHeight();
        int[] pixels = new int[w * h];
        image.getPixels(pixels, 0, w, 0, 0, w, h);
        image.recycle();
        BinaryBitmap qr = new BinaryBitmap(new HybridBinarizer(new RGBLuminanceSource(w, h, pixels)));
        try {
            return invitation(new QRCodeReader().decode(qr, Collections.singletonMap(DecodeHintType.TRY_HARDER, true)).getText());
        } catch (ReaderException ignored) {
            return null;
        }
    }
}
