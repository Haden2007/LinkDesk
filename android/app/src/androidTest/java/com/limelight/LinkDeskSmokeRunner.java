package com.limelight;

import android.Manifest;
import android.app.Activity;
import android.app.Instrumentation;
import android.content.Context;
import android.content.pm.PackageManager;
import android.content.res.Configuration;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.Color;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.util.Base64;
import android.view.ContextThemeWrapper;
import android.view.LayoutInflater;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.SeekBar;
import android.widget.Switch;
import android.widget.TextView;

import com.google.zxing.BarcodeFormat;
import com.google.zxing.common.BitMatrix;
import com.google.zxing.qrcode.QRCodeWriter;
import com.limelight.nvstream.NvConnection;
import com.limelight.nvstream.StreamConfiguration;
import com.limelight.nvstream.http.ComputerDetails;
import com.limelight.nvstream.http.NvHTTP;
import com.limelight.preferences.PreferenceConfiguration;
import com.limelight.utils.LinkDeskDirect;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Locale;
import java.util.concurrent.atomic.AtomicReference;

/** Offline test APK only. No real host, camera, microphone, audio output or production account. */
public final class LinkDeskSmokeRunner extends Instrumentation {
    private String synthetic;
    @Override public void onCreate(Bundle args) {
        super.onCreate(args);
        synthetic = args == null ? null : args.getString("synthetic");
        start();
    }

    @Override public void onStart() {
        Bundle result = new Bundle();
        try {
            check("ranchu".equals(Build.HARDWARE) || "goldfish".equals(Build.HARDWARE), "Emulator required");
            Context app = getTargetContext();
            check(Build.VERSION.SDK_INT >= 23 && app.checkSelfPermission(Manifest.permission.RECORD_AUDIO)
                    == PackageManager.PERMISSION_DENIED, "Use an emulator without microphone permission");
            check(app.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_DENIED, "Camera permission");
            check(LinkDeskDirect.isAvailable() && !LinkDeskDirect.isConnected(), "Expected idle direct library");
            LinkDeskDirect.initialize(app);
            check(LinkDeskDirect.hasFallback(app), "Missing executable iroh helper");
            if (synthetic != null) {
                testSyntheticCall(app, synthetic);
                result.putString("stream", "PASS synthetic voice " + synthetic);
                finish(Activity.RESULT_OK, result);
                return;
            }
            try {
                LinkDeskDirect.startTalkOnly("LD-I1-invalid", () -> true);
                throw new AssertionError("Unsupported code accepted");
            } catch (LinkDeskDirect.TalkException expected) {
                check(expected.state == 4 && !LinkDeskDirect.isConnected(), "Unexpected voice state");
            }
            try {
                new NvHTTP(new ComputerDetails.AddressTuple(LinkDeskDirect.ADDRESS, NvHTTP.DEFAULT_HTTP_PORT),
                        0, "synthetic", null, null);
                throw new AssertionError("Stale bridge accepted");
            } catch (IOException expected) {
                check(LinkDeskDirect.activeTunnel() == 0, "No live bridge may be reused");
            }
            check(LinkDeskDirect.nativeVoiceStart(1) == 0 && LinkDeskDirect.nativeVoiceStart(2) == 0,
                    "Voice must require a connection");
            check(LinkDeskDirect.nativeVoiceState(81) == 0, "Unknown voice handle");
            check(!LinkDeskDirect.nativeVoiceWrite(81, null) && !LinkDeskDirect.nativeVoiceRead(81, null), "Null PCM");
            check(!LinkDeskDirect.nativeVoiceWrite(81, new byte[638]) &&
                    !LinkDeskDirect.nativeVoiceRead(81, new byte[642]), "Invalid PCM frame length");
            check(!LinkDeskDirect.nativeVoiceWrite(81, new byte[640]) &&
                    !LinkDeskDirect.nativeVoiceRead(81, new byte[640]), "Stale voice handle");
            LinkDeskDirect.nativeVoiceStop(81);
            com.limelight.utils.VoiceProofSmokeTest.run(app);
            check(LinkDeskDirect.nativeClipboardStart(false, null) == 0 &&
                    LinkDeskDirect.nativeClipboardStart(true, new byte[] {65}) == 0, "Clipboard without connection");
            check(LinkDeskDirect.nativeClipboardStart(true, null) == 0 &&
                    LinkDeskDirect.nativeClipboardStart(true, new byte[StreamClipboard.MAX_BYTES + 1]) == 0,
                    "Invalid clipboard lengths");
            check(LinkDeskDirect.nativeClipboardPoll(0, null) == StreamClipboard.FAILED &&
                    LinkDeskDirect.nativeClipboardPoll(81, new byte[1]) == StreamClipboard.FAILED,
                    "Clipboard must refuse a stale handle");
            LinkDeskDirect.nativeClipboardCancel(81);
            com.limelight.utils.RouteStoreTest.run(app);
            testQr(app);
            AtomicReference<Throwable> failure = new AtomicReference<>();
            runOnMainSync(() -> {
                try {
                    testViews(app, Locale.SIMPLIFIED_CHINESE, "zh");
                    testViews(app, Locale.ENGLISH, "en");
                } catch (Throwable t) {
                    failure.set(t);
                }
            });
            if (failure.get() != null) throw failure.get();
            check(app.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_DENIED,
                    "Microphone permission changed");
            result.putString("stream", "PASS offline JNI, stale bridge rejection, route migration, QR prompts and decoding, watch mode, double tap, virtual mouse, quality, clipboard and voice lifecycle");
            finish(Activity.RESULT_OK, result);
        } catch (Throwable failure) {
            result.putString("stream", "FAIL " + android.util.Log.getStackTraceString(failure));
            finish(Activity.RESULT_CANCELED, result);
        }
    }

