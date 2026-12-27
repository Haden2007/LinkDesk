package com.limelight;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Bundle;
import android.os.SystemClock;
import android.view.View;
import android.view.WindowManager;
import android.widget.Button;
import android.widget.Chronometer;
import android.widget.TextView;

import com.limelight.binding.audio.AndroidVoiceDevice;
import com.limelight.binding.audio.VoiceSession;
import com.limelight.utils.LinkDeskDirect;
import com.limelight.utils.UiHelper;

import java.io.IOException;
import java.util.UUID;

/** A foreground-only call. No desktop discovery, pairing or stream is started here. */
public final class VoiceCallActivity extends Activity {
    private static final int REQUEST_MIC = 19;
    private static final String TOKEN = "call.token";

    // Only a one-use token goes into the Intent. Never save credentials in the
    // task stack or restore an interrupted microphone request after process death.
    static final class Dial {
        final String token = UUID.randomUUID().toString();
        final String code, name;
        Dial(String code, String name) { this.code = code; this.name = name; }
    }
    private static Dial next;

    public static void open(Activity activity, String fixedCode, String displayName) {
        next = new Dial(fixedCode, displayName);
        activity.startActivity(new Intent(activity, VoiceCallActivity.class).putExtra(TOKEN, next.token));
    }

    static Dial takeDial(Intent intent) {
        if (next == null || !next.token.equals(intent.getStringExtra(TOKEN))) return null;
        Dial result = next;
        next = null;
        return result;
    }

    private Dial dial;
    private Button action, mute;
    private TextView status;
    private Chronometer clock;
    private TalkDevices devices;
    private boolean foreground, requesting, granted;
    private Call call;

