#pragma once

#include <algorithm>
#include <array>
#include <atomic>
#include <cmath>
#include <cstdint>

namespace ldvoice {
// A second copy of either talker can arrive in Windows' system mix.
// Suppress only that correlated part of the *desktop* renderer. The OS
// voice-communication path remains responsible for local acoustic echo.
// There is one producer per reference and one desktop-render consumer.
class VoiceEcho {
    static constexpr int Capacity = 16384;
    static constexpr int MaxDelay = 11200; // 700 ms at 16 kHz
    static constexpr int Window = 320;
    static_assert(std::atomic<int16_t>::is_always_lock_free);
    struct Reference {
        std::array<std::atomic<int16_t>, Capacity> samples{};
        std::atomic<int64_t> published{0};
        void push(const int16_t* data, int n) {
            auto end = published.load(std::memory_order_relaxed);
            for (int i = 0; i < n; ++i) {
                samples[(end++) & (Capacity-1)].store(data[i], std::memory_order_relaxed);
            }
            published.store(end, std::memory_order_release);
        }
        float at(int64_t i) const {
            return samples[i & (Capacity-1)].load(std::memory_order_relaxed);
        }
        void clear() {
            published.store(0, std::memory_order_release);
            for (auto& sample : samples) sample.store(0, std::memory_order_relaxed);
        }
    };
    struct Track {
        int64_t next = -1;
        int64_t last = 0;
        int stalled = 0;
    };
    std::array<Reference, 2> references;
    std::atomic<uint64_t> epoch{0};
    // Read and written exclusively by the desktop output callback.
    uint64_t previousEpoch = 0;
    std::array<Track, 2> tracks{};

    static float score(const Reference& ref, int64_t start, const float* x, int n, int stride) {
        float xy = 0, yy = 0;
        for (int j = 0; j < n; j += stride) {
            const float y = ref.at(start+j);
            xy += x[j]*y;
            yy += y*y;
        }
        return yy > 32.f*32*n/stride ? xy*xy/yy : 0;
    }

    static void project(const Reference& ref, Track& track, int16_t* pcm, int n, int ch, int ratio) {
        const auto end = ref.published.load(std::memory_order_acquire);
        if (end < n) return;
        track.stalled = end == track.last ? track.stalled + n : 0;
        track.last = end;
        if (track.stalled > 960) return;
        const auto first = std::max<int64_t>(0, end - MaxDelay - n);
        const auto last = end - n;
        const int count = std::min(ch, 3); // left, right and optional centre
        float mono[Window];
        float energy = 0;
        for (int i = 0; i < n; ++i) {
            float x = 0;
            for (int c = 0; c < count; ++c) x += pcm[i*ratio*ch + c];
            mono[i] = x / count;
            energy += mono[i]*mono[i];
        }
        if (energy < n*32.f*32) return;

        // Track sample-clock drift cheaply. When lock is lost, search a
        // decimated window and refine only the strongest few proposals.
        int64_t best = -1;
        float match = 0;
        const auto search = [&](int64_t centre, int radius) {
            for (auto k = std::max(first, centre-radius); k <= std::min(last, centre+radius); ++k) {
                const float s = score(ref, k, mono, n, 1);
                if (s > match) { match = s; best = k; }
            }
        };
        if (track.next >= 0) search(track.next, 3);
        if (match < 0.34f*energy) {
            struct Proposal { float score = 0; int64_t at = 0; } top[4];
            const int stride = std::max(1, n/48);
            for (auto k = last; k >= first; k -= 3) {
                const float s = score(ref, k, mono, n, stride);
                if (s <= top[3].score) continue;
                int pos = 3;
                while (pos > 0 && top[pos-1].score < s) {
                    top[pos] = top[pos-1];
                    --pos;
                }
                top[pos] = {s, k};
            }
            for (const auto& p : top) if (p.score > 0) search(p.at, 2);
        }
        const bool tracking = track.next >= 0 && best >= track.next-3 && best <= track.next+3;
        track.next = -1;
        if (best < 0 || match < energy*(tracking ? .22f : .37f)) return;

        // Fit each channel separately at the desktop sample rate. Preserve
        // the stereo background, including channels with no matching talker.
        float estimate[Window*3];
        float yy = 0;
        for (int i = 0; i < n; ++i) {
            const float a = ref.at(best+i);
            const float b = best+i+1 < end ? ref.at(best+i+1) : a;
            for (int j = 0; j < ratio; ++j) {
                float y = a + (b-a)*j/ratio;
                estimate[i*ratio+j] = y;
                yy += y*y;
            }
        }
        if (yy < 32.f*32*n*ratio) return;
        for (int c = 0; c < count; ++c) {
            float xy = 0, xx = 0;
            for (int i = 0; i < n*ratio; ++i) {
                const float x = pcm[i*ch+c];
                xy += x*estimate[i];
                xx += x*x;
            }
            if (xx <= 0 || xy*xy < (tracking ? .22f : .37f)*xx*yy) continue;
            const float gain = xy / yy;
            if (std::abs(gain) > 3.f || std::abs(gain) < .02f) continue;
            for (int i = 0; i < n*ratio; ++i) {
                const float clean = pcm[i*ch+c] - gain*estimate[i];
                pcm[i*ch+c] = static_cast<int16_t>(std::clamp(clean, -32768.f, 32767.f));
            }
            track.next = best+n;
        }
    }

public:
    // Called by voice control before audio startup and after both streams
    // are released. No allocation, waits or locks in audio callbacks.
    void begin() { epoch.fetch_add(1, std::memory_order_release); }
    void end() {
        if ((epoch.load() & 1) == 0) return;
        epoch.fetch_add(1, std::memory_order_release);
        for (auto& ref : references) ref.clear();
    }
    void reference(bool downlink, const void* pcm, int bytes) {
        if ((epoch.load(std::memory_order_acquire) & 1) && pcm && bytes > 0) {
            references[downlink ? 1 : 0].push(static_cast<const int16_t*>(pcm), bytes/2);
        }
    }
    void filter(int16_t* pcm, int frames, int channels, int rate) {
        const uint64_t generation = epoch.load(std::memory_order_acquire);
        if (!(generation & 1) || !pcm || channels < 1 || channels > 8 ||
            (rate != 16000 && rate != 48000)) return;
        if (generation != previousEpoch) {
            tracks = {};
            previousEpoch = generation;
        }
        const int ratio = rate/16000;
        while (frames >= 80*ratio) {
            const int n = std::min(Window, frames/ratio);
            for (int k = 0; k < 2; ++k) project(references[k], tracks[k], pcm, n, channels, ratio);
            pcm += n*ratio*channels;
            frames -= n*ratio;
        }
    }
};

inline VoiceEcho desktopEcho;
} // namespace ldvoice