    // Explicit opt-in on a disposable emulator. The fixture sends no audio and
    // consumes a short-lived test invitation from the app sandbox, never argv.
    private static void testSyntheticCall(Context app, String mode) throws Exception {
        check(Arrays.asList("direct", "relay", "deny").contains(mode), "Unknown fixture");
        File source = new File(app.getFilesDir(), "test-voice.invite");
        byte[] bytes = new byte[513];
        int count;
        try (java.io.DataInputStream in = new java.io.DataInputStream(new java.io.FileInputStream(source))) {
            count = (int) source.length();
            check(count > 0 && count <= 512, "Unexpected invitation length");
            in.readFully(bytes, 0, count);
        } finally {
            source.delete();
        }
        boolean[] fallback = {false};
        long generation;
        try {
            generation = LinkDeskDirect.startTalkOnly(new String(bytes, 0, count, StandardCharsets.US_ASCII),
                    () -> true, () -> fallback[0] = true);
        } catch (LinkDeskDirect.TalkException refused) {
            check("deny".equals(mode) && refused.state == 3, "Unexpected voice result " + refused.state +
                    ", fallback=" + fallback[0]);
            return;
        } finally {
            Arrays.fill(bytes, (byte) 0);
        }
        int id = LinkDeskDirect.startTalkVoice(generation);
        try {
            check(id > 0 && !"deny".equals(mode), "Unexpected voice acceptance");
            check(!LinkDeskDirect.isConnected() && LinkDeskDirect.activeTunnel() == 0, "Unexpected desktop tunnel");
            check(LinkDeskDirect.nativeClipboardStart(false, null) == 0, "Clipboard exposed");
            check(!"relay".equals(mode) || fallback[0], "Missing fallback");
            byte[] send = new byte[640], read = new byte[640], expected = new byte[640];
            Arrays.fill(send, (byte) 0x21);
            Arrays.fill(expected, (byte) 0x32);
            int received = 0;
            for (int i = 0; i < 200 && received < 3; i++) {
                check(LinkDeskDirect.nativeVoiceWrite(id, send), "Send failed");
                Thread.sleep(20);
                if (LinkDeskDirect.nativeVoiceRead(id, read)) {
                    check(Arrays.equals(read, expected), "Unexpected frame");
                    received++;
                }
            }
            check(received == 3, "Missing synthetic echo");
        } finally {
            LinkDeskDirect.stopTalkOnly(generation);
        }
        check(LinkDeskDirect.startTalkVoice(generation) == 0 &&
                !LinkDeskDirect.nativeVoiceWrite(id, new byte[640]), "Stale call survived");
    }

