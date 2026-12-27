// Offline regression for HarmonyOS OHAudio variable-size callbacks.
// No playback, capture, permissions or device access.
#include "voice_frames.h"
#include <array>
#include <cstdint>
#include <iostream>
#include <random>
#include <stdexcept>
#include <vector>

using namespace ldvoice;
void check(bool ok) {
    if (!ok) throw std::runtime_error("voice frame mismatch");
}
int main() {
    std::mt19937 rng{42};
    constexpr int frames = 4096;
    std::vector<uint8_t> data(frames * FrameSize);
    for (auto& byte: data) byte = static_cast<uint8_t>(rng());
    std::vector<uint8_t> encoded;
    encoded.reserve(data.size());
    CaptureFrames capture;
    auto send = [&](const uint8_t* block) { encoded.insert(encoded.end(), block, block + FrameSize); };
    capture.push(data.data(), FrameSize-1, send);
    capture.reset();
    capture.push(nullptr, 0, send);
    capture.push(nullptr, -1, send);
    check(encoded.empty());
    for (size_t pos = 0; pos < data.size();) {
        size_t length = std::min<size_t>(data.size() - pos, 1 + rng() % (FrameSize * 4));
        capture.push(data.data() + pos, static_cast<int>(length), send);
        pos += length;
        check(encoded.size() == pos / FrameSize * FrameSize);
    }
    check(data == encoded);
    RenderFrames playback;
    size_t pulled = 0;
    auto pull = [&](uint8_t* block) {
        if (pulled == encoded.size()) return false;
        std::memcpy(block, encoded.data() + pulled, FrameSize);
        pulled += FrameSize;
        return true;
    };
    playback.fill(nullptr, 0, pull);
    playback.fill(nullptr, -1, pull);
    check(!pulled);
    std::vector<uint8_t> replay(data.size() + 1234, 0xFF);
    for (size_t pos = 0; pos < replay.size();) {
        size_t length = std::min<size_t>(replay.size() - pos, 1 + rng() % (FrameSize * 7));
        playback.fill(replay.data() + pos, static_cast<int>(length), pull);
        pos += length;
    }
    check(std::equal(data.begin(), data.end(), replay.begin()));
    check(std::all_of(replay.begin() + data.size(), replay.end(), [](uint8_t v) {return v == 0;}));
    for (int cut = 1; cut < FrameSize; ++cut) {
        pulled = 0;
        std::array<uint8_t, FrameSize> out{};
        playback.fill(out.data(), cut, pull);
        check(pulled == FrameSize);
        // Residue before mute, end or restart must never leak into another call.
        playback.reset();
        playback.fill(out.data(), FrameSize, [](uint8_t*) { return false; });
        check(std::all_of(out.begin(), out.end(), [](uint8_t v) {return v == 0;}));
        capture.push(data.data(), cut, send);
        capture.reset();
        capture.push(out.data(), FrameSize - cut, send);
        check(encoded.size() == data.size());
        capture.reset();
    }
    std::cout << "4096 PCM frames rebuilt, 639 reset offsets isolated, underflow zero-filled.\n";
}
