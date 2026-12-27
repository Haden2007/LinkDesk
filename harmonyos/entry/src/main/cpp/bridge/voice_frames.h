#pragma once
#include <algorithm>
#include <array>
#include <cstdint>
#include <cstring>

namespace ldvoice {
// System callback sizes depend on the current route. Keep partial PCM only
// inside the owning call and never retain a pointer to a system buffer.
constexpr int FrameSize = 640;

class CaptureFrames {
    std::array<uint8_t, FrameSize> data_{};
    int used_ = 0;
public:
    void reset() { data_.fill(0); used_ = 0; }

    template <typename Send>
    void push(const void* source, int size, Send send) {
        auto* bytes = static_cast<const uint8_t*>(source);
        while (size > 0) {
            const int n = std::min(size, FrameSize - used_);
            std::memcpy(data_.data() + used_, bytes, n);
            bytes += n;
            size -= n;
            used_ += n;
            if (used_ == FrameSize) {
                send(data_.data());
                used_ = 0;
            }
        }
    }
};

class RenderFrames {
    std::array<uint8_t, FrameSize> data_{};
    int pos_ = FrameSize;
public:
    void reset() { data_.fill(0); pos_ = FrameSize; }

    template <typename Pull>
    void fill(void* target, int size, Pull pull) {
        auto* bytes = static_cast<uint8_t*>(target);
        while (size > 0) {
            if (pos_ == FrameSize) {
                if (!pull(data_.data())) {
                    std::memset(bytes, 0, size);
                    return;
                }
                pos_ = 0;
            }
            const int n = std::min(size, FrameSize - pos_);
            std::memcpy(bytes, data_.data() + pos_, n);
            bytes += n;
            size -= n;
            pos_ += n;
        }
    }
};
}
