package com.limelight;

import android.Manifest;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Process;
import android.view.View;
import android.widget.Button;
import android.widget.TextView;

import com.limelight.binding.audio.AndroidVoiceDevice;
import com.limelight.binding.audio.AndroidAudioRenderer;
import com.limelight.binding.audio.VoiceSession;
import com.limelight.utils.LinkDeskDirect;

/** All UI and permission decisions stay on the current foreground Game instance. */
final class StreamVoicePanel {
    static final int MICROPHONE_REQUEST = 5241;
    private static final VoiceSession.Transport DIRECT = new VoiceSession.Transport() {
        @Override public int start(int mode) { return LinkDeskDirect.nativeVoiceStart(mode); }
        @Override public int state(int id) { return LinkDeskDirect.pollStreamVoiceState(id); }
        @Override public boolean write(int id, byte[] pcm) { return LinkDeskDirect.nativeVoiceWrite(id, pcm); }
        @Override public boolean read(int id, byte[] pcm) { return LinkDeskDirect.nativeVoiceRead(id, pcm); }
        @Override public void stop(int id) { LinkDeskDirect.nativeVoiceStop(id); }
    };

    /** Replaced only by the offline test APK, where no audio objects may be constructed. */
    interface Microphone {
        boolean granted();
        void requestPermission();
        VoiceSession create(int mode, AndroidVoiceDevice.Routing route, VoiceSession.Listener listener);
    }

    private final Game activity;
    private final Microphone device;
    private final TalkDevices devices;
    private final View routes;
    private final Button talk, microphone, end, badge;
    private final TextView status;
    private final View pcSound;
    private boolean foreground, permissionPrompt;
    private int pendingMode;
    private VoiceSession call;
    private boolean ready;

    StreamVoicePanel(Game activity, AndroidAudioRenderer renderer) {
        this(activity, new Microphone() {
            @Override public boolean granted() {
                return activity.checkPermission(Manifest.permission.RECORD_AUDIO, Process.myPid(), Process.myUid())
                        == PackageManager.PERMISSION_GRANTED;
            }

            @Override public void requestPermission() {
                activity.requestPermissions(new String[]{Manifest.permission.RECORD_AUDIO}, MICROPHONE_REQUEST);
            }

            @Override public VoiceSession create(int mode, AndroidVoiceDevice.Routing route, VoiceSession.Listener listener) {
                return new VoiceSession(mode, mode == VoiceSession.TALK ? renderer.mixWith(DIRECT) : DIRECT,
                        new AndroidVoiceDevice(route), listener);
            }
        });
    }

    StreamVoicePanel(Game activity, Microphone device) {
        this.activity = activity;
        this.device = device;
        routes = activity.findViewById(R.id.linkdeskCallRoutes);
        devices = Build.VERSION.SDK_INT >= Build.VERSION_CODES.M ? new TalkDevices(activity) : null;
        status = activity.findViewById(R.id.linkdeskVoiceStatus);
        pcSound = activity.findViewById(R.id.linkdeskStreamSound);
        pcSound.setOnClickListener(view -> {
            setPcSound(!pcSound.isSelected());
            if (inDuplexCall()) refresh();
        });
        talk = activity.findViewById(R.id.linkdeskVoiceTalk);
        microphone = activity.findViewById(R.id.linkdeskVoiceMicrophone);
        end = activity.findViewById(R.id.linkdeskVoiceEnd);
        badge = activity.findViewById(R.id.linkdeskVoiceBadge);
        talk.setOnClickListener(view -> request(VoiceSession.TALK));
        microphone.setOnClickListener(view -> request(VoiceSession.MICROPHONE));
        badge.setOnClickListener(view -> disconnect());
        end.setOnClickListener(view -> disconnect());
    }

    private void setPcSound(boolean enabled) {
        pcSound.setSelected(enabled);
        activity.setPcAudioMuted(!enabled);
    }

    private boolean inDuplexCall() {
        return call != null && ready && call.mode() == VoiceSession.TALK;
    }

    boolean pcAudioMutedForResume() {
        return !pcSound.isSelected();
    }

