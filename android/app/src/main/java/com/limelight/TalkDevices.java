package com.limelight;

import android.annotation.TargetApi;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.media.AudioDeviceInfo;
import android.media.AudioManager;
import android.media.AudioRecord;
import android.media.AudioTrack;
import android.widget.Button;

import com.limelight.binding.audio.AndroidVoiceDevice;

import java.util.ArrayList;
import java.util.List;

/** Audio-device IDs are ephemeral. Keep preferences local to this dial screen. */
@TargetApi(23)
final class TalkDevices {
    private final Activity activity;
    private final AudioManager audio;
    private final Button mic, speaker;
    private AudioDeviceInfo input, output;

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
        for (AudioDeviceInfo device : audio.getDevices(source ? AudioManager.GET_DEVICES_INPUTS : AudioManager.GET_DEVICES_OUTPUTS)) {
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
        new AlertDialog.Builder(activity)
                .setTitle(source ? R.string.linkdesk_talk_input : R.string.linkdesk_talk_output)
                .setSingleChoiceItems(labels, checked, (dialog, selection) -> {
                    if (source) input = devices.get(selection);
                    else output = devices.get(selection);
                    refresh();
                    dialog.dismiss();
                }).setNegativeButton(android.R.string.cancel, null).show();
    }

    AndroidVoiceDevice.Routing snapshot() {
        AudioDeviceInfo in = input, out = output;
        if (in == null && out == null) return null;
        return new AndroidVoiceDevice.Routing() {
            @Override public void apply(AudioRecord recorder, AudioTrack player) {
                if ((in != null && !recorder.setPreferredDevice(in)) ||
                        (out != null && !player.setPreferredDevice(out))) {
                    throw new IllegalStateException("Audio route unavailable");
                }
            }

            @Override public void verify(AudioRecord recorder, AudioTrack player) {
                // A successful preference request does not guarantee Android chose that route.
                if ((in != null && !matches(in, recorder.getRoutedDevice())) ||
                        (out != null && !matches(out, player.getRoutedDevice()))) {
                    throw new IllegalStateException("Audio route changed");
                }
            }

            private boolean matches(AudioDeviceInfo choice, AudioDeviceInfo actual) {
                return actual == null || choice.getId() == actual.getId();
            }
        };
    }
}