    @Override protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        dial = takeDial(getIntent());
        if (dial == null || !LinkDeskDirect.isPersistentInvitation(dial.code) || !LinkDeskDirect.isInvitation(dial.code)) {
            finish();
            return;
        }
        UiHelper.setLocale(this);
        setContentView(R.layout.linkdesk_talk);
        View root = findViewById(R.id.talkRoot);
        // Constrain the column on landscape tablets without limiting font scaling.
        root.addOnLayoutChangeListener((view, l, t, r, b, ol, ot, or, ob) -> {
            int margin = Math.max(0, (r - l - (int) (getResources().getDisplayMetrics().density * 520)) / 2);
            View scroll = findViewById(R.id.talkScroll);
            scroll.setPadding(margin, 0, margin, 0);
            View controls = findViewById(R.id.talkControls);
            controls.setPadding(margin, 0, margin, 0);
        });
        findViewById(R.id.talkBack).setOnClickListener(v -> finish());
        TextView name = findViewById(R.id.talkName);
        name.setText(dial.name == null || dial.name.isEmpty() || dial.name.contains(dial.code)
                ? getString(R.string.linkdesk_brand) : dial.name);
        status = findViewById(R.id.talkStatus);
        clock = findViewById(R.id.talkClock);
        action = findViewById(R.id.talkAction);
        mute = findViewById(R.id.talkMute);
        if (Build.VERSION.SDK_INT >= 23) devices = new TalkDevices(this);
        else findViewById(R.id.talkDevices).setVisibility(View.GONE);
        action.setOnClickListener(v -> {
            if (call != null) end(R.string.linkdesk_voice_ended);
            else request();
        });
        mute.setOnClickListener(v -> {
            if (call == null) return;
            boolean muted = call.toggleMute();
            mute.setText(muted ? R.string.linkdesk_talk_unmute : R.string.linkdesk_talk_mute);
            status.setText(muted ? R.string.linkdesk_talk_muted : R.string.linkdesk_talk_active);
        });
    }

    private boolean allowed() {
        return Build.VERSION.SDK_INT < 23 ||
                checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED;
    }

    private void request() {
        if (!foreground || requesting || isFinishing()) return;
        if (Build.VERSION.SDK_INT >= 23 && !allowed()) {
            requesting = true;
            requestPermissions(new String[]{ Manifest.permission.RECORD_AUDIO }, REQUEST_MIC);
            return;
        }
        startCall();
    }

    @Override public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(requestCode, permissions, results);
        if (requestCode != REQUEST_MIC || !requesting) return;
        requesting = false;
        granted = results.length == 1 && results[0] == PackageManager.PERMISSION_GRANTED && allowed();
        if (!granted) status.setText(R.string.linkdesk_voice_permission);
        else if (foreground) startCall();
    }

    @Override protected void onResume() {
        super.onResume();
        foreground = true;
        if (granted) startCall();
    }

    @Override protected void onPause() {
        foreground = false;
        granted = false;
        if (call != null) end(R.string.linkdesk_voice_ended);
        super.onPause();
    }

    @Override protected void onStop() {
        requesting = granted = false;
        super.onStop();
    }

    private void startCall() {
        granted = false;
        if (!allowed() || call != null || !foreground || isFinishing()) return;
        status.setText(R.string.linkdesk_voice_wait_state);
        action.setText(R.string.linkdesk_voice_cancel);
        findViewById(R.id.talkDevices).setVisibility(View.GONE);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        call = new Call();
        call.connecting.start();
    }

    private void end(int reason) {
        Call old = call;
        call = null;
        old.cancelled = true;
        old.connecting.interrupt();
        if (old.session != null) old.session.stop();
        if (old.generation > 0) LinkDeskDirect.stopTalkOnly(old.generation);
        getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        clock.stop();
        clock.setVisibility(View.GONE);
        mute.setVisibility(View.GONE);
        if (devices != null) findViewById(R.id.talkDevices).setVisibility(View.VISIBLE);
        action.setText(R.string.linkdesk_voice_talk);
        status.setText(reason);
    }

    private static int outcome(int state) {
        return switch (state) {
            case VoiceSession.STOPPED -> R.string.linkdesk_voice_ended;
            case VoiceSession.DENIED -> R.string.linkdesk_voice_denied;
            case VoiceSession.BUSY -> R.string.linkdesk_voice_busy;
            case VoiceSession.NO_DEVICE -> R.string.linkdesk_voice_no_device;
            case VoiceSession.NO_PERMISSION -> R.string.linkdesk_voice_permission;
            case VoiceSession.LOCAL_DEVICE_ERROR -> R.string.linkdesk_voice_local_error;
            default -> R.string.linkdesk_voice_failed;
        };
    }

    private final class Call implements VoiceSession.Transport {
        private final Thread connecting = new Thread(this::connect, "LinkDesk call setup");
        private volatile boolean cancelled;
        private long generation;
        private VoiceSession session;
        private final MicrophoneGate microphone = new MicrophoneGate();

        private void connect() {
            try {
                long handle = LinkDeskDirect.startTalkOnly(dial.code, () -> !cancelled, () ->
                        runOnUiThread(() -> {
                            if (call == this && session == null) status.setText(R.string.linkdesk_fallback_connecting);
                        }));
                runOnUiThread(() -> connected(handle));
            } catch (LinkDeskDirect.TalkException e) {
                fail(e.state == 7 ? R.string.linkdesk_talk_unsupported : outcome(e.state));
            } catch (IOException | InterruptedException | RuntimeException | LinkageError e) {
                fail(R.string.linkdesk_voice_failed);
            }
        }

        private void fail(int reason) {
            runOnUiThread(() -> { if (call == this) end(reason); });
        }

        private void connected(long handle) {
            if (call != this) {
                if (handle > 0) LinkDeskDirect.stopTalkOnly(handle);
                return;
            }
            generation = handle;
            if (!foreground || isFinishing() || handle <= 0) {
                end(R.string.linkdesk_voice_failed);
                return;
            }
            if (!allowed()) {
                end(R.string.linkdesk_voice_permission);
                return;
            }
            AndroidVoiceDevice.Routing route = devices == null ? null : devices.snapshot();
            session = new VoiceSession(VoiceSession.TALK, this, new AndroidVoiceDevice(route),
                    (sender, state) -> runOnUiThread(() -> {
                        if (call != this) return;
                        if (state != VoiceSession.READY) {
                            end(route != null && state == VoiceSession.LOCAL_DEVICE_ERROR
                                    ? R.string.linkdesk_talk_route_error : outcome(state));
                            return;
                        }
                        clock.setBase(SystemClock.elapsedRealtime());
                        clock.setVisibility(View.VISIBLE);
                        clock.start();
                        action.setText(R.string.linkdesk_voice_hang_up);
                        mute.setText(R.string.linkdesk_talk_mute);
                        mute.setVisibility(View.VISIBLE);
                        status.setText(R.string.linkdesk_talk_active);
                    }));
            if (!session.start()) end(R.string.linkdesk_voice_failed);
        }

        @Override public int start(int mode) { return LinkDeskDirect.startTalkVoice(generation); }
        @Override public int state(int id) { return LinkDeskDirect.nativeVoiceState(id); }
        @Override public boolean read(int id, byte[] pcm) { return LinkDeskDirect.nativeVoiceRead(id, pcm); }
        @Override public void stop(int id) { LinkDeskDirect.stopTalkOnly(generation); }

        // Drain capture without transmitting audio. Go keeps sending heartbeats,
        // so playback and the remote session stay alive even if both ends mute.
        synchronized boolean toggleMute() {
            return microphone.toggle(SystemClock.elapsedRealtime());
        }

        @Override public synchronized boolean write(int id, byte[] pcm) {
            return !microphone.canSend(SystemClock.elapsedRealtime()) || LinkDeskDirect.nativeVoiceWrite(id, pcm);
        }
    }

    static final class MicrophoneGate {
        private boolean muted;
        private long resumeAt;

        boolean toggle(long now) {
            muted = !muted;
            if (!muted) resumeAt = now + 120; // drain capture and a possible partial PCM frame
            return muted;
        }

        boolean canSend(long now) { return !muted && now >= resumeAt; }
    }
}
