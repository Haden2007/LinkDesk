package com.limelight;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.view.ContextThemeWrapper;
import android.view.LayoutInflater;
import android.view.View;
import android.widget.Button;
import android.widget.FrameLayout;

/** Offline dial-screen checks. Never launches an Activity, requests permissions or starts audio. */
final class VoiceCallUiTest {
    private static final class Host extends Activity {
        Intent started;
        final View root;
        Host(Context context, View root) {
            attachBaseContext(context);
            this.root = root;
        }
        @Override public void startActivity(Intent intent) { started = intent; }
        @Override public <T extends View> T findViewById(int id) { return root.findViewById(id); }
    }

    static void run(Context context) {
        Context theme = new ContextThemeWrapper(context, R.style.LinkDeskTheme);
        View root = LayoutInflater.from(theme).inflate(R.layout.linkdesk_talk, new FrameLayout(theme), false);
        Host host = new Host(theme, root);
        String fake = "offline-invitation";
        VoiceCallActivity.open(host, fake, "Offline PC");
        check(host.started.getComponent().getClassName().equals(VoiceCallActivity.class.getName()), "target");
        check(!host.started.toUri(0).contains(fake), "invitation in task intent");
        check(VoiceCallActivity.takeDial(new Intent()) == null, "missing token");
        check(fake.equals(VoiceCallActivity.takeDial(host.started).code), "one use");
        check(VoiceCallActivity.takeDial(host.started) == null, "replayed token");
        TalkDevices choices = new TalkDevices(host);
        Object first = choices.liveRoute();
        check(first != null && root.findViewById(R.id.talkDevices).getVisibility() == View.VISIBLE,
                "routes can change while on system default");
        choices.detach();
        check(first != choices.liveRoute(), "routes isolated between calls");
        choices.detach();
        check(root.<Button>findViewById(R.id.talkInput).getText().toString().contains(
                context.getString(R.string.linkdesk_talk_default)), "default microphone");
        check(root.findViewById(R.id.talkClock).getVisibility() == View.GONE &&
                root.findViewById(R.id.talkMute).getVisibility() == View.GONE, "no automatic call");
        Button action = root.findViewById(R.id.talkAction);
        check(action.getText().toString().equals(context.getString(R.string.linkdesk_voice_talk)), "explicit call");
        for (int width : new int[]{540, 1080}) {
            int height = 1620 - width;
            root.measure(View.MeasureSpec.makeMeasureSpec(width, View.MeasureSpec.EXACTLY),
                    View.MeasureSpec.makeMeasureSpec(height, View.MeasureSpec.EXACTLY));
            root.layout(0, 0, width, height);
            check(action.getHeight() >= 68 && action.getLineCount() == 1, "call button size");
            check(root.findViewById(R.id.talkControls).getBottom() <= height, "actions fit");
            check(root.findViewById(R.id.talkScroll).getHeight() > 0, "devices visible");
        }
        VoiceCallActivity.MicrophoneGate gate = new VoiceCallActivity.MicrophoneGate();
        check(gate.canSend(0) && gate.toggle(10), "mute");
        check(!gate.canSend(10) && !gate.canSend(2000), "no microphone data during mute");
        check(!gate.toggle(2010) && !gate.canSend(2129) && gate.canSend(2130), "discard buffered input");
        check(new VoiceCallActivity.MicrophoneGate().canSend(0), "separate call");
    }

    private static void check(boolean ok, String step) {
        if (!ok) throw new AssertionError("Voice-only dial screen: " + step);
    }
}
