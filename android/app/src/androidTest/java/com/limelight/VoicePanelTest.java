package com.limelight;

import android.content.Context;
import android.view.View;
import android.widget.Button;
import android.widget.TextView;

import com.limelight.binding.audio.VoiceSession;

/** Exercises the same controls and lifecycle as Game without requesting an OS permission. */
final class VoicePanelTest {
    private static final class Screen extends Game {
        private final View root;
        boolean focus = true;
        int blocked, prompts;

        Screen(Context context, View root) {
            attachBaseContext(context);
            this.root = root;
        }

        @Override public <T extends View> T findViewById(int id) { return root.findViewById(id); }
        @Override public boolean hasWindowFocus() { return focus; }
        @Override int voiceBlockReason() { return blocked; }
        @Override void onVoicePermissionPrompt(boolean shown) { prompts += shown ? 1 : -1; }
        @Override public void displayMessage(String message) {}
    }

    private static final class FakeMic implements StreamVoicePanel.Microphone, VoiceSession.Transport,
            VoiceSession.AudioDevice {
        boolean granted;
        int permissions, requested, stopped, lastMode;
        volatile int prepared;

        @Override public boolean granted() { return granted; }
        @Override public void requestPermission() { ++permissions; }
        @Override public VoiceSession create(int mode, VoiceSession.Listener listener) {
            return new VoiceSession(mode, this, this, listener);
        }

        @Override public int start(int mode) { lastMode = mode; return ++requested; }
        @Override public int state(int id) { return VoiceSession.PENDING; }
        @Override public void stop(int id) { ++stopped; }
        @Override public boolean read(int id, byte[] pcm) { return false; }
        @Override public boolean write(int id, byte[] pcm) { return false; }
        @Override public void prepare(boolean duplex) { ++prepared; }
        @Override public void start() {}
        @Override public int capture(byte[] pcm, int offset, int count) { return -1; }
        @Override public void play(byte[] pcm) {}
        @Override public void stop() {}
        @Override public void release() {}
    }

    static void run(Context context, View root) {
        Screen host = new Screen(context, root);
        FakeMic mic = new FakeMic();
        StreamVoicePanel panel = new StreamVoicePanel(host, mic);
        Button talk = host.findViewById(R.id.linkdeskVoiceTalk);
        Button share = host.findViewById(R.id.linkdeskVoiceMicrophone);
        Button end = host.findViewById(R.id.linkdeskVoiceEnd);
        Button badge = host.findViewById(R.id.linkdeskVoiceBadge);
        TextView status = host.findViewById(R.id.linkdeskVoiceStatus);
        panel.onResume();
        for (int block : new int[]{R.string.linkdesk_voice_view_only, R.string.linkdesk_voice_direct_required}) {
            host.blocked = block;
            panel.refresh();
            check(!talk.isEnabled() && !share.isEnabled() && status.getText().equals(context.getString(block)));
            talk.performClick();
            check(mic.permissions == 0 && mic.requested == 0);
        }
        host.blocked = 0;
        panel.refresh();
        talk.performClick();
        check(host.prompts == 1 && mic.permissions == 1 && mic.requested == 0 && !talk.isEnabled());
        panel.onPause();
        panel.onPermissionResult(false);
        panel.onResume();
        check(talk.isEnabled() && host.prompts == 0 && mic.requested == 0);
        check(status.getText().equals(context.getString(R.string.linkdesk_voice_permission)));

        // Leaving while the permission sheet is open must discard the pending tap.
        share.performClick();
        panel.onPause();
        panel.disconnect();
        mic.granted = true;
        panel.onPermissionResult(true);
        panel.onResume();
        check(mic.requested == 0 && host.prompts == 0 && share.isEnabled());

        // On a normal grant, wait for both a resumed Activity and window focus.
        mic.granted = false;
        share.performClick();
        host.focus = false;
        panel.onPause();
        mic.granted = true;
        panel.onPermissionResult(true);
        panel.onResume();
        check(mic.requested == 0 && host.prompts == 0);
        host.focus = true;
        panel.tryStart();
        check(mic.requested == 1 && mic.lastMode == VoiceSession.MICROPHONE && !talk.isEnabled());
        check(end.getVisibility() == View.VISIBLE && badge.getVisibility() == View.VISIBLE);
        badge.performClick();
        check(mic.stopped == 1 && badge.getVisibility() == View.GONE && talk.isEnabled());

        talk.performClick();
        check(mic.requested == 2 && mic.lastMode == VoiceSession.TALK);
        panel.onPause();
        check(mic.stopped == 2 && !talk.isEnabled() && end.getVisibility() == View.GONE);
        panel.onResume();
        check(talk.isEnabled() && mic.requested == 2 && mic.prepared == 0);
    }

    private static void check(boolean value) {
        if (!value) throw new AssertionError("Voice permission or call lifecycle");
    }
}