    private static void testQr(Context context) throws Exception {
        String endpoint = Base64.encodeToString("https://example.invalid".getBytes(StandardCharsets.UTF_8),
                Base64.URL_SAFE | Base64.NO_WRAP | Base64.NO_PADDING);
        String fake = "LD-F-AAAAAAAAAAAAAAAAAAAAAAAA." + endpoint + ".AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA";
        check(InvitationScanner.invitation(fake.substring(0, fake.length() - 1) + "B") == null,
                "Malformed invitation pin");
        for (String address : new String[]{"https://192.0.2.1:48108", "https://[2001:db8::17]:48108"}) {
            String host = Base64.encodeToString(address.getBytes(StandardCharsets.UTF_8),
                    Base64.URL_SAFE | Base64.NO_WRAP | Base64.NO_PADDING);
            String legacy = fake.replace("LD-F-", "LD-R-").replace(endpoint, host);
            check(legacy.equals(InvitationScanner.invitation(legacy)), "Local dual-stack invitation");
        }
        check(InvitationScanner.invitation("https://example.invalid") == null &&
                InvitationScanner.invitation("192.0.2.10") == null, "Do not accept URLs or IPs from a QR code");
        BitMatrix matrix = new QRCodeWriter().encode(fake, BarcodeFormat.QR_CODE, 480, 480);
        Bitmap image = Bitmap.createBitmap(480, 480, Bitmap.Config.ARGB_8888);
        int[] pixels = new int[480 * 480];
        for (int y = 0; y < 480; ++y) for (int x = 0; x < 480; ++x) {
            pixels[480 * y + x] = matrix.get(x, y) ? Color.BLACK : Color.WHITE;
        }
        image.setPixels(pixels, 0, 480, 0, 0, 480, 480);
        File file = File.createTempFile("qr-smoke", ".png", context.getCacheDir());
        try {
            save(image, file);
            check(fake.equals(InvitationScanner.readImage(context.getContentResolver(), Uri.fromFile(file))),
                    "Invitation QR decode");
        } finally {
            file.delete();
        }
    }

