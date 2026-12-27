// g++ -std=c++17 -pthread tools/stream-routes/guest-profile.cpp -o obj/night1227/guest-profile.exe
#include "../../harmonyos/entry/src/main/cpp/bridge/direct_profile.h"

#include <atomic>
#include <cstdlib>
#include <future>
#include <iostream>
#include <vector>

namespace {
namespace profile = direct_profile;
const std::string direct = "127.0.0.2";
const std::string lan = "192.0.2.9";

void check(bool ok, const char* message) {
    if (!ok) {
        std::cerr << "FAIL: " << message << '\n';
        std::exit(EXIT_FAILURE);
    }
}

// All reader/writer callbacks are in-memory doubles. Unexpected disk access
// also fails when the callback would have returned an empty or matching pin.
std::string unexpectedRead() {
    check(false, "guest or obsolete operation read a saved direct pin");
    return {};
}
bool unexpectedWrite() {
    check(false, "guest or obsolete operation wrote a saved direct pin");
    return false;
}

void retired(const profile::Token& token) {
    std::lock_guard<std::mutex> lock(token->mutex);
    check(!token->active && token->pin.empty(), "retired token retained authority or a temporary pin");
}

void stale(const profile::Token& token) {
    profile::Operation callback(token);
    check(profile::Capture() == token, "operation rebound to a newer session");
    check(!profile::Current(direct), "obsolete operation considered current");
    check(profile::Read(direct, unexpectedRead).empty(), "obsolete operation obtained a pin");
    check(!profile::Save(direct, "late", unexpectedWrite), "obsolete operation accepted a pin");
}

void isolatedPins() {
    profile::Stop();
    check(profile::Direct(direct) && !profile::Direct("127.0.0.20") && !profile::Direct(lan),
          "direct endpoint classification");
    stale(nullptr);
    std::string saved = "saved";
    int writes = 0;
    auto read = [&] { return saved; };
    auto write = [&] { ++writes; saved = "renewed"; return true; };
    profile::Start(false);
    auto fixed = profile::Capture();
    check(fixed && !fixed->guest && profile::Current(direct), "normal session missing");
    check(profile::Read(direct, read) == "saved", "normal profile did not consult the saved pin");
    check(!profile::Save(direct, "", unexpectedWrite), "empty pin accepted");
    check(!profile::Save(direct, "rejected", [] { return false; }), "persistence failure ignored");
    check(profile::Save(direct, "renewed", write) && writes == 1, "normal pin update not delegated");
    profile::Start(true);
    auto guest = profile::Capture();
    check(guest && guest->guest && guest != fixed, "guest reused fixed session");
    retired(fixed);
    stale(nullptr);
    stale(fixed);
    check(profile::Read(direct, unexpectedRead).empty(), "guest inherited the saved pin");
    check(!profile::Save(direct, "", unexpectedWrite), "empty guest pin accepted");
    check(profile::Save(direct, "temporary", unexpectedWrite), "guest pin not remembered");
    check(profile::Save(direct, "temporary", unexpectedWrite), "same peer rejected");
    check(!profile::Save(direct, "changed", unexpectedWrite), "changed peer accepted");
    {
        profile::Operation outer(fixed);
        check(!profile::Current(direct), "old callback gained guest authority");
        {
            profile::Operation inner(guest);
            check(profile::Current(direct), "nested current callback rejected");
            check(profile::Read(direct, unexpectedRead) == "temporary", "guest pin lost");
        }
        check(profile::Capture() == fixed && !profile::Current(direct), "outer callback was not restored");
    }
    check(profile::Capture() == guest, "thread-local operation leaked outside its scope");
    profile::Stop();
    profile::Stop();
    retired(guest);
    stale(guest);
    profile::Start(false);
    stale(fixed);
    stale(guest);
    check(profile::Read(direct, read) == "renewed" && writes == 1, "saved pin changed during guest visit");
    profile::Stop();
}

void delayedAndLanCallbacks() {
    profile::Start(true);
    auto guest = profile::Capture();
    check(profile::Save(direct, "temporary", unexpectedWrite), "initial guest pin");
    std::promise<void> captured, release;
    auto proceed = release.get_future().share();
    std::promise<void> allWorkersReady;
    std::atomic<int> ready{0};
    std::atomic<int> lanWrites{0};
    auto delayed = std::async(std::launch::async, [&] {
        profile::Operation old(guest);
        check(profile::Read(direct, unexpectedRead) == "temporary", "worker failed initial lookup");
        captured.set_value();
        proceed.wait();
        check(!profile::Current(direct), "old worker adopted a replacement session");
        check(profile::Read(direct, unexpectedRead).empty(), "old worker obtained replacement pin");
        check(!profile::Save(direct, "replay", unexpectedWrite), "late worker changed replacement");
        check(profile::Current(lan), "LAN blocked by a stale direct callback");
        check(profile::Read(lan, [] { return "LAN"; }) == "LAN", "LAN read routed to guest");
        check(profile::Save(lan, "LAN", [&] { ++lanWrites; return true; }), "LAN update blocked");
    });
    captured.get_future().wait();
    std::vector<std::future<void>> readers;
    for (int i = 0; i < 4; ++i) {
        readers.emplace_back(std::async(std::launch::async, [&, token = guest] {
            profile::Operation lanJob(token);
            for (int n = 0; n < 100; ++n) {
                // Every LAN operation spans the transition, independent of
                // OS scheduling, so both old and new routing states run.
                if (n == 50) {
                    if (++ready == 4) allWorkersReady.set_value();
                    proceed.wait();
                }
                check(profile::Current(lan), "LAN lost authorization on profile transition");
                check(profile::Read(lan, [] { return "LAN"; }) == "LAN", "incorrect LAN callback");
                check(profile::Save(lan, "LAN", [&] { ++lanWrites; return true; }), "LAN write failed");
            }
        }));
    }
    allWorkersReady.get_future().wait();
    check(lanWrites == 200, "LAN callbacks lost before guest retirement");
    profile::Start(false);
    retired(guest);
    release.set_value();
    delayed.get();
    for (auto& reader : readers) reader.get();
    check(lanWrites == 401, "LAN callback duplicated or dropped");
    check(profile::Read(direct, [] { return "original"; }) == "original", "wrong fixed profile after racing LAN");
    profile::Stop();
}

void concurrentGuestAndReplay() {
    profile::Start(true);
    auto guest = profile::Capture();
    std::promise<void> start;
    auto gate = start.get_future().share();
    std::vector<std::future<bool>> attempts;
    for (int i = 0; i < 8; ++i) {
        attempts.emplace_back(std::async(std::launch::async, [guest, gate, i] {
            profile::Operation callback(guest);
            gate.wait();
            return profile::Save(direct, std::to_string(i), unexpectedWrite);
        }));
    }
    start.set_value();
    int successes = 0;
    for (auto& result : attempts) successes += result.get() ? 1 : 0;
    check(successes == 1, "competing guest callbacks accepted multiple first pins");
    const auto pin = profile::Read(direct, unexpectedRead);
    check(!pin.empty(), "no winning pin");
    std::vector<profile::Token> old{guest};
    for (int i = 0; i < 32; ++i) {
        const bool temporary = i % 3 != 0;
        profile::Start(temporary);
        for (const auto& previous : old) {
            retired(previous);
            stale(previous);
        }
        if (temporary) {
            check(profile::Read(direct, unexpectedRead).empty(), "fresh guest inherited a previous pin");
            check(profile::Save(direct, pin, unexpectedWrite), "fresh guest could not establish its own pin");
        }
        old.push_back(profile::Capture());
    }
    profile::Stop();
    for (const auto& token : old) retired(token);
    check(!profile::Capture(), "live session survived final stop");
}
} // namespace

int main() {
    isolatedPins();
    delayedAndLanCallbacks();
    concurrentGuestAndReplay();
    std::cout << "PASS: direct profile cleanup, nested and delayed callbacks, concurrent LAN, guest races and replay\n";
}