    private void request(int mode) {
        if (!foreground || !activity.hasWindowFocus() || call != null || pendingMode != 0 ||
                activity.voiceBlockReason(mode) != 0) {
            refresh();
            return;
        }
        pendingMode = mode;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M && !device.granted()) {
            setPrompt(true);
            updateActions();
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
        updateActions();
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
        if (activity.voiceBlockReason(mode) != 0 || call != null) {
            refresh();
            return;
        }
        if (!device.granted()) {
            showResult(R.string.linkdesk_voice_permission);
            return;
        }
        AndroidVoiceDevice.Routing route = mode == VoiceSession.TALK && devices != null ? devices.liveRoute() : null;
        call = device.create(mode, route, (sender, state) -> activity.runOnUiThread(() -> onVoiceState(sender, state)));
        ready = false;
        try {
            if (call.start()) {
                refresh();
                return;
            }
        } catch (UnsatisfiedLinkError unsupported) {
            // A locally assembled client may contain an older native direct library.
        }
        clearCall();
        showResult(R.string.linkdesk_voice_failed);
    }

    // Main thread only. Ignore late events from previously ended calls.
    void onVoiceState(VoiceSession sender, int state) {
        if (call != sender) return;
        if (state == VoiceSession.READY) {
            if (!foreground || activity.voiceBlockReason(sender.mode()) != 0) {
                disconnect();
                return;
            }
            ready = true;
            refresh();
            return;
        }
        clearCall();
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
    }

    private void showResult(int message) {
        refresh();
        status.setText(message);
        if (foreground && !status.isShown()) activity.displayMessage(activity.getString(message));
    }

    // Revoking input must also revoke a pending or active virtual microphone,
    // but never promote it to a call or end an independently authorized call.
    void onAccessChanged() {
        int mode = call != null ? call.mode() : pendingMode;
        if (mode != 0 && activity.voiceBlockReason(mode) != 0) disconnect();
        else refresh();
    }

    private void clearCall() {
        if (devices != null) devices.detach();
        call = null;
        ready = false;
    }

    void disconnect() {
        pendingMode = 0;
        setPrompt(false);
        VoiceSession previous = call;
        clearCall();
        if (previous != null) previous.stop();
        refresh();
    }

    private void updateActions() {
        boolean idle = foreground && call == null && pendingMode == 0 && !permissionPrompt;
        talk.setEnabled(idle && activity.voiceBlockReason(VoiceSession.TALK) == 0);
        microphone.setEnabled(idle && activity.voiceBlockReason(VoiceSession.MICROPHONE) == 0);
        talk.setAlpha(talk.isEnabled() ? 1 : 0.45f);
        microphone.setAlpha(microphone.isEnabled() ? 1 : 0.45f);
        routes.setVisibility(devices != null && (talk.isEnabled() || inDuplexCall()) ? View.VISIBLE : View.GONE);
    }

    void refresh() {
        int blocked = activity.voiceBlockReason(VoiceSession.MICROPHONE);
        boolean busy = call != null;
        updateActions();
        badge.setVisibility(busy ? View.VISIBLE : View.GONE);
        end.setVisibility(busy ? View.VISIBLE : View.GONE);
        if (busy) {
            boolean duplex = call.mode() == VoiceSession.TALK;
            status.setText(!ready ? R.string.linkdesk_voice_wait_state : !duplex
                    ? R.string.linkdesk_voice_mic_state : pcSound.isSelected()
                    ? R.string.linkdesk_voice_mixed_state : R.string.linkdesk_voice_call_state);
            badge.setText(!ready ? R.string.linkdesk_voice_waiting : duplex
                    ? R.string.linkdesk_voice_call_active : R.string.linkdesk_voice_mic_active);
            end.setText(!ready ? R.string.linkdesk_voice_cancel : duplex
                    ? R.string.linkdesk_voice_hang_up : R.string.linkdesk_voice_stop);
        } else {
            status.setText(blocked != 0 ? blocked : R.string.linkdesk_voice_requirements);
        }
    }
}
