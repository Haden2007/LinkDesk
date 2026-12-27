package com.limelight.binding.audio;

import android.annotation.SuppressLint;
import android.media.AudioAttributes;
import android.media.AudioFormat;
import android.media.AudioManager;
import android.media.AudioRecord;
import android.media.AudioTrack;
import android.media.MediaRecorder;
import android.media.audiofx.AcousticEchoCanceler;
import android.os.Build;
import android.os.Process;

import java.nio.ByteBuffer;

/** Per-call OS resources. The desktop audio renderer and system audio settings are independent. */
public final class AndroidVoiceDevice implements VoiceSession.AudioDevice {
    private static final int RATE = VoiceSession.RATE;
    private static final int ENCODING = AudioFormat.ENCODING_PCM_16BIT;
    private AudioRecord recorder;
    private AudioTrack player;
    private ByteBuffer playback;
    private AcousticEchoCanceler echo;
    private boolean started, stopped;

    /** Apply routing to this pair of streams only. Never change the system audio route. */
    public interface Routing {
        void apply(AudioRecord recorder, AudioTrack player);
        void update();
    }
    private final Routing routing;

    public AndroidVoiceDevice() { this(null); }

    public AndroidVoiceDevice(Routing routing) { this.routing = routing; }

    @Override
    @SuppressLint("MissingPermission") // The foreground UI checks RECORD_AUDIO before requesting an authenticated call.
    public void prepare(boolean duplex) {
        Process.setThreadPriority(Process.THREAD_PRIORITY_AUDIO);
        int inputSize = AudioRecord.getMinBufferSize(RATE, AudioFormat.CHANNEL_IN_MONO, ENCODING);
        if (inputSize <= 0) throw new IllegalStateException("No compatible microphone");
        recorder = new AudioRecord(duplex ? MediaRecorder.AudioSource.VOICE_COMMUNICATION : MediaRecorder.AudioSource.MIC,
                RATE, AudioFormat.CHANNEL_IN_MONO, ENCODING, Math.max(inputSize, VoiceSession.FRAME_BYTES * 4));
        if (recorder.getState() != AudioRecord.STATE_INITIALIZED) throw new IllegalStateException("Microphone unavailable");
        if (!duplex) return;
        try {
            if (AcousticEchoCanceler.isAvailable()) {
                echo = AcousticEchoCanceler.create(recorder.getAudioSessionId());
                if (echo != null) echo.setEnabled(true);
            }
        } catch (RuntimeException unavailable) {
            // Some vendor stacks expose the effect but do not support it on this input.
        }
        int outputSize = AudioTrack.getMinBufferSize(RATE, AudioFormat.CHANNEL_OUT_MONO, ENCODING);
        if (outputSize <= 0) throw new IllegalStateException("No compatible output");
        AudioAttributes attributes = new AudioAttributes.Builder()
                .setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
                .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build();
        AudioFormat format = new AudioFormat.Builder().setSampleRate(RATE).setEncoding(ENCODING)
                .setChannelMask(AudioFormat.CHANNEL_OUT_MONO).build();
        player = new AudioTrack(attributes, format, Math.max(outputSize, VoiceSession.FRAME_BYTES * 3),
                AudioTrack.MODE_STREAM, AudioManager.AUDIO_SESSION_ID_GENERATE);
        if (player.getState() != AudioTrack.STATE_INITIALIZED) throw new IllegalStateException("Output unavailable");
        if (routing != null) routing.apply(recorder, player);
        playback = ByteBuffer.allocateDirect(VoiceSession.FRAME_BYTES);
    }

    @Override
    public synchronized void start() {
        if (stopped) return;
        started = true;
        recorder.startRecording();
        if (recorder.getRecordingState() != AudioRecord.RECORDSTATE_RECORDING) {
            throw new IllegalStateException("Microphone did not start");
        }
        if (player != null) player.play();
    }

    @Override
    public int capture(byte[] pcm, int offset, int count) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            // A route change can temporarily stall capture. Keep checking for
            // rollback even when there are no complete frames to play.
            if (routing != null) {
                synchronized (this) {
                    if (stopped) return 0;
                    routing.update();
                }
            }
            return recorder.read(pcm, offset, count, AudioRecord.READ_NON_BLOCKING);
        }
        return recorder.read(pcm, offset, count);
    }

    @Override
    public synchronized void play(byte[] pcm) {
        if (stopped) return;
        playback.clear();
        playback.put(pcm);
        playback.flip();
        // A congested output must not block capture or accumulate old speech.
        if (player.write(playback, pcm.length, AudioTrack.WRITE_NON_BLOCKING) < 0) {
            throw new IllegalStateException("Voice output failed");
        }
    }

    @Override
    public synchronized void stop() {
        stopped = true;
        // prepare() may still be constructing the audio objects on the worker.
        // It cannot start them after this point and releases them on return.
        if (!started) return;
        started = false;
        // Also unblock the legacy API 21–22 read. Only the worker releases the objects.
        try {
            if (recorder != null && recorder.getRecordingState() == AudioRecord.RECORDSTATE_RECORDING) recorder.stop();
        } catch (RuntimeException ignored) {}
        try {
            if (player != null && player.getPlayState() == AudioTrack.PLAYSTATE_PLAYING) {
                player.pause();
                player.flush();
            }
        } catch (RuntimeException ignored) {}
    }

    @Override
    public synchronized void release() {
        // A broken effect or audio route must not prevent recorder teardown.
        try { if (recorder != null) recorder.release(); } catch (RuntimeException ignored) {}
        try { if (echo != null) echo.release(); } catch (RuntimeException ignored) {}
        try { if (player != null) player.release(); } catch (RuntimeException ignored) {}
        echo = null;
        recorder = null;
        player = null;
        playback = null;
    }
}
