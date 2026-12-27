#include "voice_audio.h"
#include "voice_frames.h"

#ifdef LINKDESK_DIRECT_OHOS
#include <ohaudio/native_audiostreambuilder.h>
#include <ohaudio/native_audiocapturer.h>
#include <ohaudio/native_audiorenderer.h>
#include <atomic>
#include <mutex>

// The public/review build can also be linked to an older direct library.
extern "C" {
int LDVoiceStart(int mode) __attribute__((weak));
int LDVoiceState(int id) __attribute__((weak));
void LDVoiceStop(int id) __attribute__((weak));
int LDVoiceWrite(int id, void* data, int size) __attribute__((weak));
int LDVoiceRead(int id, void* data, int size) __attribute__((weak));
}

namespace ldvoice {
namespace {
constexpr int Ready = 2;
constexpr int NoDevice = 6;
std::mutex control;
std::atomic<int> current{0};
std::atomic<bool> interrupted{false};
std::atomic<bool> muted{true};
int mode = 0;
OH_AudioCapturer* input = nullptr;
OH_AudioRenderer* output = nullptr;
CaptureFrames capture;
RenderFrames render;

void OnCapture(OH_AudioCapturer*, void*, void* data, int32_t length) {
    const int id = current.load();
    if (!id || muted.load() || interrupted.load() || !data || length <= 0) return;
    capture.push(data, length, [id](void* frame) {
        if (!muted.load() && !interrupted.load() && current.load() == id) {
            LDVoiceWrite(id, frame, FrameSize);
        }
    });
}

OH_AudioData_Callback_Result OnRender(OH_AudioRenderer*, void*, void* data, int32_t length) {
    const int id = current.load();
    if (!data || length <= 0) return AUDIO_DATA_CALLBACK_RESULT_INVALID;
    if (id && !interrupted.load()) {
        render.fill(data, length, [id](void* frame) { return LDVoiceRead(id, frame, FrameSize) == 1; });
    } else {
        std::memset(data, 0, length);
    }
    return AUDIO_DATA_CALLBACK_RESULT_VALID;
}

void Interrupt(OH_AudioInterrupt_Hint hint) {
    if (hint == AUDIOSTREAM_INTERRUPT_HINT_PAUSE || hint == AUDIOSTREAM_INTERRUPT_HINT_STOP) {
        interrupted.store(true);
    }
}

struct Builder {
    OH_AudioStreamBuilder* handle = nullptr;
    ~Builder() { if (handle) OH_AudioStreamBuilder_Destroy(handle); }

