#include "videodec.h"
#include "diag.h"

#include <multimedia/player_framework/native_avcodec_base.h>
#include <multimedia/player_framework/native_avbuffer.h>
#include <multimedia/player_framework/native_avformat.h>
#include <multimedia/player_framework/native_avcodec_videodecoder.h>
#include <native_window/external_window.h>

#include <algorithm>
#include <array>
#include <atomic>
#include <cmath>
#include <cstring>
#include <deque>
#include <limits>
#include <mutex>
#include <string>
#include <vector>

namespace videodec {

namespace {

struct PendingFrame {
    std::vector<unsigned char> data;
    int64_t ptsUs = 0;
    uint64_t submittedUs = 0;
    int64_t captureUpperUs = 0;
    bool keyFrame = false;
};

struct FreeBuffer {
    uint32_t index = 0;
    OH_AVBuffer* buffer = nullptr;
};

std::mutex g_mutex;
OH_AVCodec* g_codec = nullptr;
OHNativeWindow* g_window = nullptr;
std::atomic<uint64_t> g_surfaceId{0};
bool g_configured = false;
std::deque<PendingFrame> g_pendingFrames;
std::deque<FreeBuffer> g_freeInput;
int g_width = 0;
int g_height = 0;
std::atomic<uint64_t> g_decodedFrames{0};
std::atomic<uint64_t> g_lastRenderUs{0};
std::atomic<uint64_t> g_peakRenderGapUs{0};
struct FrameStamp {
    int64_t pts = -1;
    uint64_t submittedUs = 0;
    int64_t captureUpperUs = 0;
};
std::mutex g_stampMutex;
std::array<FrameStamp, 64> g_stamps{};
size_t g_nextStamp = 0;
// These timestamps and their write index share g_stampMutex with the frame stamps.
std::array<int64_t, 16> g_keyTransitions{};
size_t g_nextKeyTransition = 0;
int64_t g_frameIntervalUs = 0;
int64_t g_previousPtsUs = -1;
int64_t g_previousTargetUs = 0;
int64_t g_displayTickUs = 0;
int64_t g_displayPeriodUs = 0;
std::atomic<int64_t> g_interactiveUntilUs{0};
constexpr int kKeyboardLeadQuarters = 3;
constexpr int64_t kNoKeyboardPacing = std::numeric_limits<int64_t>::max();
std::atomic<int64_t> g_keyboardPacingFromUs{kNoKeyboardPacing};
std::atomic<int64_t> g_localDecodeUs{-1};
std::atomic<bool> g_timedRendering{true};

// Estimate the source-to-decoder clock offset without treating a late wireless
// packet as a permanent change in the playout clock. Protected by g_stampMutex.
struct SourceClock {
    std::array<int64_t, 96> samples{};
    size_t next = 0;
    size_t count = 0;
    int64_t offset = 0;
    int64_t lastPts = -1;
    int64_t lastSlot = 0;

    void Reset() {
        next = count = 0;
        lastPts = -1;
        lastSlot = 0;
    }

