package com.limelight;

import com.limelight.binding.audio.VoiceSession;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

/** Pure Java. No Android environment, microphone, speaker or peer is used. */
public final class CallDeviceRouteTest {
    private static final class Driver implements CallDeviceRoute.Driver<String> {
        final List<String> requests = new ArrayList<>();
        String actual;
        int checks;

        @Override public boolean prefer(String device) {
            requests.add(device);
            if ("exception".equals(device)) throw new IllegalStateException();
            return !"missing".equals(device);
        }

        @Override public boolean matches(String device) {
            ++checks;
            return device.equals(actual);
        }
    }

    private static final class FakeCall implements VoiceSession.AudioDevice, VoiceSession.Transport {
        final Driver driver = new Driver();
        final CallDeviceRoute<String> route = new CallDeviceRoute<>(null, (revision, device) -> {
            assert revision == 2 && "usb".equals(device);
            ++this.rollbacks;
        });
        int starts, stops, frames, rollbacks;
        @Override public int start(int mode) { ++starts; return 42; }
        @Override public int state(int id) {
            assert id == 42;
            return frames < 100 ? VoiceSession.READY : VoiceSession.STOPPED;
        }
        @Override public boolean write(int id, byte[] pcm) {
            assert id == 42 && pcm.length == 640;
            return true;
        }
        @Override public boolean read(int id, byte[] pcm) { return false; }
        @Override public void stop(int id) { ++stops; }
        @Override public void prepare(boolean duplex) { assert duplex; }
        @Override public void start() {}
        @Override public int capture(byte[] pcm, int offset, int count) {
            if (frames == 20) {
                route.select("usb");
                driver.actual = "usb";
            }
            if (frames == 40) route.select("missing");
            if (frames == 60) route.select(null);
            route.update(driver, frames * 20L);
            return count;
        }
        @Override public void play(byte[] pcm) { ++frames; }
        @Override public void stop() {}
        @Override public void release() {}
    }

    public static void main(String[] args) throws InterruptedException {
        Driver mic = new Driver(), speaker = new Driver();
        List<String> restored = new ArrayList<>();
        CallDeviceRoute<String> input = new CallDeviceRoute<>(null, (id, name) -> restored.add(id + "/" + name));
        CallDeviceRoute<String> output = new CallDeviceRoute<>("headset", (id, name) -> restored.add(id + "/" + name));
        input.update(mic, 0);
        output.update(speaker, 0);
        assert mic.requests.isEmpty();
        assert speaker.requests.equals(List.of("headset"));
        speaker.actual = "headset";
        output.update(speaker, 200);
        assert restored.isEmpty();

        // A newer selection supersedes a queued one. The other endpoint stays untouched.
        input.select("discard");
        input.select("usb");
        input.update(mic, 250);
        for (int time = 251; time < 450; time++) input.update(mic, time);
        assert mic.checks == 1;
        mic.actual = "usb";
        input.update(mic, 450);
        assert mic.requests.equals(List.of("usb"));
        input.select("missing");
        input.update(mic, 460);
        assert restored.equals(List.of("3/usb")) && input.isCurrent(3);
        input.select("exception");
        input.update(mic, 480);
        assert !input.isCurrent(3);
        assert restored.equals(List.of("3/usb", "4/usb"));
        assert mic.requests.equals(List.of("usb", "missing", "usb", "exception", "usb"));
        assert speaker.requests.equals(List.of("headset"));

        // Accepted by the API but ignored by Android. Allow asynchronous switching first.
        output.select("bluetooth");
        output.update(speaker, 500);
        output.update(speaker, 1500);
        assert restored.size() == 2;
        output.update(speaker, 1700);
        assert restored.get(2).equals("1/headset");
        assert speaker.requests.equals(List.of("headset", "bluetooth", "headset"));

        // Unplugging the confirmed device falls back once to system policy.
        speaker.actual = null;
        output.update(speaker, 2000);
        output.update(speaker, 3200);
        output.update(speaker, 6000);
        assert restored.size() == 4 && restored.get(3).equals("1/null");
        assert speaker.requests.equals(Arrays.asList("headset", "bluetooth", "headset", null));
        input.select(null);
        input.update(mic, 7000);
        assert mic.requests.get(mic.requests.size() - 1) == null && restored.size() == 4;
        FakeCall fake = new FakeCall();
        CountDownLatch done = new CountDownLatch(1);
        VoiceSession session = new VoiceSession(VoiceSession.TALK, fake, fake, (sender, state) -> {
            if (state == VoiceSession.STOPPED) done.countDown();
        });
        assert session.start() && done.await(3, TimeUnit.SECONDS);
        assert fake.starts == 1 && fake.frames == 100 && fake.stops == 1 && fake.rollbacks == 1;
        assert fake.driver.requests.equals(Arrays.asList("usb", "missing", "usb", null));
        System.out.println("PASS live microphone and speaker switches, rollback, unplug, and one continuous 100-frame session");
    }
}