    bool configure(OH_AudioStream_Type type) {
        return OH_AudioStreamBuilder_Create(&handle, type) == AUDIOSTREAM_SUCCESS && handle &&
            OH_AudioStreamBuilder_SetSamplingRate(handle, 16000) == AUDIOSTREAM_SUCCESS &&
            OH_AudioStreamBuilder_SetChannelCount(handle, 1) == AUDIOSTREAM_SUCCESS &&
            OH_AudioStreamBuilder_SetSampleFormat(handle, AUDIOSTREAM_SAMPLE_S16LE) == AUDIOSTREAM_SUCCESS &&
            OH_AudioStreamBuilder_SetEncodingType(handle, AUDIOSTREAM_ENCODING_TYPE_RAW) == AUDIOSTREAM_SUCCESS;
    }
};

bool StartCapture() {
    Builder b;
    if (!b.configure(AUDIOSTREAM_TYPE_CAPTURER)) return false;
    auto* h = b.handle;
    if (OH_AudioStreamBuilder_SetCapturerInfo(h, AUDIOSTREAM_SOURCE_TYPE_VOICE_COMMUNICATION) != AUDIOSTREAM_SUCCESS ||
        OH_AudioStreamBuilder_SetCapturerReadDataCallback(h, OnCapture, nullptr) != AUDIOSTREAM_SUCCESS ||
        OH_AudioStreamBuilder_SetCapturerInterruptCallback(h, [](OH_AudioCapturer*, void*,
            OH_AudioInterrupt_ForceType, OH_AudioInterrupt_Hint hint) { Interrupt(hint); }, nullptr) != AUDIOSTREAM_SUCCESS ||
        OH_AudioStreamBuilder_SetCapturerErrorCallback(h, [](OH_AudioCapturer*, void*, OH_AudioStream_Result) {
            interrupted.store(true);
        }, nullptr) != AUDIOSTREAM_SUCCESS ||
        OH_AudioStreamBuilder_GenerateCapturer(h, &input) != AUDIOSTREAM_SUCCESS || !input ||
        OH_AudioCapturer_Start(input) != AUDIOSTREAM_SUCCESS) {
        return false;
    }
    muted.store(false);
    return true;
}

bool StartRender() {
    Builder b;
    if (!b.configure(AUDIOSTREAM_TYPE_RENDERER)) return false;
    auto* h = b.handle;
    return OH_AudioStreamBuilder_SetRendererInfo(h, AUDIOSTREAM_USAGE_VOICE_COMMUNICATION) == AUDIOSTREAM_SUCCESS &&
        OH_AudioStreamBuilder_SetRendererPrivacy(h, AUDIO_STREAM_PRIVACY_TYPE_PRIVATE) == AUDIOSTREAM_SUCCESS &&
        OH_AudioStreamBuilder_SetRendererWriteDataCallback(h, OnRender, nullptr) == AUDIOSTREAM_SUCCESS &&
        OH_AudioStreamBuilder_SetRendererInterruptCallback(h, [](OH_AudioRenderer*, void*,
            OH_AudioInterrupt_ForceType, OH_AudioInterrupt_Hint hint) { Interrupt(hint); }, nullptr) == AUDIOSTREAM_SUCCESS &&
        OH_AudioStreamBuilder_SetRendererErrorCallback(h, [](OH_AudioRenderer*, void*, OH_AudioStream_Result) {
            interrupted.store(true);
        }, nullptr) == AUDIOSTREAM_SUCCESS &&
        OH_AudioStreamBuilder_GenerateRenderer(h, &output) == AUDIOSTREAM_SUCCESS && output &&
        OH_AudioRenderer_Start(output) == AUDIOSTREAM_SUCCESS;
}

void StopCapture() {
    muted.store(true);
    if (input) {
        OH_AudioCapturer_Stop(input);
        OH_AudioCapturer_Release(input);
        input = nullptr;
    }
    capture.reset();
}

void Close() {
    const int id = current.exchange(0);
    if (!id) return;
    LDVoiceStop(id);
    StopCapture();
    if (output) {
        OH_AudioRenderer_Stop(output);
        OH_AudioRenderer_Release(output);
        output = nullptr;
    }
    render.reset();
    mode = 0;
}
} // namespace

int Start(int requested) {
    std::lock_guard<std::mutex> lock(control);
    if (current.load() || (requested != 1 && requested != 2) ||
        !LDVoiceStart || !LDVoiceState || !LDVoiceStop || !LDVoiceWrite || !LDVoiceRead) return 0;
    const int id = LDVoiceStart(requested);
    if (id > 0) {
        current.store(id);
        mode = requested;
        interrupted.store(false);
    }
    return id;
}

int State(int id) {
    std::lock_guard<std::mutex> lock(control);
    if (id <= 0 || id != current.load()) return 0;
    const int state = interrupted.load() ? NoDevice : LDVoiceState(id);
    if (state != 1 && state != Ready) Close();
    return state;
}

bool Open(int id) {
    std::lock_guard<std::mutex> lock(control);
    if (id <= 0 || id != current.load() || input || output || LDVoiceState(id) != Ready) return false;
    if ((mode == 1 && !StartRender()) || !StartCapture() || interrupted.load() || LDVoiceState(id) != Ready) {
        Close();
        return false;
    }
    return true;
}

bool Mute(int id, bool mute) {
    std::lock_guard<std::mutex> lock(control);
    if (id <= 0 || id != current.load() || LDVoiceState(id) != Ready) return false;
    if (mute) {
        StopCapture();
    } else if (!input && (!StartCapture() || interrupted.load())) {
        Close();
        return false;
    }
    return true;
}

void End(int id) {
    std::lock_guard<std::mutex> lock(control);
    if (id == 0 || id == current.load()) Close();
}
} // namespace ldvoice
#else
namespace ldvoice {
int Start(int) { return 0; }
int State(int) { return 0; }
bool Open(int) { return false; }
bool Mute(int, bool) { return false; }
void End(int) {}
}
#endif
