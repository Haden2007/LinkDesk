package com.limelight;

import android.Manifest;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Process;
import android.view.View;
import android.widget.Button;
import android.widget.TextView;

import com.limelight.binding.audio.AndroidVoiceDevice;
import com.limelight.binding.audio.VoiceSession;
import com.limelight.utils.LinkDeskDirect;

/** All UI and permission decisions stay on the current foreground Game instance. */
final class StreamVoicePanel {
    static final int MICROPHONE_REQUEST = 5241;
    private static final VoiceSession.Transport DIRECT = new VoiceSession.Transport() {
        @Override public int start(int mode) { return LinkDeskDirect.nativeVoiceStart(mode); }
        @Override public int state(int id) { return LinkDeskDirect.nativeVoiceState(id); }
        @Override public boolean write(int id, byte[] pcm) { return LinkDeskDirect.nativeVoiceWrite(id, pcm); }
        @Override public boolean read(int id, byte[] pcm) { return LinkDeskDirect.nativeVoiceRead(id, pcm); }
        @Override public void stop(int id) { LinkDeskDirect.nativeVoiceStop(id); }
    };

    /** Replaced only by the offline test APK, where no audio objects may be constructed. */
    interface Microphone {
        boolean granted();
        void requestPermission();
        VoiceSession create(int mode, VoiceSession.Listener listener);
    }

    private final Game activity;
    private final Microphone device;
    private final Button talk, microphone, end, badge;
    private final TextView status;
    private boolean foreground, permissionPrompt;
    private int pendingMode;
    private VoiceSession call;
    private boolean ready;

    StreamVoicePanel(Game activity) {
        this(activity, new Microphone() {
            @Override public boolean granted() {
                return activity.checkPermission(Manifest.permission.RECORD_AUDIO, Process.myPid(), Process.myUid())
                        == PackageManager.PERMISSION_GRANTED;
            }

            @Override public void requestPermission() {
                activity.requestPermissions(new String[]{Manifest.permission.RECORD_AUDIO}, MICROPHONE_REQUEST);
            }

            @Override public VoiceSession create(int mode, VoiceSession.Listener listener) {
                return new VoiceSession(mode, DIRECT, new AndroidVoiceDevice(), listener);
            }
        });
    }

    StreamVoicePanel(Game activity, Microphone device) {
        this.activity = activity;
        this.device = device;
        status = activity.findViewById(R.id.linkdeskVoiceStatus);
        talk = activity.findViewById(R.id.linkdeskVoiceTalk);
        microphone = activity.findViewById(R.id.linkdeskVoiceMicrophone);
        end = activity.findViewById(R.id.linkdeskVoiceEnd);
        badge = activity.findViewById(R.id.linkdeskVoiceBadge);
        talk.setOnClickListener(view -> request(VoiceSession.TALK));
        microphone.setOnClickListener(view -> request(VoiceSession.MICROPHONE));
        badge.setOnClickListener(view -> disconnect());
        end.setOnClickListener(view -> disconnect());
    }

