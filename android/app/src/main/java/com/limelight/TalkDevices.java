package com.limelight;

import android.annotation.TargetApi;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.media.AudioDeviceInfo;
import android.media.AudioManager;
import android.media.AudioRecord;
import android.media.AudioTrack;
import android.os.SystemClock;
import android.widget.Button;
import android.widget.Toast;

import com.limelight.binding.audio.AndroidVoiceDevice;

import java.util.ArrayList;
import java.util.List;

/** Audio-device IDs are ephemeral. Keep preferences local to this screen. */
@TargetApi(23)
final class TalkDevices {
    private final Activity activity;
    private final AudioManager audio;
    private final Button mic, speaker;
    private AudioDeviceInfo input, output;
    private Live active;
    private AlertDialog picker;

    TalkDevices(Activity activity) {
        this.activity = activity;
        audio = (AudioManager) activity.getSystemService(Context.AUDIO_SERVICE);
        mic = activity.findViewById(R.id.talkInput);
        speaker = activity.findViewById(R.id.talkOutput);
        mic.setOnClickListener(v -> select(true));
        speaker.setOnClickListener(v -> select(false));
        refresh();
    }

    private void refresh() {
        mic.setText(activity.getString(R.string.linkdesk_talk_input) + "    " + label(input));
        speaker.setText(activity.getString(R.string.linkdesk_talk_output) + "    " + label(output));
    }

    private String label(AudioDeviceInfo device) {
        if (device == null) return activity.getString(R.string.linkdesk_talk_default);
        return switch (device.getType()) {
            case AudioDeviceInfo.TYPE_BUILTIN_MIC -> activity.getString(R.string.linkdesk_talk_mic);
            case AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> activity.getString(R.string.linkdesk_talk_earpiece);
            case AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> activity.getString(R.string.linkdesk_talk_speaker);
            default -> device.getProductName() == null || device.getProductName().length() == 0
                    ? activity.getString(R.string.linkdesk_talk_other) : device.getProductName().toString();
        };
    }

    private void select(boolean source) {
        AudioDeviceInfo selected = source ? input : output;
        List<AudioDeviceInfo> devices = new ArrayList<>();
        devices.add(null);
        int checked = selected == null ? 0 : -1;
        AudioDeviceInfo[] available;
        try {
            available = audio.getDevices(source ? AudioManager.GET_DEVICES_INPUTS : AudioManager.GET_DEVICES_OUTPUTS);
        } catch (RuntimeException unavailable) {
            Toast.makeText(activity, R.string.linkdesk_talk_route_error, Toast.LENGTH_SHORT).show();
            return;
        }
        for (AudioDeviceInfo device : available) {
            if (device.getType() == AudioDeviceInfo.TYPE_TELEPHONY
                    || device.getType() == AudioDeviceInfo.TYPE_UNKNOWN) continue;
            if (selected != null && selected.getId() == device.getId()) checked = devices.size();
            devices.add(device);
        }
        String[] labels = new String[devices.size()];
        for (int i = 0; i < labels.length; i++) {
            labels[i] = label(devices.get(i));
            if (i > 0) labels[i] += "  ·  " + devices.get(i).getId();
        }
        picker = new AlertDialog.Builder(activity)
                .setTitle(source ? R.string.linkdesk_talk_input : R.string.linkdesk_talk_output)
                .setSingleChoiceItems(labels, checked, (dialog, selection) -> {
                    AudioDeviceInfo choice = devices.get(selection);
                    if (source) input = choice;
                    else output = choice;
                    if (active != null) (source ? active.micRoute : active.speakerRoute).select(choice);
                    refresh();
                    dialog.dismiss();
                }).setNegativeButton(android.R.string.cancel, null).show();
    }

    AndroidVoiceDevice.Routing liveRoute() {
        active = new Live();
        return active;
    }

    void detach() {
        active = null;
        if (picker != null) picker.dismiss();
        picker = null;
    }

    private final class Live implements AndroidVoiceDevice.Routing {
        private final CallDeviceRoute<AudioDeviceInfo> micRoute = new CallDeviceRoute<>(input,
                (revision, device) -> fallback(true, revision, device));
        private final CallDeviceRoute<AudioDeviceInfo> speakerRoute = new CallDeviceRoute<>(output,
                (revision, device) -> fallback(false, revision, device));
        private CallDeviceRoute.Driver<AudioDeviceInfo> capture, playback;

        private void fallback(boolean source, int revision, AudioDeviceInfo device) {
            activity.runOnUiThread(() -> {
                if (active != this || !(source ? micRoute : speakerRoute).isCurrent(revision)) return;
                if (source) input = device;
                else output = device;
                refresh();
                String kind = activity.getString(source ? R.string.linkdesk_talk_input : R.string.linkdesk_talk_output);
                Toast.makeText(activity, activity.getString(R.string.linkdesk_talk_route_restored,
                        kind, label(device)), Toast.LENGTH_LONG).show();
            });
        }

        @Override public void apply(AudioRecord recorder, AudioTrack player) {
            capture = new CallDeviceRoute.Driver<>() {
                @Override public boolean prefer(AudioDeviceInfo choice) { return recorder.setPreferredDevice(choice); }
                @Override public boolean matches(AudioDeviceInfo choice) {
                    AudioDeviceInfo actual = recorder.getRoutedDevice();
                    return actual != null && actual.getId() == choice.getId();
                }
            };
            playback = new CallDeviceRoute.Driver<>() {
                @Override public boolean prefer(AudioDeviceInfo choice) { return player.setPreferredDevice(choice); }
                @Override public boolean matches(AudioDeviceInfo choice) {
                    AudioDeviceInfo actual = player.getRoutedDevice();
                    return actual != null && actual.getId() == choice.getId();
                }
            };
            update();
        }

        @Override public void update() {
            long now = SystemClock.elapsedRealtime();
            micRoute.update(capture, now);
            speakerRoute.update(playback, now);
        }
    }
}