    private static void testViews(Context app, Locale locale, String key) throws IOException {
        Configuration config = new Configuration(app.getResources().getConfiguration());
        config.setLocale(locale);
        config.densityDpi = 240;
        Context context = new ContextThemeWrapper(app.createConfigurationContext(config), R.style.AppTheme);
        VoiceCallUiTest.run(context);
        LayoutInflater inflater = LayoutInflater.from(context);
        for (boolean addSheet : new boolean[]{true, false}) {
            View invitation = inflater.inflate(addSheet ? R.layout.linkdesk_connection_sheet :
                    R.layout.linkdesk_assistance_page, new FrameLayout(context), false);
            invitation.setVisibility(View.VISIBLE);
            int height = 1080;
            if (addSheet) {
                invitation.<TextView>findViewById(R.id.linkdeskSheetTitle).setText(R.string.linkdesk_connect_computer);
                invitation.findViewById(R.id.linkdeskSheetEntry).setVisibility(View.VISIBLE);
                invitation.measure(View.MeasureSpec.makeMeasureSpec(540, View.MeasureSpec.EXACTLY),
                        View.MeasureSpec.makeMeasureSpec(height, View.MeasureSpec.AT_MOST));
                height = invitation.getMeasuredHeight();
            } else {
                invitation.setBackgroundResource(R.color.linkdesk_background);
            }
            render(invitation, 540, height, (addSheet ? "add-" : "connect-") + key);
            ArrayList<View> notices = new ArrayList<>();
            invitation.findViewsWithText(notices, context.getString(R.string.linkdesk_assistance_hint),
                    View.FIND_VIEWS_WITH_TEXT);
            check(!notices.isEmpty() && notices.get(0).getHeight() > 0, "Before-scan pairing notice");
            TextView input = invitation.findViewById(addSheet ? R.id.linkdeskAddAddress : R.id.linkdeskAssistanceCode);
            View scan = invitation.findViewById(addSheet ? R.id.linkdeskSheetScan : R.id.linkdeskAssistanceScan);
            check(!input.isSaveEnabled(), "Invitation must stay out of saved state");
            check(input.getPaint().measureText(input.getHint().toString()) <= input.getWidth() -
                    input.getCompoundPaddingLeft() - input.getCompoundPaddingRight(), "Visible connection hint");
            check(scan.getHeight() >= 68 && scan.getTop() >= notices.get(0).getBottom(), "Scan after notice");
        }
        View detail = inflater.inflate(R.layout.linkdesk_device_detail, new FrameLayout(context), false);
        detail.setVisibility(View.VISIBLE);
        detail.<TextView>findViewById(R.id.linkdeskDetailName).setText("Studio PC");
        detail.<TextView>findViewById(R.id.linkdeskDetailStatus).setText(R.string.linkdesk_pc_status_online);
        detail.findViewById(R.id.linkdeskDetailViewOnly).setVisibility(View.VISIBLE);
        detail.findViewById(R.id.linkdeskDetailFiles).setVisibility(View.VISIBLE);
        render(detail, 540, 1080, "detail-" + key);
        check(detail.findViewById(R.id.linkdeskDetailViewOnly).getHeight() >= 68, "Watch tap target");

        FrameLayout game = new FrameLayout(context);
        inflater.inflate(R.layout.activity_game, game);
        check(game.findViewById(R.id.linkdeskVoiceBadge).getVisibility() == View.GONE, "No automatic voice session");
        check(!game.findViewById(R.id.linkdeskViewOnly).isSaveEnabled(), "Watch choice must precede view-state restore");
        game.findViewById(R.id.linkdeskStreamControls).setVisibility(View.VISIBLE);
        game.findViewById(R.id.linkdeskToolRail).setVisibility(View.VISIBLE);
        game.findViewById(R.id.linkdeskToolsToggle).setVisibility(View.GONE);
        game.findViewById(R.id.linkdeskOperationPanel).setVisibility(View.VISIBLE);
        game.findViewById(R.id.linkdeskOperationHome).setVisibility(View.GONE);
        game.findViewById(R.id.linkdeskOperationDetails).setVisibility(View.VISIBLE);
        game.findViewById(R.id.linkdeskVoicePage).setVisibility(View.VISIBLE);
        TextView section = game.findViewById(R.id.linkdeskOperationBack);
        section.setText(context.getString(R.string.linkdesk_stream_section_title, context.getString(R.string.linkdesk_voice_title)));
        render(game, 1152, 810, "voice-" + key);
        check(game.findViewById(R.id.linkdeskVoiceTalk).getHeight() >= 68, "Call tap target");
        check(game.<Button>findViewById(R.id.linkdeskStreamDisconnect).getLineCount() == 1,
                "Disconnect label must fit");
        VoicePanelTest.run(context, game);

        game.findViewById(R.id.linkdeskVoicePage).setVisibility(View.GONE);
        game.findViewById(R.id.linkdeskDisplayPage).setVisibility(View.VISIBLE);
        section.setText(context.getString(R.string.linkdesk_stream_section_title, context.getString(R.string.linkdesk_stream_display)));
        LinearLayout panel = game.findViewById(R.id.linkdeskQualityControls);
        PreferenceConfiguration settings = new PreferenceConfiguration();
        settings.width = 2560;
        settings.height = 1600;
        settings.fps = 120;
        settings.bitrate = 30000;
        settings.adaptiveRate = true;
        boolean[] applied = {false};
        new StreamQualityPanel(panel, settings, (size, fps, rate, adaptive) -> {
            check("2560x1600".equals(size) && fps == 120 && rate == 30000 && !adaptive, "Quality values");
            applied[0] = true;
        });
        render(game, 1152, 810, "quality-" + key);
        Button preset = first(panel, Button.class);
        check(preset != null && preset.getLayout() != null && preset.getText().length() > 0, "Visible preset");
        check(hasBrightText(preset), "Preset label rendered outside the button");
        check(preset.performClick() && preset.isSelected(), "Preset selection");
        Button apply = first(panel.getChildAt(panel.getChildCount() - 1), Button.class);
        check(apply != null && apply.isEnabled() && !applied[0] && settings.width == 2560 && settings.height == 1600,
                "Changing presets must only update the draft");
        Button nativeSize = (Button) ((LinearLayout) panel.getChildAt(2)).getChildAt(2);
        check(nativeSize.performClick() && !apply.isEnabled(), "Restore initial size");
        check(Arrays.equals(context.getResources().getStringArray(R.array.fps_values),
                new String[] {"30", "60", "90", "120", "144"}), "Frame rate options");
        Switch adaptive = first(panel, Switch.class);
        check(adaptive != null && adaptive.isChecked(), "Dynamic rate");
        SeekBar slider = first(panel, SeekBar.class);
        check(slider.getContentDescription().toString().contains(context.getString(R.string.linkdesk_quality_limit)),
                "Adaptive cap accessible label");
        adaptive.setChecked(false);
        check(slider.getContentDescription().toString().contains(context.getString(R.string.linkdesk_quality_rate)),
                "Fixed rate accessible label");
        check(apply.isEnabled(), "Quality apply");
        apply.performClick();
        check(applied[0], "Uncommitted quality switch");

        game.findViewById(R.id.linkdeskStreamControls).setVisibility(View.GONE);
        StreamConfiguration locked = new StreamConfiguration.Builder().setViewOnly(false, true).build();
        NvConnection connection = new NvConnection(context, null, 0, "", locked, null, null);
        connection.setViewOnly(false);
        check(connection.isViewOnly(), "Locked view only");
        layout(game, 1152, 810);
        TouchInputTest.run(context, game);
    }