    private void request(int mode) {
        if (!foreground || !activity.hasWindowFocus() || call != null || pendingMode != 0 ||
                activity.voiceBlockReason() != 0) {
            refresh();
            return;
        }
        pendingMode = mode;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M && !device.granted()) {
            setPrompt(true);
            updateActions(activity.voiceBlockReason());
            try {
                device.requestPermission();
            } catch (RuntimeException unavailable) {
                onPermissionResult(false);
            }
        } else {
            tryStart();
        }
    }

    private void setPrompt(boolean shown) {
        if (permissionPrompt == shown) return;
        permissionPrompt = shown;
        activity.onVoicePermissionPrompt(shown);
    }

    void onPermissionResult(boolean granted) {
        if (!permissionPrompt) return;
        setPrompt(false);
        if (granted) {
            tryStart();
        } else {
            pendingMode = 0;
            showResult(R.string.linkdesk_voice_permission);
        }
    }

    void onResume() {
        foreground = true;
        // Permission results can arrive before onResume. Keep a denial message
        // visible but restore the buttons so the user may explicitly retry.
        updateActions(activity.voiceBlockReason());
        tryStart();
    }

    void onPause() {
        foreground = false;
        // Android may pause us while displaying the permission sheet. The
        // pending tap is discarded onStop, never serialized or auto-restored.
        if (!permissionPrompt) disconnect();
    }

    void tryStart() {
        if (!foreground || permissionPrompt || pendingMode == 0 || !activity.hasWindowFocus()) return;
        int mode = pendingMode;
        pendingMode = 0;
        if (activity.voiceBlockReason() != 0 || call != null) {
            refresh();
            return;
        }
        if (!device.granted()) {
            showResult(R.string.linkdesk_voice_permission);
            return;
        }
        call = device.create(mode, this::onVoiceState);
        ready = false;
        try {
            if (call.start()) {
                refresh();
                return;
            }
        } catch (UnsatisfiedLinkError unsupported) {
            // A locally assembled client may contain an older native direct library.
        }
        call = null;
        showResult(R.string.linkdesk_voice_failed);
    }

    private void onVoiceState(VoiceSession sender, int state) {
        activity.runOnUiThread(() -> {
            if (call != sender) return;
            if (state == VoiceSession.READY) {
                if (!foreground || activity.voiceBlockReason() != 0) {
                    disconnect();
                    return;
                }
                ready = true;
                refresh();
                return;
            }
            call = null;
            showResult(switch (state) {
                case VoiceSession.STOPPED -> R.string.linkdesk_voice_ended;
                case VoiceSession.DENIED -> R.string.linkdesk_voice_denied;
                case VoiceSession.BUSY -> R.string.linkdesk_voice_busy;
                case VoiceSession.NO_DEVICE -> sender.mode() == VoiceSession.TALK
                        ? R.string.linkdesk_voice_no_device : R.string.linkdesk_voice_no_input;
                case VoiceSession.NO_PERMISSION -> R.string.linkdesk_voice_permission;
                case VoiceSession.LOCAL_DEVICE_ERROR -> R.string.linkdesk_voice_local_error;
                default -> R.string.linkdesk_voice_failed;
            });
        });
    }

    private void showResult(int message) {
        refresh();
        status.setText(message);
        if (foreground && !status.isShown()) activity.displayMessage(activity.getString(message));
    }

    void disconnect() {
        pendingMode = 0;
        setPrompt(false);
        VoiceSession previous = call;
        call = null;
        if (previous != null) previous.stop();
        refresh();
    }

    private void updateActions(int blocked) {
        boolean enabled = foreground && call == null && pendingMode == 0 && blocked == 0;
        talk.setEnabled(enabled);
        microphone.setEnabled(enabled);
        talk.setAlpha(enabled ? 1 : 0.45f);
        microphone.setAlpha(enabled ? 1 : 0.45f);
    }

    void refresh() {
        int blocked = activity.voiceBlockReason();
        boolean busy = call != null;
        updateActions(blocked);
        badge.setVisibility(busy ? View.VISIBLE : View.GONE);
        end.setVisibility(busy ? View.VISIBLE : View.GONE);
        if (busy) {
            boolean duplex = call.mode() == VoiceSession.TALK;
            status.setText(!ready ? R.string.linkdesk_voice_wait_state : duplex
                    ? R.string.linkdesk_voice_call_state : R.string.linkdesk_voice_mic_state);
            badge.setText(!ready ? R.string.linkdesk_voice_waiting : duplex
                    ? R.string.linkdesk_voice_call_active : R.string.linkdesk_voice_mic_active);
            end.setText(!ready ? R.string.linkdesk_voice_cancel : duplex
                    ? R.string.linkdesk_voice_hang_up : R.string.linkdesk_voice_stop);
        } else {
            status.setText(blocked != 0 ? blocked : R.string.linkdesk_voice_requirements);
        }
    }
}