    int64_t Target(int64_t pts, int64_t now, int64_t period, int64_t tick, int leadQuarters) {
        if (pts <= lastPts || pts - lastPts > 150000) Reset();
        const int64_t step = lastPts < 0 ? 0 : pts - lastPts;
        lastPts = pts;
        samples[next] = now - pts;
        next = (next + 1) % samples.size();
        count = std::min(count + 1, samples.size());
        if (count == 1 || next % 16 == 0) {
            auto sorted = samples;
            auto middle = sorted.begin() + count / 2;
            std::nth_element(sorted.begin(), middle, sorted.begin() + count);
            offset = *middle;
        }
        if (leadQuarters == 0 || count < 16) {
            lastSlot = 0;
            return 0;
        }
        const int64_t phase = tick - period / 3;
        const auto snap = [phase, period](int64_t at) -> int64_t {
            return phase + std::llround(double(at - phase) / period) * period;
        };
        const int64_t predicted = pts + offset + period * leadQuarters / 4;
        int64_t slot = snap(predicted);
        if (lastSlot && step > 0 && step < 4 * period) {
            const int64_t frames = std::max<int64_t>(1, std::llround(double(step) / period));
            const int64_t following = snap(lastSlot) + frames * period;
            if (std::abs(following - predicted) < period * 5 / 4) slot = following;
        }
        // Two decoded frames can otherwise land on the same refresh while a key is held.
        // Reserve separate slots only when both the source estimate and the
        // current callback allow the next slot within a single refresh.
        if (leadQuarters == kKeyboardLeadQuarters) {
            int64_t firstFuture = snap(now);
            if (firstFuture < now) {
                firstFuture += period;
            }
            int64_t candidate = std::max(slot, firstFuture);
            if (lastSlot && step > 0 && step < 2 * period) {
                candidate = std::max(candidate, snap(lastSlot) + period);
            }
            if (candidate <= now + period && candidate <= predicted + period) {
                slot = candidate;
            }
            lastSlot = std::max(now, slot);
        } else {
            lastSlot = slot;
        }
        return std::clamp(slot, now, now + period * 7 / 2);
    }
};
SourceClock g_sourceClock;

bool g_waitingKeyFrame = true;
bool g_allowShortInputBurst = false;
constexpr unsigned kFullRange = 1;
constexpr unsigned kStretch = 2;
std::atomic<unsigned> g_outputOptions{0};

const char* MimeForFormat(int format) {
    switch (format) {
        case VIDEO_FORMAT_H264: return OH_AVCODEC_MIMETYPE_VIDEO_AVC;
        case VIDEO_FORMAT_H265:
        case VIDEO_FORMAT_H265_MAIN10: return OH_AVCODEC_MIMETYPE_VIDEO_HEVC;
        case VIDEO_FORMAT_AV1_MAIN8:
        case VIDEO_FORMAT_AV1_MAIN10: return OH_AVCODEC_MIMETYPE_VIDEO_AV1;
        default: return nullptr;
    }
}

// Destroys a decoder/window pair. Never call while holding g_mutex: these
// calls may block for a long time and would stall the UI and decode threads.
void DestroyPair(OH_AVCodec* codec, OHNativeWindow* window) {
    if (codec != nullptr) {
        OH_VideoDecoder_Stop(codec);
        OH_VideoDecoder_Destroy(codec);
    }
    if (window != nullptr) {
        OH_NativeWindow_DestroyNativeWindow(window);
    }
}

void PushInputLocked(uint32_t index, OH_AVBuffer* buffer, const PendingFrame& frame) {
    uint8_t* addr = OH_AVBuffer_GetAddr(buffer);
    OH_AVCodec* codec = g_codec;
    if (addr == nullptr || codec == nullptr) {
        if (codec != nullptr) {
            OH_VideoDecoder_PushInputBuffer(codec, index);
        }
        return;
    }
    int32_t capacity = OH_AVBuffer_GetCapacity(buffer);
    if (capacity > 0 && static_cast<size_t>(capacity) < frame.data.size()) {
        static std::atomic<uint64_t> warns{0};
        uint64_t w = warns.fetch_add(1) + 1;
        if (w == 1 || w % 100 == 0) {
            mdiag::Log("vdec", "input buffer too small consider drop: need=%zu cap=%d",
                       frame.data.size(), capacity);
        }
        OH_VideoDecoder_PushInputBuffer(codec, index);
        return;
    }
    memcpy(addr, frame.data.data(), frame.data.size());
    OH_AVCodecBufferAttr attr;
    memset(&attr, 0, sizeof(attr));
    attr.pts = frame.ptsUs;
    attr.size = static_cast<int32_t>(frame.data.size());
    attr.flags = frame.keyFrame ? AVCODEC_BUFFER_FLAGS_SYNC_FRAME : AVCODEC_BUFFER_FLAGS_NONE;
    OH_AVBuffer_SetBufferAttr(buffer, &attr);
    {
        std::lock_guard<std::mutex> lock(g_stampMutex);
        g_stamps[g_nextStamp] = {attr.pts, frame.submittedUs, frame.captureUpperUs};
        g_nextStamp = (g_nextStamp + 1) % g_stamps.size();
    }
    OH_VideoDecoder_PushInputBuffer(codec, index);
}

void DrainLocked() {
    while (!g_pendingFrames.empty() && !g_freeInput.empty()) {
        FreeBuffer fb = g_freeInput.front();
        g_freeInput.pop_front();
        PendingFrame frame = std::move(g_pendingFrames.front());
        g_pendingFrames.pop_front();
        PushInputLocked(fb.index, fb.buffer, frame);
    }
}

// Called with g_mutex held when at least two compressed frames are waiting.
bool CanRetainInputBurst(size_t incomingBytes, bool keyFrame) {
    constexpr uint64_t maxAgeUs = 35000;
    constexpr uint64_t maxBytes = 1024 * 1024;
    if (!g_allowShortInputBurst || keyFrame || g_pendingFrames.size() >= 5 ||
        mdiag::NowUs() - g_pendingFrames.front().submittedUs >= maxAgeUs) {
        return false;
    }
    uint64_t bytes = incomingBytes;
    for (const auto& queued : g_pendingFrames) bytes += queued.data.size();
    return bytes <= maxBytes;
}

void OnError(OH_AVCodec*, int32_t errorCode, void*) {
    mdiag::Log("vdec", "decoder error %d", errorCode);
}

void OnStreamChanged(OH_AVCodec*, OH_AVFormat* format, void*) {
    int32_t width = 0;
    int32_t height = 0;
    if (format != nullptr) {
        OH_AVFormat_GetIntValue(format, OH_MD_KEY_VIDEO_PIC_WIDTH, &width);
        OH_AVFormat_GetIntValue(format, OH_MD_KEY_VIDEO_PIC_HEIGHT, &height);
    }
    mdiag::Log("vdec", "stream changed %dx%d", width, height);
    std::lock_guard<std::mutex> lock(g_mutex);
    g_width = width;
    g_height = height;
}

void OnNeedInputBuffer(OH_AVCodec*, uint32_t index, OH_AVBuffer* buffer, void*) {
    std::lock_guard<std::mutex> lock(g_mutex);
    if (!g_configured) {
        return;
    }
    g_freeInput.push_back(FreeBuffer{index, buffer});
    DrainLocked();
}

FrameStamp* FindStampLocked(int64_t pts) {
    for (auto& stamp : g_stamps) {
        if (stamp.submittedUs && stamp.pts == pts) return &stamp;
    }
    return nullptr;
}

// Host capture precedes first packet arrival by encoding and network transit.
// Subtract only known durations, leaving the unknown transit time in the bound.
int64_t CaptureUpperBoundUs(uint64_t submittedUs, uint64_t receiverNowUs,
                            uint64_t firstPacketUs, uint16_t hostLatencyTenthsMs) {
    if (!hostLatencyTenthsMs || !firstPacketUs || receiverNowUs < firstPacketUs) return 0;
    const uint64_t receiveAgeUs = receiverNowUs - firstPacketUs;
    if (receiveAgeUs >= 150000) return 0;
    const uint64_t knownElapsedUs = receiveAgeUs + uint64_t(hostLatencyTenthsMs) * 100;
    return submittedUs > knownElapsedUs ? int64_t(submittedUs - knownElapsedUs) : 0;
}

int64_t KeyboardAdvanceUs(int64_t captureUpperUs, int64_t periodUs) {
    int64_t precedingKeyUs = 0;
    for (const int64_t keyUs : g_keyTransitions) {
        if (keyUs <= captureUpperUs) precedingKeyUs = std::max(precedingKeyUs, keyUs);
    }
    if (!precedingKeyUs) return 0;
    // Advance by one refresh while the first response is likely to arrive,
    // then return to ordinary pacing over the next five refreshes.
    const int64_t ageUs = captureUpperUs - precedingKeyUs;
    const int64_t rampUs = 5 * periodUs;
    const int64_t remainingUs = std::clamp(8 * periodUs - ageUs, int64_t(0), rampUs);
    return periodUs * remainingUs / rampUs;
}

int64_t PresentationTimeUs(int64_t pts) {
    const int64_t now = static_cast<int64_t>(mdiag::NowUs());
    std::lock_guard<std::mutex> lock(g_stampMutex);
    const bool stream120 = g_frameIntervalUs == 1000000 / 120;
    const int64_t interactiveUntil = g_interactiveUntilUs.load(std::memory_order_relaxed);
    // Let scrolling and tap animations finish before rebuilding a video reserve.
    const bool interactive = now < interactiveUntil || (stream120 && now - interactiveUntil < 1300000);
    const int64_t tickAge = now - g_displayTickUs;
    // Use the calibrated clock only for a matching 120 Hz desktop and panel.
    if (pts >= 0 && stream120 && g_displayPeriodUs > 0 &&
        std::abs(g_displayPeriodUs - g_frameIntervalUs) < g_frameIntervalUs / 20 &&
        tickAge >= -1000 && tickAge < 5 * g_displayPeriodUs) {
        int leadQuarters = 9;
        int64_t advanceUs = 0;
        if (interactive) {
            const int64_t pacingFromUs = g_keyboardPacingFromUs.load(std::memory_order_relaxed);
            leadQuarters = now >= pacingFromUs ? kKeyboardLeadQuarters : 0;
            const FrameStamp* stamp = pacingFromUs != kNoKeyboardPacing ? FindStampLocked(pts) : nullptr;
            if (stamp && stamp->captureUpperUs > 0) {
                leadQuarters = 6;
                advanceUs = KeyboardAdvanceUs(stamp->captureUpperUs, g_displayPeriodUs);
            }
        }
        const int64_t target = g_sourceClock.Target(pts, now, g_displayPeriodUs, g_displayTickUs, leadQuarters);
        if (target) {
            g_previousPtsUs = pts;
            g_previousTargetUs = std::max(now, target - advanceUs);
            return g_previousTargetUs;
        }
    } else {
        g_sourceClock.Reset();
    }
    if (!g_frameIntervalUs || interactive) {
        g_previousPtsUs = -1;
        return now;
    }
    int64_t target = now;
    if (g_previousPtsUs >= 0 && pts > g_previousPtsUs) {
        const int64_t step = pts - g_previousPtsUs;
        if (step <= 2 * g_frameIntervalUs) {
            if (g_displayPeriodUs > 0 && std::abs(g_displayPeriodUs - g_frameIntervalUs) < g_frameIntervalUs / 20 &&
                tickAge >= -1000 && tickAge < 5 * g_frameIntervalUs) {
                // Submit inside separate refresh intervals while the output is bursting.
                const int64_t period = g_displayPeriodUs;
                const int64_t phase = g_displayTickUs - period / 3;
                const int64_t nearest = phase + std::llround(double(now - phase) / period) * period;
                const int64_t following = phase + (std::llround(double(g_previousTargetUs - phase) / period) + 1) * period;
                target = std::clamp(std::max(nearest, following), now, now + 3 * period / 2);
            } else {
                // Source timestamps still space bursts if the panel changes modes.
                target = std::clamp(g_previousTargetUs + step - g_frameIntervalUs / 64,
                                    now, now + g_frameIntervalUs);
            }
        }
    }
    g_previousPtsUs = pts;
    g_previousTargetUs = target;
    return target;
}

void OnNewOutputBuffer(OH_AVCodec* codec, uint32_t index, OH_AVBuffer* buffer, void*) {
    if (codec == nullptr) {
        return;
    }
    OH_AVCodecBufferAttr attr{};
    const bool hasPts = buffer && OH_AVBuffer_GetBufferAttr(buffer, &attr) == AV_ERR_OK;
    OH_AVErrCode ret;
    if (g_timedRendering.load()) {
        ret = OH_VideoDecoder_RenderOutputBufferAtTime(codec, index, PresentationTimeUs(hasPts ? attr.pts : -1) * 1000);
        if (ret == AV_ERR_UNSUPPORT) {
            g_timedRendering.store(false);
            ret = OH_VideoDecoder_RenderOutputBuffer(codec, index);
        }
    } else {
        ret = OH_VideoDecoder_RenderOutputBuffer(codec, index);
    }
    if (ret != AV_ERR_OK) {
        static std::atomic<uint64_t> fails{0};
        uint64_t f = fails.fetch_add(1) + 1;
        if (f == 1 || f % 100 == 0) {
            mdiag::Log("vdec", "render output failed rc=%d", ret);
        }
        OH_VideoDecoder_FreeOutputBuffer(codec, index);
        return;
    }
    uint64_t now = mdiag::NowUs();
    int64_t elapsedUs = -1;
    if (hasPts) {
        std::lock_guard<std::mutex> lock(g_stampMutex);
        if (auto* stamp = FindStampLocked(attr.pts)) {
            elapsedUs = static_cast<int64_t>(now - stamp->submittedUs);
            stamp->submittedUs = 0;
        }
    }
    g_localDecodeUs.store(elapsedUs);
    uint64_t previous = g_lastRenderUs.exchange(now);
    if (previous != 0 && now > previous) {
        uint64_t gap = now - previous;
        uint64_t peak = g_peakRenderGapUs.load();
        while (gap > peak && !g_peakRenderGapUs.compare_exchange_weak(peak, gap)) {
        }
    }
    uint64_t n = g_decodedFrames.fetch_add(1) + 1;
    if (n == 1 || n % 300 == 0) {
        mdiag::Log("vdec", "rendered frames=%llu", static_cast<unsigned long long>(n));
    }
}

} // namespace

void NotifyInput(bool held, InputUpdate update) {
    constexpr int64_t inputResponseUs = 200000;
    constexpr int64_t keyResponseUs = 64000;
    const int64_t now = static_cast<int64_t>(mdiag::NowUs());
    if (update == InputUpdate::KeyTransition) {
        std::lock_guard<std::mutex> lock(g_stampMutex);
        g_keyTransitions[g_nextKeyTransition] = now;
        g_nextKeyTransition = (g_nextKeyTransition + 1) % g_keyTransitions.size();
    }
    if (update == InputUpdate::Other) {
        g_keyboardPacingFromUs.store(kNoKeyboardPacing, std::memory_order_relaxed);
    } else if (update == InputUpdate::KeyTransition ||
               g_keyboardPacingFromUs.load(std::memory_order_relaxed) == kNoKeyboardPacing) {
        g_keyboardPacingFromUs.store(now + keyResponseUs, std::memory_order_relaxed);
    }
    g_interactiveUntilUs.store(held ? std::numeric_limits<int64_t>::max() : now + inputResponseUs,
                               std::memory_order_relaxed);
}

void SetDisplayTiming(int64_t frameNs, int64_t nextFrameNs) {
    if (frameNs <= 0 || nextFrameNs <= frameNs) return;
    std::lock_guard<std::mutex> lock(g_stampMutex);
    g_displayTickUs = frameNs / 1000;
    g_displayPeriodUs = (nextFrameNs - frameNs) / 1000;
}

void SetSurfaceId(const std::string& surfaceId) {
    uint64_t id = 0;
    try {
        id = std::stoull(surfaceId);
    } catch (...) {
        id = 0;
    }
    g_surfaceId.store(id);
    mdiag::Log("vdec", "surface id set: %s", surfaceId.c_str());
}

bool IsReady() {
    std::lock_guard<std::mutex> lock(g_mutex);
    return g_configured && g_codec != nullptr;
}

bool Setup(int videoFormat, int width, int height, int fps) {
    // Detach the old pair first; destroy it outside the lock.
    OH_AVCodec* oldCodec = nullptr;
    OHNativeWindow* oldWindow = nullptr;
    {
        std::lock_guard<std::mutex> lock(g_mutex);
        oldCodec = g_codec;
        oldWindow = g_window;
        g_codec = nullptr;
        g_window = nullptr;
        g_configured = false;
        g_pendingFrames.clear();
        g_freeInput.clear();
    }
    DestroyPair(oldCodec, oldWindow);
    g_timedRendering.store(true);
    {
        std::lock_guard<std::mutex> lock(g_stampMutex);
        g_stamps.fill(FrameStamp{});
        g_keyTransitions.fill(0);
        g_nextKeyTransition = 0;
        g_nextStamp = 0;
        g_sourceClock.Reset();
        g_keyboardPacingFromUs.store(kNoKeyboardPacing, std::memory_order_relaxed);
        g_frameIntervalUs = fps > 60 ? 1000000 / fps : 0;
        g_previousPtsUs = -1;
        g_previousTargetUs = 0;
        g_displayTickUs = 0;
        g_displayPeriodUs = 0;
        g_localDecodeUs.store(-1);
    }

    const char* mime = MimeForFormat(videoFormat);
    if (mime == nullptr) {
        mdiag::Log("vdec", "unsupported video format %d", videoFormat);
        return false;
    }
    uint64_t surfaceId = g_surfaceId.load();
    if (surfaceId == 0) {
        mdiag::Log("vdec", "no surface id yet, decoder skipped");
        return false;
    }

    OHNativeWindow* window = nullptr;
    int32_t winRet = OH_NativeWindow_CreateNativeWindowFromSurfaceId(surfaceId, &window);
    if (winRet != 0 || window == nullptr) {
        mdiag::Log("vdec", "create native window failed: %d", winRet);
        return false;
    }

    OH_AVCodec* codec = OH_VideoDecoder_CreateByMime(mime);
    if (codec == nullptr) {
        mdiag::Log("vdec", "create decoder failed for %s", mime);
        OH_NativeWindow_DestroyNativeWindow(window);
        return false;
    }

    OH_AVCodecCallback cb;
    cb.onError = OnError;
    cb.onStreamChanged = OnStreamChanged;
    cb.onNeedInputBuffer = OnNeedInputBuffer;
    cb.onNewOutputBuffer = OnNewOutputBuffer;
    if (OH_VideoDecoder_RegisterCallback(codec, cb, nullptr) != AV_ERR_OK) {
        mdiag::Log("vdec", "register callback failed");
        DestroyPair(codec, window);
        return false;
    }

    OH_AVFormat* format = OH_AVFormat_Create();
    if (format == nullptr) {
        DestroyPair(codec, window);
        return false;
    }
    OH_AVFormat_SetIntValue(format, OH_MD_KEY_WIDTH, width);
    OH_AVFormat_SetIntValue(format, OH_MD_KEY_HEIGHT, height);
    OH_AVFormat_SetDoubleValue(format, OH_MD_KEY_FRAME_RATE, static_cast<double>(fps));
    if (fps > 60) {
        // Let the compositor follow the hardware decoder's Surface during high-FPS playback.
        OH_AVFormat_SetIntValue(format, OH_MD_KEY_VIDEO_DECODER_OUTPUT_ENABLE_VRR, 1);
    }
    OH_AVFormat_SetIntValue(format, OH_MD_KEY_VIDEO_ENABLE_LOW_LATENCY, 1);
    const unsigned outputOptions = g_outputOptions.load();
    OH_AVFormat_SetIntValue(format, OH_MD_KEY_RANGE_FLAG, (outputOptions & kFullRange) ? 1 : 0);
    if (videoFormat == VIDEO_FORMAT_H264 || videoFormat == VIDEO_FORMAT_H265 || videoFormat == VIDEO_FORMAT_AV1_MAIN8) {
        OH_AVFormat_SetIntValue(format, OH_MD_KEY_COLOR_PRIMARIES, COLOR_PRIMARY_BT709);
        OH_AVFormat_SetIntValue(format, OH_MD_KEY_TRANSFER_CHARACTERISTICS, TRANSFER_CHARACTERISTIC_BT709);
        OH_AVFormat_SetIntValue(format, OH_MD_KEY_MATRIX_COEFFICIENTS, MATRIX_COEFFICIENT_BT709);
    }
    if (videoFormat == VIDEO_FORMAT_H265_MAIN10) {
        OH_AVFormat_SetIntValue(format, OH_MD_KEY_PROFILE, static_cast<int32_t>(HEVC_PROFILE_MAIN_10));
    }
    int32_t ret = OH_VideoDecoder_Configure(codec, format);
    OH_AVFormat_Destroy(format);
    if (ret != AV_ERR_OK) {
        mdiag::Log("vdec", "configure failed: %d", ret);
        DestroyPair(codec, window);
        return false;
    }
    if (OH_VideoDecoder_SetSurface(codec, window) != AV_ERR_OK ||
        OH_VideoDecoder_Prepare(codec) != AV_ERR_OK) {
        mdiag::Log("vdec", "set surface/prepare failed");
        DestroyPair(codec, window);
        return false;
    }
    const auto scaling = (outputOptions & kStretch) ? OH_SCALING_MODE_SCALE_TO_WINDOW_V2 : OH_SCALING_MODE_SCALE_FIT_V2;
    const int32_t scalingResult = OH_NativeWindow_NativeWindowSetScalingModeV2(window, scaling);
    if (scalingResult != 0) {
        mdiag::Log("vdec", "could not set surface scaling: %d", scalingResult);
    }

    {
        std::lock_guard<std::mutex> lock(g_mutex);
        g_codec = codec;
        g_window = window;
        g_width = width;
        g_height = height;
        g_configured = true;
        g_allowShortInputBurst = fps == 120;
        g_waitingKeyFrame = true;
        g_decodedFrames.store(0);
        g_lastRenderUs.store(0);
        g_peakRenderGapUs.store(0);
    }

    if (OH_VideoDecoder_Start(codec) != AV_ERR_OK) {
        mdiag::Log("vdec", "start failed");
        {
            std::lock_guard<std::mutex> lock(g_mutex);
            g_codec = nullptr;
            g_window = nullptr;
            g_configured = false;
        }
        DestroyPair(codec, window);
        return false;
    }

    mdiag::Log("vdec", "decoder started %s %dx%d@%d surface=%llu",
               mime, width, height, fps, static_cast<unsigned long long>(surfaceId));
    return true;
}

bool Submit(PDECODE_UNIT du) {
    if (du == nullptr || du->fullLength <= 0) {
        return true;
    }
    std::lock_guard<std::mutex> lock(g_mutex);
    if (!g_configured || g_codec == nullptr) {
        return true;
    }
    if (g_pendingFrames.size() >= 2 &&
        !CanRetainInputBurst(static_cast<size_t>(du->fullLength), du->frameType == FRAME_TYPE_IDR)) {
        // Dropping a compressed reference frame breaks subsequent inter-frames.
        g_pendingFrames.clear();
        g_waitingKeyFrame = true;
    }
    if (g_waitingKeyFrame && du->frameType != FRAME_TYPE_IDR) {
        static std::atomic<uint64_t> drops{0};
        uint64_t d = drops.fetch_add(1) + 1;
        if (d == 1 || d % 300 == 0) {
            mdiag::Log("vdec", "waiting for keyframe, dropped non-IDR (count=%llu)",
                       static_cast<unsigned long long>(d));
        }
        return false;
    }
    PendingFrame frame;
    frame.submittedUs = mdiag::NowUs();
    frame.captureUpperUs = CaptureUpperBoundUs(frame.submittedUs, LiGetMicroseconds(),
                                               du->receiveTimeUs, du->frameHostProcessingLatency);
    frame.ptsUs = static_cast<int64_t>(du->presentationTimeUs);
    frame.keyFrame = du->frameType == FRAME_TYPE_IDR;
    frame.data.resize(static_cast<size_t>(du->fullLength));
    size_t offset = 0;
    for (PLENTRY entry = du->bufferList; entry != nullptr; entry = entry->next) {
        if (offset + entry->length > frame.data.size()) {
            break;
        }
        memcpy(frame.data.data() + offset, entry->data, entry->length);
        offset += entry->length;
    }
    if (offset == 0) {
        return true;
    }
    g_waitingKeyFrame = false;
    g_pendingFrames.push_back(std::move(frame));
    DrainLocked();
    return true;
}

uint64_t RenderedFrames() {
    return g_decodedFrames.load();
}

uint64_t LastRenderUs() {
    return g_lastRenderUs.load();
}

int64_t LocalDecodeUs() {
    return g_localDecodeUs.load();
}

uint64_t TakePeakRenderGapUs() {
    return g_peakRenderGapUs.exchange(0);
}

void SetOutputOptions(bool fullRange, bool stretch) {
    g_outputOptions.store((fullRange ? kFullRange : 0) | (stretch ? kStretch : 0));
}

void Start() {
}

void Stop() {
    OH_AVCodec* codec = nullptr;
    {
        std::lock_guard<std::mutex> lock(g_mutex);
        codec = g_codec;
    }
    if (codec != nullptr) {
        OH_VideoDecoder_Flush(codec);
    }
}

void Cleanup() {
    OH_AVCodec* codec = nullptr;
    OHNativeWindow* window = nullptr;
    {
        std::lock_guard<std::mutex> lock(g_mutex);
        codec = g_codec;
        window = g_window;
        g_codec = nullptr;
        g_window = nullptr;
        g_configured = false;
        g_pendingFrames.clear();
        g_freeInput.clear();
    }
    DestroyPair(codec, window);
}

} // namespace videodec