    private static <T extends View> T first(View root, Class<T> kind) {
        if (kind.isInstance(root)) return kind.cast(root);
        if (root instanceof ViewGroup group) {
            for (int i = 0; i < group.getChildCount(); ++i) {
                T value = first(group.getChildAt(i), kind);
                if (value != null) return value;
            }
        }
        return null;
    }

    static void layout(View view, int width, int height) {
        // TextView auto-sizing may schedule a second layout. The detached test
        // hierarchy has no ViewRoot to handle that request for us.
        for (int pass = 0; pass < 2; pass++) {
            view.measure(View.MeasureSpec.makeMeasureSpec(width, View.MeasureSpec.EXACTLY),
                    View.MeasureSpec.makeMeasureSpec(height, View.MeasureSpec.EXACTLY));
            view.layout(0, 0, width, height);
        }
    }

    private static boolean hasBrightText(Button button) {
        Bitmap image = Bitmap.createBitmap(button.getWidth(), button.getHeight(), Bitmap.Config.ARGB_8888);
        try {
            button.draw(new Canvas(image));
            for (int y = 0; y < image.getHeight(); y++) {
                for (int x = 0; x < image.getWidth(); x++) {
                    int pixel = image.getPixel(x, y);
                    if (Color.alpha(pixel) > 180 && Color.green(pixel) > 180) return true;
                }
            }
            return false;
        } finally {
            image.recycle();
        }
    }

    private static void render(View view, int width, int height, String file) throws IOException {
        layout(view, width, height);
        Bitmap bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888);
        Canvas canvas = new Canvas(bitmap);
        canvas.drawColor(0xff242c36);
        view.draw(canvas);
        save(bitmap, new File(view.getContext().getCacheDir(), "smoke-" + file + ".png"));
    }

    private static void save(Bitmap bitmap, File file) throws IOException {
        try (FileOutputStream out = new FileOutputStream(file)) {
            check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, out), "PNG save");
        } finally {
            bitmap.recycle();
        }
    }

    private static void check(boolean value, String detail) {
        if (!value) throw new AssertionError(detail);
    }
}
